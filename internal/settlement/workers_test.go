package settlement

import (
	"auction-core/internal/db"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

var settleOnce sync.Once

func setupSettlementDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL_TEST")
	if dsn == "" {
		t.Skip("set DATABASE_URL_TEST for settlement tests")
	}
	db.InitDB(dsn)
	settleOnce.Do(func() {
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

func seedClosingLot(t *testing.T) (auctionID, lotID string) {
	t.Helper()
	ctx := context.Background()
	houseID := uuid.NewString()
	auctionID = uuid.NewString()
	lotID = uuid.NewString()
	bidderID := uuid.NewString()
	_, _ = db.DB.Exec(ctx, `INSERT INTO auction_houses (id,name,slug) VALUES ($1,$2,$3)`, houseID, "H", "h-"+houseID[:8])
	_, _ = db.DB.Exec(ctx, `INSERT INTO auctions (id,auction_house_id,title,status,scheduled_start,scheduled_end) VALUES ($1,$2,$3,'live',NOW(),NOW()+INTERVAL '1 hour')`,
		auctionID, houseID, "A")
	_, _ = db.DB.Exec(ctx, `INSERT INTO bidders (id,email,display_name) VALUES ($1,$2,$3)`, bidderID, bidderID+"@t", "B")
	_, _ = db.DB.Exec(ctx, `INSERT INTO lots (id,auction_id,lot_number,title,starting_bid,current_bid,status,currency,closing_at,current_winner_id,reserve_price)
	                        VALUES ($1,$2,'1','L',1000,1500,'closing','USD',NOW()-INTERVAL '1 second',$3,1200)`,
		lotID, auctionID, bidderID)
	return auctionID, lotID
}

func TestProcessClosingLotsCreatesInvoice(t *testing.T) {
	setupSettlementDB(t)
	_, lotID := seedClosingLot(t)
	processClosingLots(context.Background())
	var c int
	_ = db.DB.QueryRow(context.Background(), `SELECT COUNT(1) FROM settlement_invoices WHERE lot_id=$1`, lotID).Scan(&c)
	if c < 1 {
		t.Fatalf("expected invoice for sold lot")
	}
}

func TestProcessPendingInvoicesNoGateway(t *testing.T) {
	setupSettlementDB(t)
	// Ensure function executes safely even when no pending invoices.
	processPendingInvoices(context.Background())
}
