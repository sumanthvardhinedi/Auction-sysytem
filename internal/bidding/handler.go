package bidding

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"auction-core/internal/db"
	"auction-core/internal/metrics"
	"auction-core/internal/ws"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

type BidRequest struct {
	Amount    int64  `json:"amount_cents"`
	BidType   string `json:"bid_type"`
	MaxAmount int64  `json:"max_amount_cents"`
}

func PlaceBidHandler(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	defer func() {
		metrics.BidProcessingDuration.Observe(time.Since(start).Seconds())
	}()

	lotID := chi.URLParam(r, "id")
	bidderID := r.Header.Get("Bidder-ID")
	var req BidRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		metrics.BidsTotal.WithLabelValues("rejected_invalid").Inc()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	if req.BidType == "" {
		req.BidType = "live"
	}

	ctx := context.Background()
	tx, err := db.DB.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	var lot LotSnapshot
	err = tx.QueryRow(ctx,
		`SELECT l.id, l.auction_id, l.current_bid, l.bid_count, l.status, l.closing_at, l.reserve_met,
		        l.reserve_price, a.anti_snipe_window_secs, a.anti_snipe_extension_secs
		 FROM lots l
		 JOIN auctions a ON a.id=l.auction_id
		 WHERE l.id=$1 FOR UPDATE`, lotID).
		Scan(&lot.ID, &lot.AuctionID, &lot.CurrentBid, &lot.BidCount, &lot.Status, &lot.ClosingAt, &lot.ReserveMet,
			&lot.ReservePrice, &lot.AntiSnipeWindowSecs, &lot.AntiSnipeExtensionSecs)
	if err != nil {
		metrics.BidsTotal.WithLabelValues("rejected_not_found").Inc()
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "lot_not_found"})
		return
	}

	if lot.Status != "open" && lot.Status != "closing" {
		metrics.BidsTotal.WithLabelValues("rejected_closed").Inc()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "lot_closed"})
		return
	}

	if err := ensureEligible(ctx, tx, lot.AuctionID, bidderID); err != nil {
		metrics.BidsTotal.WithLabelValues("rejected_ineligible").Inc()
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "rejected_ineligible"})
		return
	}
	minimum := lot.CurrentBid + getNextIncrement(lot.CurrentBid)
	if req.Amount < minimum {
		metrics.BidsTotal.WithLabelValues("rejected_increment").Inc()
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "below_increment", "minimum": minimum})
		return
	}

	_, err = tx.Exec(ctx,
		`INSERT INTO bids (lot_id, bidder_id, bid_type, amount, max_amount, status)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		lotID, bidderID, req.BidType, req.Amount, nullableProxy(req), "accepted")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "insert_failed"})
		return
	}
	lot.BidCount++
	lot.CurrentBid = req.Amount
	lot.CurrentWinnerID = bidderID
	if lot.ReservePrice != nil && req.Amount >= *lot.ReservePrice {
		lot.ReserveMet = true
	}
	_, err = tx.Exec(ctx,
		`UPDATE lots
		   SET current_bid=$1, current_winner_id=$2, bid_count=$3, reserve_met=$4
		 WHERE id=$5`,
		lot.CurrentBid, lot.CurrentWinnerID, lot.BidCount, lot.ReserveMet, lotID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "update_failed"})
		return
	}
	_ = appendEvent(ctx, tx, lotID, "BID_ACCEPTED", map[string]any{"amount": req.Amount, "bidder_id": bidderID})

	proxyResolved := make([]map[string]any, 0)
	iteration := 0
	for {
		iteration++
		if iteration > 25 {
			break
		}
		var proxyBidderID string
		var maxAmount int64
		err := tx.QueryRow(ctx,
			`SELECT bidder_id, max_amount
			 FROM bids
			 WHERE lot_id=$1
			   AND bid_type='proxy'
			   AND max_amount > $2
			   AND bidder_id <> $3
			 ORDER BY max_amount DESC
			 LIMIT 1`,
			lotID, lot.CurrentBid, lot.CurrentWinnerID).Scan(&proxyBidderID, &maxAmount)
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "proxy_lookup_failed"})
			return
		}
		nextBid := lot.CurrentBid + getNextIncrement(lot.CurrentBid)
		if nextBid > maxAmount {
			break
		}

		_, err = tx.Exec(ctx,
			`INSERT INTO bids (lot_id, bidder_id, bid_type, amount, status)
			 VALUES ($1, $2, $3, $4, $5)`,
			lotID, proxyBidderID, "auto_increment", nextBid, "accepted")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "proxy_insert_failed"})
			return
		}
		_, err = tx.Exec(ctx,
			`UPDATE lots
			   SET current_bid=$1, current_winner_id=$2, bid_count=bid_count+1
			 WHERE id=$3`,
			nextBid, proxyBidderID, lotID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "proxy_update_failed"})
			return
		}
		lot.BidCount++
		lot.CurrentBid = nextBid
		lot.CurrentWinnerID = proxyBidderID
		proxyResolved = append(proxyResolved, map[string]any{"bidder_id": proxyBidderID, "amount": nextBid})
		_ = appendEvent(ctx, tx, lotID, "PROXY_RESOLVED", map[string]any{"bidder_id": proxyBidderID, "amount": nextBid})
	}

	if lot.ClosingAt != nil {
		timeLeft := lot.ClosingAt.Sub(time.Now().UTC())
		if timeLeft <= time.Duration(lot.AntiSnipeWindowSecs)*time.Second {
			newClosing := lot.ClosingAt.Add(time.Duration(lot.AntiSnipeExtensionSecs) * time.Second)
			lot.ClosingAt = &newClosing
			lot.Status = "open"
			_, err = tx.Exec(ctx, `UPDATE lots SET closing_at=$1, status='open' WHERE id=$2`, newClosing, lotID)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "anti_snipe_failed"})
				return
			}
			_ = appendEvent(ctx, tx, lotID, "ANTI_SNIPE_TRIGGERED", map[string]any{"new_closing_at": newClosing})
			metrics.AntiSnipeTriggersTotal.Inc()
			msg, _ := json.Marshal(map[string]any{"type": "ANTI_SNIPE", "lot_id": lot.ID, "new_closing_at": newClosing})
			ws.PublishAuctionEvent(ctx, lot.AuctionID, string(msg))
		}
	}

	if err = tx.Commit(ctx); err != nil {
		metrics.BidsTotal.WithLabelValues("failed_commit").Inc()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "commit_failed"})
		return
	}
	metrics.BidsTotal.WithLabelValues("accepted").Inc()
	msg, _ := json.Marshal(map[string]any{
		"type":            "BID_ACCEPTED",
		"lot_id":          lot.ID,
		"new_current_bid": lot.CurrentBid,
		"bid_count":       lot.BidCount,
		"closing_at":      lot.ClosingAt,
		"reserve_met":     lot.ReserveMet,
	})
	ws.PublishAuctionEvent(ctx, lot.AuctionID, string(msg))
	writeJSON(w, http.StatusOK, map[string]any{"lot": lot, "proxy_resolved": proxyResolved})
}

func GetLotHandler(w http.ResponseWriter, r *http.Request) {
	var lot LotSnapshot
	err := db.DB.QueryRow(context.Background(),
		`SELECT id, auction_id, current_bid, bid_count, status, closing_at, reserve_met
		 FROM lots WHERE id=$1`, chi.URLParam(r, "id")).
		Scan(&lot.ID, &lot.AuctionID, &lot.CurrentBid, &lot.BidCount, &lot.Status, &lot.ClosingAt, &lot.ReserveMet)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "lot_not_found"})
		return
	}
	writeJSON(w, http.StatusOK, lot)
}

func GetLotBidsHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.DB.Query(context.Background(),
		`SELECT b.id, b.amount, b.bid_type, b.status, b.placed_at, bd.display_name
		 FROM bids b
		 JOIN bidders bd ON bd.id=b.bidder_id
		 WHERE lot_id=$1 ORDER BY placed_at DESC LIMIT 50`, chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query_failed"})
		return
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var id, bidType, status, name string
		var amount int64
		var placedAt time.Time
		_ = rows.Scan(&id, &amount, &bidType, &status, &placedAt, &name)
		out = append(out, map[string]any{"id": id, "amount": amount, "bid_type": bidType, "status": status, "placed_at": placedAt, "bidder": name})
	}
	writeJSON(w, http.StatusOK, map[string]any{"bids": out})
}

func GetAuctionLotsHandler(w http.ResponseWriter, r *http.Request) {
	q := `SELECT id, auction_id, current_bid, bid_count, status, closing_at, reserve_met FROM lots WHERE auction_id=$1`
	args := []any{chi.URLParam(r, "id")}
	if status := r.URL.Query().Get("status"); status != "" {
		q += " AND status=$2"
		args = append(args, status)
	}
	q += " ORDER BY lot_number"
	rows, err := db.DB.Query(context.Background(), q, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query_failed"})
		return
	}
	defer rows.Close()
	resp := make([]LotSnapshot, 0)
	for rows.Next() {
		var lot LotSnapshot
		_ = rows.Scan(&lot.ID, &lot.AuctionID, &lot.CurrentBid, &lot.BidCount, &lot.Status, &lot.ClosingAt, &lot.ReserveMet)
		resp = append(resp, lot)
	}
	writeJSON(w, http.StatusOK, map[string]any{"lots": resp, "page": parsePage(r.URL.Query().Get("page"))})
}

type LotSnapshot struct {
	ID                     string     `json:"id"`
	AuctionID              string     `json:"auction_id"`
	CurrentBid             int64      `json:"current_bid"`
	BidCount               int        `json:"bid_count"`
	Status                 string     `json:"status"`
	ClosingAt              *time.Time `json:"closing_at"`
	ReserveMet             bool       `json:"reserve_met"`
	ReservePrice           *int64     `json:"-"`
	CurrentWinnerID        string     `json:"current_winner_id,omitempty"`
	AntiSnipeWindowSecs    int16      `json:"-"`
	AntiSnipeExtensionSecs int16      `json:"-"`
}

func ensureEligible(ctx context.Context, tx pgx.Tx, auctionID, bidderID string) error {
	var c int
	if err := tx.QueryRow(ctx,
		`SELECT COUNT(1)
		 FROM auction_registrations
		 WHERE auction_id=$1 AND bidder_id=$2 AND is_eligible=TRUE`,
		auctionID, bidderID).Scan(&c); err != nil {
		return err
	}
	if c == 0 {
		return errors.New("not eligible")
	}
	return nil
}

func appendEvent(ctx context.Context, tx pgx.Tx, lotID, eventType string, payload any) error {
	b, _ := json.Marshal(payload)
	_, err := tx.Exec(ctx, `INSERT INTO auction_events (lot_id, event_type, payload) VALUES ($1,$2,$3)`, lotID, eventType, b)
	return err
}

func nullableProxy(req BidRequest) any {
	if req.BidType == "proxy" && req.MaxAmount > 0 {
		return req.MaxAmount
	}
	return nil
}

func parsePage(page string) int {
	if page == "" {
		return 1
	}
	n, err := strconv.Atoi(page)
	if err != nil || n < 1 {
		return 1
	}
	return n
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
