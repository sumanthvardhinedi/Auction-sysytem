package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"auction-core/internal/auctions"
	"auction-core/internal/bidders"
	"auction-core/internal/bidding"
	"auction-core/internal/db"
	"auction-core/internal/idempotency"
	"auction-core/internal/ratelimit"
	"auction-core/internal/settlement"
	"auction-core/internal/ws"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	dbConn := os.Getenv("DATABASE_URL")
	if dbConn == "" {
		dbConn = "postgres://postgres:postgres@localhost:5432/auction_core?sslmode=disable"
	}
	db.InitDB(dbConn)
	db.InitRedis()
	defer db.CloseDB()
	defer db.CloseRedis()

	r := chi.NewRouter()
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("OK")) })
	r.Handle("/metrics", promhttp.Handler())
	r.Get("/ws/auctions/{id}", ws.AuctionFeedHandler)

	r.With(ratelimit.Middleware, idempotency.Middleware).Post("/api/v1/lots/{id}/bids", bidding.PlaceBidHandler)
	r.Get("/api/v1/lots/{id}", bidding.GetLotHandler)
	r.Get("/api/v1/lots/{id}/bids", bidding.GetLotBidsHandler)
	r.Get("/api/v1/auctions/{id}/lots", bidding.GetAuctionLotsHandler)
	r.Post("/api/v1/auctions/{id}/open", auctions.OpenAuctionHandler)
	r.Post("/api/v1/auctions/{id}/pause", auctions.PauseAuctionHandler)
	r.Post("/api/v1/auctions/{id}/close", auctions.CloseAuctionHandler)
	r.Get("/api/v1/auctions/{id}/settlement", auctions.SettlementReportHandler)
	r.Post("/api/v1/bidders/{id}/register", bidders.RegisterBidderHandler)

	server := &http.Server{Addr: ":9090", Handler: r}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go settlement.StartLotCloser(ctx)
	go settlement.StartInvoiceSettlement(ctx)

	go func() {
		log.Println("Server running on :9090")
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	cancel()
	_ = server.Shutdown(shutdownCtx)
}
