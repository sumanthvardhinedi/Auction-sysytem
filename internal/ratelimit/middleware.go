package ratelimit

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"auction-core/internal/db"
	"github.com/go-chi/chi/v5"
)

const rateLimitLua = `
local key = KEYS[1]
local capacity = tonumber(ARGV[1])
local refill_per_sec = tonumber(ARGV[2])
local now = tonumber(ARGV[3])

local data = redis.call("HMGET", key, "tokens", "last")
local tokens = tonumber(data[1])
local last = tonumber(data[2])
if tokens == nil then tokens = capacity end
if last == nil then last = now end
local elapsed = now - last
tokens = math.min(capacity, tokens + elapsed * refill_per_sec)
if tokens < 1 then
  redis.call("HMSET", key, "tokens", tokens, "last", now)
  redis.call("EXPIRE", key, 120)
  return {0, math.floor(tokens), 1 - tokens}
end
tokens = tokens - 1
redis.call("HMSET", key, "tokens", tokens, "last", now)
redis.call("EXPIRE", key, 120)
return {1, math.floor(tokens), 0}
`

func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bidderID := r.Header.Get("Bidder-ID")
		if bidderID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bidder_id_required"})
			return
		}

		lotID := chi.URLParam(r, "id")
		now := float64(time.Now().Unix())
		ctx := context.Background()

		global := "rl:bidder:" + bidderID
		lot := "rl:bidder:" + bidderID + ":lot:" + lotID

		gRes, err := db.RDB.Eval(ctx, rateLimitLua, []string{global}, 60, 1, now).Result()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "rate_limit_failed"})
			return
		}
		lRes, err := db.RDB.Eval(ctx, rateLimitLua, []string{lot}, 10, float64(10)/60, now).Result()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "rate_limit_failed"})
			return
		}

		globalData := gRes.([]interface{})
		lotData := lRes.([]interface{})
		gAllowed := globalData[0].(int64) == 1
		lAllowed := lotData[0].(int64) == 1

		remaining := globalData[1].(int64)
		if lotData[1].(int64) < remaining {
			remaining = lotData[1].(int64)
		}

		if !gAllowed || !lAllowed {
			w.Header().Set("X-RateLimit-Limit", "60")
			w.Header().Set("X-RateLimit-Remaining", strconv.FormatInt(remaining, 10))
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Second*10).Unix(), 10))
			w.Header().Set("Retry-After", "1")
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate_limited"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
