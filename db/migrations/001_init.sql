CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE IF NOT EXISTS auction_houses (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  name VARCHAR(255) NOT NULL,
  slug VARCHAR(100) UNIQUE NOT NULL,
  currency CHAR(3) NOT NULL DEFAULT 'USD',
  buyer_premium_pct DECIMAL(5,4) NOT NULL DEFAULT 0.15,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS auctions (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  auction_house_id UUID NOT NULL REFERENCES auction_houses(id),
  title VARCHAR(255) NOT NULL,
  status VARCHAR(20) NOT NULL,
  scheduled_start TIMESTAMPTZ NOT NULL,
  scheduled_end TIMESTAMPTZ NOT NULL,
  actual_start TIMESTAMPTZ,
  actual_end TIMESTAMPTZ,
  anti_snipe_window_secs SMALLINT NOT NULL DEFAULT 120,
  anti_snipe_extension_secs SMALLINT NOT NULL DEFAULT 120,
  allow_proxy_bids BOOLEAN NOT NULL DEFAULT TRUE,
  require_verification BOOLEAN NOT NULL DEFAULT FALSE,
  version INT NOT NULL DEFAULT 1,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS lots (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  auction_id UUID NOT NULL REFERENCES auctions(id),
  lot_number VARCHAR(20) NOT NULL,
  title VARCHAR(255) NOT NULL,
  description TEXT,
  category VARCHAR(100),
  starting_bid BIGINT NOT NULL,
  reserve_price BIGINT,
  current_bid BIGINT NOT NULL,
  current_winner_id UUID,
  bid_count INT NOT NULL DEFAULT 0,
  status VARCHAR(20) NOT NULL,
  closing_at TIMESTAMPTZ,
  sold_at TIMESTAMPTZ,
  sold_price BIGINT,
  currency CHAR(3) NOT NULL,
  reserve_met BOOLEAN NOT NULL DEFAULT FALSE,
  version INT NOT NULL DEFAULT 1,
  UNIQUE(auction_id, lot_number)
);

CREATE TABLE IF NOT EXISTS bidders (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  email VARCHAR(255) UNIQUE NOT NULL,
  display_name VARCHAR(100) NOT NULL,
  verification_tier VARCHAR(20) NOT NULL DEFAULT 'basic',
  paddle_number VARCHAR(20),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS auction_registrations (
  auction_id UUID NOT NULL REFERENCES auctions(id),
  bidder_id UUID NOT NULL REFERENCES bidders(id),
  registered_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  deposit_held BIGINT,
  is_eligible BOOLEAN NOT NULL DEFAULT TRUE,
  PRIMARY KEY (auction_id, bidder_id)
);

CREATE TABLE IF NOT EXISTS bids (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  lot_id UUID NOT NULL REFERENCES lots(id),
  bidder_id UUID NOT NULL REFERENCES bidders(id),
  bid_type VARCHAR(20) NOT NULL,
  amount BIGINT NOT NULL,
  max_amount BIGINT,
  status VARCHAR(30) NOT NULL,
  idempotency_key VARCHAR(255),
  retry_count INT NOT NULL DEFAULT 0,
  placed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  processed_at TIMESTAMPTZ,
  outbid_at TIMESTAMPTZ,
  CONSTRAINT bid_positive CHECK (amount > 0)
);

CREATE TABLE IF NOT EXISTS lot_state_transitions (
  from_status VARCHAR(20) NOT NULL,
  to_status VARCHAR(20) NOT NULL,
  PRIMARY KEY (from_status, to_status)
);

INSERT INTO lot_state_transitions(from_status, to_status) VALUES
  ('pending', 'open'),
  ('open', 'closing'),
  ('open', 'withdrawn'),
  ('closing', 'sold'),
  ('closing', 'passed'),
  ('closing', 'open')
ON CONFLICT DO NOTHING;

CREATE OR REPLACE FUNCTION enforce_lot_state_machine() RETURNS trigger AS $$
BEGIN
  IF OLD.status = NEW.status THEN RETURN NEW; END IF;
  IF NOT EXISTS (
    SELECT 1 FROM lot_state_transitions
    WHERE from_status = OLD.status AND to_status = NEW.status
  ) THEN
    RAISE EXCEPTION 'Invalid lot transition: % -> %', OLD.status, NEW.status;
  END IF;
  RETURN NEW;
END; $$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS lot_state_guard ON lots;
CREATE TRIGGER lot_state_guard
  BEFORE UPDATE OF status ON lots
  FOR EACH ROW EXECUTE FUNCTION enforce_lot_state_machine();

CREATE TABLE IF NOT EXISTS bid_idempotency_keys (
  key VARCHAR(255) NOT NULL,
  bidder_id UUID NOT NULL,
  response_code INT NOT NULL,
  response_body JSONB NOT NULL,
  locked BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  expires_at TIMESTAMPTZ NOT NULL DEFAULT NOW() + INTERVAL '1 hour',
  PRIMARY KEY (key, bidder_id)
);

CREATE TABLE IF NOT EXISTS auction_events (
  id BIGSERIAL PRIMARY KEY,
  lot_id UUID NOT NULL,
  event_type VARCHAR(50) NOT NULL,
  payload JSONB NOT NULL,
  occurred_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS settlement_invoices (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  auction_id UUID NOT NULL REFERENCES auctions(id),
  bidder_id UUID NOT NULL,
  lot_id UUID NOT NULL,
  hammer_price BIGINT NOT NULL,
  buyer_premium BIGINT NOT NULL,
  total_due BIGINT NOT NULL,
  currency CHAR(3) NOT NULL,
  status VARCHAR(20) NOT NULL DEFAULT 'pending',
  payment_ref VARCHAR(100),
  due_date DATE NOT NULL,
  paid_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(lot_id)
);

CREATE INDEX IF NOT EXISTS idx_lots_status_closing ON lots(status, closing_at);
CREATE INDEX IF NOT EXISTS idx_bids_lot_placed ON bids(lot_id, placed_at DESC);
CREATE INDEX IF NOT EXISTS idx_events_lot_id ON auction_events(lot_id, occurred_at DESC);
