package auctions

import (
	"context"
	"encoding/json"
	"net/http"

	"auction-core/internal/db"
	"github.com/go-chi/chi/v5"
)

func OpenAuctionHandler(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx := context.Background()
	tx, _ := db.DB.Begin(ctx)
	defer tx.Rollback(ctx)
	_, _ = tx.Exec(ctx, `UPDATE auctions SET status='live', actual_start=NOW() WHERE id=$1 AND status='scheduled'`, id)
	_, _ = tx.Exec(ctx, `UPDATE lots SET status='open' WHERE auction_id=$1 AND status='pending'`, id)
	_ = tx.Commit(ctx)
	writeJSON(w, http.StatusOK, map[string]string{"status": "live"})
}

func PauseAuctionHandler(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	_, _ = db.DB.Exec(context.Background(), `UPDATE auctions SET status='paused' WHERE id=$1 AND status='live'`, id)
	writeJSON(w, http.StatusOK, map[string]string{"status": "paused"})
}

func CloseAuctionHandler(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx := context.Background()
	tx, _ := db.DB.Begin(ctx)
	defer tx.Rollback(ctx)
	_, _ = tx.Exec(ctx, `UPDATE auctions SET status='closed', actual_end=NOW() WHERE id=$1`, id)
	_, _ = tx.Exec(ctx, `UPDATE lots SET status='closing', closing_at=NOW() WHERE auction_id=$1 AND status IN ('open','closing')`, id)
	_ = tx.Commit(ctx)
	writeJSON(w, http.StatusOK, map[string]string{"status": "closed"})
}

func SettlementReportHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.DB.Query(context.Background(),
		`SELECT l.id, l.status, l.sold_price, si.status, si.total_due
		 FROM lots l
		 LEFT JOIN settlement_invoices si ON si.lot_id=l.id
		 WHERE l.auction_id=$1 ORDER BY l.lot_number`, chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query_failed"})
		return
	}
	defer rows.Close()
	total := int64(0)
	items := make([]map[string]any, 0)
	for rows.Next() {
		var lotID, lotStatus string
		var soldPrice, due *int64
		var invoiceStatus *string
		_ = rows.Scan(&lotID, &lotStatus, &soldPrice, &invoiceStatus, &due)
		if soldPrice != nil {
			total += *soldPrice
		}
		items = append(items, map[string]any{
			"lot_id": lotID, "lot_status": lotStatus, "sold_price": soldPrice,
			"invoice_status": invoiceStatus, "total_due": due,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"lots": items, "total_realized_value": total})
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
