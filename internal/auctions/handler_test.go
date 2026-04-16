package auctions

import (
	"auction-core/internal/db"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

var setupOnce sync.Once

func setupDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL_TEST")
	if dsn == "" {
		t.Skip("set DATABASE_URL_TEST for auctions integration tests")
	}
	db.InitDB(dsn)
	setupOnce.Do(func() {
		root, _ := os.Getwd()
		migrationPath := filepath.Join(root, "..", "..", "db", "migrations", "001_init.sql")
		sqlBytes, err := os.ReadFile(migrationPath)
		if err != nil {
			t.Fatalf("read migration: %v", err)
		}
		_, err = db.DB.Exec(context.Background(), string(sqlBytes))
		if err != nil {
			msg := strings.ToLower(err.Error())
			if !strings.Contains(msg, "already exists") && !strings.Contains(msg, "duplicate key") {
				t.Fatalf("apply migration: %v", err)
			}
		}
	})
}

func routeReq(method, path, auctionID string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", auctionID)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
}

func seedAuction(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	houseID := uuid.NewString()
	auctionID := uuid.NewString()
	_, _ = db.DB.Exec(ctx, `INSERT INTO auction_houses (id,name,slug) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`,
		houseID, "House", "house-"+houseID[:8])
	_, _ = db.DB.Exec(ctx, `INSERT INTO auctions (id,auction_house_id,title,status,scheduled_start,scheduled_end)
	                        VALUES ($1,$2,$3,'scheduled',NOW(),NOW()+INTERVAL '1 hour') ON CONFLICT DO NOTHING`,
		auctionID, houseID, "A")
	_, _ = db.DB.Exec(ctx, `INSERT INTO lots (id,auction_id,lot_number,title,starting_bid,current_bid,status,currency,closing_at)
	                        VALUES ($1,$2,'1','L1',1000,1000,'pending','USD',NOW()+INTERVAL '1 hour') ON CONFLICT DO NOTHING`,
		uuid.NewString(), auctionID)
	return auctionID
}

func TestOpenPauseCloseAuctionHandlers(t *testing.T) {
	setupDB(t)
	auctionID := seedAuction(t)

	rr := httptest.NewRecorder()
	OpenAuctionHandler(rr, routeReq(http.MethodPost, "/api/v1/auctions/"+auctionID+"/open", auctionID))
	if rr.Code != http.StatusOK {
		t.Fatalf("open expected 200 got %d", rr.Code)
	}

	rr = httptest.NewRecorder()
	PauseAuctionHandler(rr, routeReq(http.MethodPost, "/api/v1/auctions/"+auctionID+"/pause", auctionID))
	if rr.Code != http.StatusOK {
		t.Fatalf("pause expected 200 got %d", rr.Code)
	}

	rr = httptest.NewRecorder()
	CloseAuctionHandler(rr, routeReq(http.MethodPost, "/api/v1/auctions/"+auctionID+"/close", auctionID))
	if rr.Code != http.StatusOK {
		t.Fatalf("close expected 200 got %d", rr.Code)
	}
}

func TestSettlementReportHandler(t *testing.T) {
	setupDB(t)
	auctionID := seedAuction(t)
	rr := httptest.NewRecorder()
	SettlementReportHandler(rr, routeReq(http.MethodGet, "/api/v1/auctions/"+auctionID+"/settlement", auctionID))
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 got %d", rr.Code)
	}
}
