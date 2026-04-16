package main

import (
	"encoding/json"
	"net/http"
	"strings"
)

func main() {
	http.HandleFunc("/verify", func(w http.ResponseWriter, r *http.Request) {
		bidderID := r.URL.Query().Get("bidder_id")
		tier := "basic"
		deposit := int64(0)
		if strings.HasSuffix(bidderID, "a") || strings.HasSuffix(bidderID, "b") {
			tier = "premium"
			deposit = 50000
		} else if len(bidderID) > 0 {
			tier = "verified"
			deposit = 10000
		}
		writeJSON(w, http.StatusOK, map[string]any{"eligible": true, "tier": tier, "deposit_required_cents": deposit})
	})
	_ = http.ListenAndServe(":9092", nil)
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
