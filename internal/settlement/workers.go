package settlement

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"time"

	"auction-core/internal/db"
	"auction-core/internal/metrics"
	"auction-core/internal/ws"
)

func StartLotCloser(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			processClosingLots(ctx)
		}
	}
}

func StartInvoiceSettlement(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			processPendingInvoices(ctx)
		}
	}
}

func processClosingLots(ctx context.Context) {
	tx, err := db.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id, auction_id, current_winner_id, current_bid, reserve_price, currency
	                           FROM lots WHERE status='closing' AND closing_at<=NOW() FOR UPDATE SKIP LOCKED`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var lotID, auctionID, winnerID, currency string
		var bid int64
		var reserve *int64
		_ = rows.Scan(&lotID, &auctionID, &winnerID, &bid, &reserve, &currency)
		sold := winnerID != "" && (reserve == nil || bid >= *reserve)
		if sold {
			_, _ = tx.Exec(ctx, `UPDATE lots SET status='sold', sold_at=NOW(), sold_price=$1 WHERE id=$2`, bid, lotID)
			_, _ = tx.Exec(ctx, `INSERT INTO auction_events (lot_id, event_type, payload) VALUES ($1,'LOT_SOLD',$2)`, lotID, []byte(`{"status":"sold"}`))
			var buyerPremiumPct float64
			_ = tx.QueryRow(ctx, `SELECT ah.buyer_premium_pct FROM auctions a JOIN auction_houses ah ON ah.id=a.auction_house_id WHERE a.id=$1`, auctionID).Scan(&buyerPremiumPct)
			premium := int64(float64(bid) * buyerPremiumPct)
			total := bid + premium
			_, _ = tx.Exec(ctx, `INSERT INTO settlement_invoices (auction_id,bidder_id,lot_id,hammer_price,buyer_premium,total_due,currency,due_date)
			                     VALUES ($1,$2,$3,$4,$5,$6,$7,CURRENT_DATE + INTERVAL '7 days')
			                     ON CONFLICT (lot_id) DO NOTHING`, auctionID, winnerID, lotID, bid, premium, total, currency)
			metrics.SettlementInvoicesTotal.WithLabelValues("pending").Inc()
			msg, _ := json.Marshal(map[string]any{"type": "LOT_CLOSED", "lot_id": lotID, "status": "sold", "sold_price": bid})
			ws.PublishAuctionEvent(ctx, auctionID, string(msg))
		} else {
			_, _ = tx.Exec(ctx, `UPDATE lots SET status='passed' WHERE id=$1`, lotID)
			_, _ = tx.Exec(ctx, `INSERT INTO auction_events (lot_id, event_type, payload) VALUES ($1,'LOT_PASSED',$2)`, lotID, []byte(`{"status":"passed"}`))
			msg, _ := json.Marshal(map[string]any{"type": "LOT_CLOSED", "lot_id": lotID, "status": "passed"})
			ws.PublishAuctionEvent(ctx, auctionID, string(msg))
		}
	}
	_ = tx.Commit(ctx)
}

func processPendingInvoices(ctx context.Context) {
	base := os.Getenv("PAYMENT_GATEWAY_URL")
	if base == "" {
		base = "http://localhost:9091"
	}
	rows, err := db.DB.Query(ctx, `SELECT id, bidder_id, total_due, currency, retry_count, payment_ref
	                               FROM settlement_invoices
	                               WHERE status='pending' OR (status='declined' AND retry_count<3 AND created_at <= NOW() - INTERVAL '1 hour')`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, bidderID, currency string
		var amount int64
		var retry int
		var paymentRef *string
		_ = rows.Scan(&id, &bidderID, &amount, &currency, &retry, &paymentRef)
		if paymentRef != nil && *paymentRef != "" {
			continue
		}
		payload, _ := json.Marshal(map[string]any{"invoice_id": id, "bidder_id": bidderID, "amount_cents": amount, "currency": currency})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/capture", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer operator-mock-key")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			_, _ = db.DB.Exec(ctx, `UPDATE settlement_invoices SET status='paid', paid_at=NOW(), payment_ref=$1 WHERE id=$2`, "PAY-"+id[:8], id)
			metrics.SettlementInvoicesTotal.WithLabelValues("paid").Inc()
		} else {
			if retry+1 >= 3 {
				_, _ = db.DB.Exec(ctx, `UPDATE settlement_invoices SET status='overdue', retry_count=retry_count+1 WHERE id=$1`, id)
				metrics.SettlementInvoicesTotal.WithLabelValues("overdue").Inc()
			} else {
				_, _ = db.DB.Exec(ctx, `UPDATE settlement_invoices SET status='declined', retry_count=retry_count+1 WHERE id=$1`, id)
				metrics.SettlementInvoicesTotal.WithLabelValues("declined").Inc()
			}
		}
	}
}
