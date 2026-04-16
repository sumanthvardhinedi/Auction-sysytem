package bidding

import (
	"auction-core/internal/db"
	"auction-core/internal/idempotency"
	"bytes"
	"context"
	"encoding/json"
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

var migrateOnce sync.Once

func setupIntegrationDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL_TEST")
	if dsn == "" {
		t.Skip("set DATABASE_URL_TEST to run integration tests")
	}
	db.InitDB(dsn)
	migrateOnce.Do(func() {
		root, err := os.Getwd()
		if err != nil {
			t.Fatalf("getwd: %v", err)
		}
		migrationPath := filepath.Join(root, "..", "..", "db", "migrations", "001_init.sql")
		sqlBytes, err := os.ReadFile(migrationPath)
		if err != nil {
			t.Fatalf("read migration: %v", err)
		}
		if _, err := db.DB.Exec(context.Background(), string(sqlBytes)); err != nil {
			msg := strings.ToLower(err.Error())
			// Idempotent migration; ignore existing object style errors.
			if !strings.Contains(msg, "already exists") &&
				!strings.Contains(msg, "does not exist") &&
				!strings.Contains(msg, "duplicate key") {
				t.Fatalf("migration failed: %v", err)
			}
		}
	})
}

func createTestLotAndBidders(t *testing.T) (lotID, bidderA, bidderB string) {
	t.Helper()
	ctx := context.Background()
	houseID := uuid.NewString()
	auctionID := uuid.NewString()
	lotID = uuid.NewString()
	bidderA = uuid.NewString()
	bidderB = uuid.NewString()

	_, err := db.DB.Exec(ctx, `INSERT INTO auction_houses (id, name, slug) VALUES ($1,$2,$3)`,
		houseID, "Test House", "house-"+houseID[:8])
	if err != nil {
		t.Fatalf("insert house: %v", err)
	}
	_, err = db.DB.Exec(ctx, `INSERT INTO auctions (id, auction_house_id, title, status, scheduled_start, scheduled_end)
	                           VALUES ($1,$2,$3,'live',NOW(),NOW()+INTERVAL '1 hour')`,
		auctionID, houseID, "Integration Auction")
	if err != nil {
		t.Fatalf("insert auction: %v", err)
	}
	_, err = db.DB.Exec(ctx, `INSERT INTO lots (id, auction_id, lot_number, title, starting_bid, current_bid, status, currency, closing_at)
	                           VALUES ($1,$2,$3,$4,10000,10000,'open','USD',NOW()+INTERVAL '30 minutes')`,
		lotID, auctionID, "1", "Test Lot")
	if err != nil {
		t.Fatalf("insert lot: %v", err)
	}

	for _, bidderID := range []string{bidderA, bidderB} {
		_, err = db.DB.Exec(ctx, `INSERT INTO bidders (id, email, display_name) VALUES ($1,$2,$3)`,
			bidderID, bidderID+"@test.local", "Bidder "+bidderID[:6])
		if err != nil {
			t.Fatalf("insert bidder: %v", err)
		}
		_, err = db.DB.Exec(ctx, `INSERT INTO auction_registrations (auction_id, bidder_id, is_eligible) VALUES ($1,$2,TRUE)`,
			auctionID, bidderID)
		if err != nil {
			t.Fatalf("insert registration: %v", err)
		}
	}
	return lotID, bidderA, bidderB
}

func TestAtomicConcurrentBidsOnlyOneAcceptedAtSameAmount(t *testing.T) {
	setupIntegrationDB(t)
	lotID, bidderA, bidderB := createTestLotAndBidders(t)

	handler := http.HandlerFunc(PlaceBidHandler)
	makeReq := func(bidderID string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"amount_cents": 11000, "bid_type": "live"})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/lots/"+lotID+"/bids", bytes.NewReader(body))
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", lotID)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Bidder-ID", bidderID)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	var r1, r2 *httptest.ResponseRecorder
	wg.Add(2)
	go func() { defer wg.Done(); <-start; r1 = makeReq(bidderA) }()
	go func() { defer wg.Done(); <-start; r2 = makeReq(bidderB) }()
	close(start)
	wg.Wait()

	codes := map[int]int{r1.Code: 1}
	codes[r2.Code]++
	if codes[http.StatusOK] != 1 {
		t.Fatalf("expected exactly one 200, got codes: %d and %d", r1.Code, r2.Code)
	}

	var accepted int
	err := db.DB.QueryRow(context.Background(),
		`SELECT COUNT(1) FROM bids WHERE lot_id=$1 AND amount=11000 AND status='accepted'`, lotID).
		Scan(&accepted)
	if err != nil {
		t.Fatalf("count bids: %v", err)
	}
	if accepted != 1 {
		t.Fatalf("expected one accepted bid at 11000, got %d", accepted)
	}
}

func TestConcurrentSameIdempotencyKeyCreatesSingleBid(t *testing.T) {
	setupIntegrationDB(t)
	lotID, bidderA, _ := createTestLotAndBidders(t)

	router := chi.NewRouter()
	router.With(idempotency.Middleware).Post("/api/v1/lots/{id}/bids", PlaceBidHandler)
	idemKey := "idem-fixed-key"

	requestFn := func() *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"amount_cents": 11000, "bid_type": "live"})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/lots/"+lotID+"/bids", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Bidder-ID", bidderA)
		req.Header.Set("Idempotency-Key", idemKey)
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		return rr
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	var r1, r2 *httptest.ResponseRecorder
	wg.Add(2)
	go func() { defer wg.Done(); <-start; r1 = requestFn() }()
	go func() { defer wg.Done(); <-start; r2 = requestFn() }()
	close(start)
	wg.Wait()

	// Same key and bidder should result in one bid side-effect.
	var count int
	err := db.DB.QueryRow(context.Background(),
		`SELECT COUNT(1) FROM bids WHERE lot_id=$1 AND bidder_id=$2 AND amount=11000 AND status='accepted'`,
		lotID, bidderA).Scan(&count)
	if err != nil {
		t.Fatalf("count idempotent bids: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected one accepted bid side-effect, got %d (codes %d,%d)", count, r1.Code, r2.Code)
	}
}
