package idempotency

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"auction-core/internal/db"
	"github.com/jackc/pgx/v5"
)

func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Idempotency-Key")
		if key == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "idempotency_key_required"})
			return
		}

		bidderID := r.Header.Get("Bidder-ID")
		if bidderID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bidder_id_required"})
			return
		}

		ctx := context.Background()
		tx, err := db.DB.Begin(ctx)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "idempotency_begin_failed"})
			return
		}
		defer tx.Rollback(ctx)

		var responseCode int
		var responseBody []byte
		var locked bool

		err = tx.QueryRow(ctx,
			`SELECT response_code, response_body, locked
			 FROM bid_idempotency_keys
			 WHERE key=$1 AND bidder_id=$2
			 FOR UPDATE SKIP LOCKED`,
			key, bidderID).Scan(&responseCode, &responseBody, &locked)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "request_in_progress"})
			return
		}
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = tx.Exec(ctx,
				`INSERT INTO bid_idempotency_keys (key, bidder_id, response_code, response_body, locked)
				 VALUES ($1, $2, 0, '{}'::jsonb, TRUE)
				 ON CONFLICT DO NOTHING`, key, bidderID)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "idempotency_insert_failed"})
				return
			}

			err = tx.QueryRow(ctx,
				`SELECT response_code, response_body, locked
				 FROM bid_idempotency_keys
				 WHERE key=$1 AND bidder_id=$2
				 FOR UPDATE SKIP LOCKED`, key, bidderID).Scan(&responseCode, &responseBody, &locked)
			if err != nil {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "request_in_progress"})
				return
			}
		}

		if !locked && responseCode > 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(responseCode)
			_, _ = w.Write(responseBody)
			return
		}

		_, err = tx.Exec(ctx,
			`UPDATE bid_idempotency_keys SET locked=TRUE WHERE key=$1 AND bidder_id=$2`,
			key, bidderID)
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "request_in_progress"})
			return
		}

		if err = tx.Commit(ctx); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "idempotency_commit_failed"})
			return
		}

		recorder := &responseRecorder{ResponseWriter: w}
		recorder.statusCode = http.StatusOK

		defer func() {
			if rec := recover(); rec != nil {
				_, _ = db.DB.Exec(ctx,
					`UPDATE bid_idempotency_keys SET locked=FALSE WHERE key=$1 AND bidder_id=$2`,
					key, bidderID)
				panic(rec)
			}
		}()

		next.ServeHTTP(recorder, r)
		bodyJSON := recorder.body
		if !json.Valid(bodyJSON) {
			bodyJSON, _ = json.Marshal(map[string]string{"message": string(recorder.body)})
		}
		_, _ = db.DB.Exec(ctx,
			`UPDATE bid_idempotency_keys
			 SET locked=FALSE,
			     response_code=$1,
			     response_body=$2
			 WHERE key=$3 AND bidder_id=$4`,
			recorder.statusCode,
			bodyJSON,
			key,
			bidderID,
		)
	})
}

type responseRecorder struct {
	http.ResponseWriter
	statusCode int
	body       []byte
}

func (r *responseRecorder) WriteHeader(code int) {
	r.statusCode = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	r.body = append(r.body, b...)
	return r.ResponseWriter.Write(b)
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
