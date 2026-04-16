## AuctionCore Backend Rebuild (Go)

Go was selected for this rebuild because the engine has heavy concurrency, strict latency targets, and transaction-sensitive paths (bid races, proxy loops, lot closing workers). Goroutines + channels, strong static typing, low GC pressure under high throughput, and mature Postgres/Redis libraries make Go a strong fit for predictable p95 latency.

## What is implemented

- Atomic bid processing with `SELECT ... FOR UPDATE` lot locking.
- Idempotency middleware using `FOR UPDATE SKIP LOCKED` and cached response replay.
- Server-side anti-snipe extensions inside the bid transaction.
- Synchronous proxy bid resolution loop (`auto_increment`) in the same transaction.
- Event append (`auction_events`) for accepted bids, anti-snipe, sold/passed lot closes.
- Settlement invoice creation when lots close as sold.
- Settlement payment worker with mock capture call, retry/backoff, overdue promotion.
- Per-bidder rate limiting with Redis Lua token-bucket (global and per-lot).
- WebSocket feed with Redis Pub/Sub fan-out and ping heartbeat.

## Bid Processing Flow

```mermaid
sequenceDiagram
  participant C as Client
  participant API as Bid API
  participant PG as Postgres
  participant R as Redis
  participant WS as WS Hub
  C->>API: POST /api/v1/lots/:id/bids + Idempotency-Key
  API->>R: Lua rate-limit checks
  API->>PG: idempotency lock/replay (SKIP LOCKED)
  API->>PG: BEGIN + lock lot row FOR UPDATE
  API->>PG: validate eligibility + increment
  API->>PG: insert bid + update lot snapshot
  API->>PG: resolve proxy chain in txn
  API->>PG: anti-snipe extension in txn
  API->>PG: append auction events
  API->>PG: COMMIT
  API->>R: publish auction event
  R-->>WS: fan-out payload
```

## Idempotency Design

- `Idempotency-Key` + `Bidder-ID` required.
- Middleware reads row with `FOR UPDATE SKIP LOCKED`.
- Locked in-flight row returns `409 request_in_progress`.
- Completed row returns stored `response_code` + `response_body`.
- New requests insert row, mark `locked=true`, then execute handler.
- On completion (or panic via `defer`) row is unlocked and response cached.
- TTL column (`expires_at`) supports cleanup strategy.

## Anti-Sniping + Proxy Interaction

- Each accepted bid updates lot and can trigger proxy auto-bids immediately.
- After proxy chain settles, anti-snipe check extends `closing_at` if within configured window.
- `closing -> open` transition is enforced by DB transition table + trigger.
- Infinite proxy loops are prevented by: minimum increment progression, same-bidder exclusion, and max iteration guard.

## Settlement Architecture

- Event-driven style: lot closer polls `closing` lots with `FOR UPDATE SKIP LOCKED`.
- Lot transitions:
  - sold: winner exists and reserve met (or no reserve)
  - passed: otherwise
- Sold lot creates invoice in same transaction.
- Settlement worker calls payment mock every cycle:
  - approved -> `paid` + `payment_ref`
  - declined -> retry up to 3 with backoff
  - exhausted -> `overdue`
- Idempotent capture: invoices with `payment_ref` are skipped.

## WebSocket Fan-Out

- Clients subscribe to `/ws/auctions/:id`.
- Server instances publish to Redis channel `auction:{id}`.
- Any instance with subscribers receives and forwards payload.
- Heartbeat ping every 10s; failed write closes connection.
- If Redis is down, cross-instance fan-out degrades until Redis recovers.

## Running Locally

1. `docker compose up -d`
2. Apply migration `db/migrations/001_init.sql` in Postgres.
3. Run mock services:
   - `go run ./mock-services/payment-gateway`
   - `go run ./mock-services/identity-verification`
4. Seed data: `go run ./seed`
5. Start API: `go run ./cmd/server`

Example bid:

```bash
curl -X POST http://localhost:9090/api/v1/lots/<lot_id>/bids \
  -H "Content-Type: application/json" \
  -H "Bidder-ID: <bidder_uuid>" \
  -H "Idempotency-Key: req-123" \
  -d '{"amount_cents":12500,"bid_type":"live"}'
```

## Metrics

- `bids_total{status}` (to be expanded from handler counters)
- `bid_processing_duration_seconds`
- `anti_snipe_triggers_total`
- `settlement_invoices_total{status}`

Prometheus endpoint: `/metrics`
