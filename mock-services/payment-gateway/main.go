package main

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"time"
)

func main() {
	rand.Seed(time.Now().UnixNano())
	declineRate := 10
	if v := os.Getenv("DECLINE_RATE_PCT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			declineRate = n
		}
	}
	http.HandleFunc("/capture", func(w http.ResponseWriter, r *http.Request) {
		if rand.Intn(100) < declineRate {
			writeJSON(w, http.StatusPaymentRequired, map[string]any{"status": "declined", "decline_reason": "insufficient_funds"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"payment_ref": "PAY-" + strconv.Itoa(rand.Intn(999999)), "status": "approved"})
	})
	_ = http.ListenAndServe(":9091", nil)
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
