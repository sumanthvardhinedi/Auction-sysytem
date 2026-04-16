package bidders

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"

	"auction-core/internal/db"
	"github.com/go-chi/chi/v5"
)

type registrationRequest struct {
	AuctionID string `json:"auction_id"`
}

func RegisterBidderHandler(w http.ResponseWriter, r *http.Request) {
	var req registrationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	bidderID := chi.URLParam(r, "id")
	base := os.Getenv("IDENTITY_VERIFY_URL")
	if base == "" {
		base = "http://localhost:9092"
	}
	u := base + "/verify?bidder_id=" + url.QueryEscape(bidderID) + "&auction_id=" + url.QueryEscape(req.AuctionID)
	resp, err := http.Get(u)
	if err != nil || resp.StatusCode != http.StatusOK {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "identity_verification_failed"})
		return
	}
	defer resp.Body.Close()
	var data struct {
		Eligible             bool   `json:"eligible"`
		Tier                 string `json:"tier"`
		DepositRequiredCents int64  `json:"deposit_required_cents"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&data)

	_, err = db.DB.Exec(context.Background(),
		`INSERT INTO auction_registrations (auction_id, bidder_id, is_eligible, deposit_held)
		 VALUES ($1,$2,$3,$4)
		 ON CONFLICT (auction_id, bidder_id) DO UPDATE SET is_eligible=EXCLUDED.is_eligible, deposit_held=EXCLUDED.deposit_held`,
		req.AuctionID, bidderID, data.Eligible, data.DepositRequiredCents)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "registration_failed"})
		return
	}
	_, _ = db.DB.Exec(context.Background(), `UPDATE bidders SET verification_tier=$1 WHERE id=$2`, data.Tier, bidderID)
	writeJSON(w, http.StatusOK, map[string]any{"registered": true, "eligible": data.Eligible, "tier": data.Tier})
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
