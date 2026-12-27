-- SPDX-License-Identifier: AGPL-3.0-only
-- A way to pay that is kept, and bills that are paid by themselves (ADR-0049, decisions 7, 8
-- and 14 to 16).

-- +goose Up
-- The entry of a customer at a payment service.
CREATE TABLE payers (
    service_id uuid NOT NULL REFERENCES payment_services,
    payer_id text NOT NULL,
    -- NULL once the customer is gone. Then the service forgets it, too.
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    PRIMARY KEY (service_id, payer_id),
    UNIQUE (service_id, customer_id)
);

-- What somebody allowed the host to take money from. The service has the number, and we have
-- its name for it. The rest is what people see, and the proof that somebody agreed.
CREATE TABLE ways_to_pay (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    service_id uuid NOT NULL REFERENCES payment_services,
    -- NULL once the customer is gone: the proof stays as long as a bank may ask for it.
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    way_id text NOT NULL,
    kind text NOT NULL,
    brand text NOT NULL DEFAULT '',
    last4 text NOT NULL DEFAULT '',
    -- When a card ends; 0 for what does not.
    ends_month integer NOT NULL DEFAULT 0 CHECK (ends_month BETWEEN 0 AND 12),
    ends_year integer NOT NULL DEFAULT 0 CHECK (ends_year BETWEEN 0 AND 9999),
    -- The words that stood next to the tick, when and from where. Bills that are due on this
    -- day or later, where the seller is, are paid with it.
    agreed_text text NOT NULL,
    agreed_at timestamptz NOT NULL,
    agreed_on date NOT NULL,
    agreed_ip inet,
    -- The customer or the staff removed it, or another one took its place. Then the service
    -- forgets it, too.
    removed_at timestamptz,
    forgotten_at timestamptz,
    CHECK (forgotten_at IS NULL OR removed_at IS NOT NULL)
);
CREATE UNIQUE INDEX ways_to_pay_one ON ways_to_pay (customer_id) WHERE removed_at IS NULL;
CREATE INDEX ways_to_pay_way ON ways_to_pay (service_id, way_id);
CREATE INDEX ways_to_pay_leftover ON ways_to_pay (id) WHERE forgotten_at IS NULL AND (removed_at IS NOT NULL OR customer_id IS NULL);

-- The address at which a way to pay can be kept without a bill.
CREATE TABLE keep_links (
    token text PRIMARY KEY DEFAULT replace(gen_random_uuid()::text, '-', ''),
    service_id uuid NOT NULL REFERENCES payment_services,
    customer_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    -- The service's name for it, once somebody began, and what they agreed to.
    setup_id text,
    agreed_text text NOT NULL DEFAULT '',
    agreed_at timestamptz,
    agreed_ip inet,
    done_at timestamptz
);
CREATE INDEX keep_links_customer ON keep_links (customer_id);

ALTER TABLE payment_attempts
    -- Whoever pays wants it kept for the next bills, and agreed to these words.
    ADD COLUMN keep boolean NOT NULL DEFAULT false,
    ADD COLUMN agreed_text text NOT NULL DEFAULT '',
    ADD COLUMN agreed_at timestamptz,
    ADD COLUMN agreed_ip inet,
    -- Innkeeper takes the money with a way that was kept, and when it knew what came of it.
    ADD COLUMN by_itself boolean NOT NULL DEFAULT false,
    ADD COLUMN way_id uuid REFERENCES ways_to_pay,
    ADD COLUMN taken_at timestamptz,
    ADD CHECK (by_itself = (way_id IS NOT NULL)),
    ADD CHECK (keep = (agreed_at IS NOT NULL));
CREATE INDEX payment_attempts_to_take ON payment_attempts (created_at) WHERE by_itself AND taken_at IS NULL AND finished_at IS NULL;

-- +goose Down
DROP INDEX payment_attempts_to_take;
ALTER TABLE payment_attempts DROP COLUMN taken_at, DROP COLUMN way_id, DROP COLUMN by_itself, DROP COLUMN agreed_ip, DROP COLUMN agreed_at, DROP COLUMN agreed_text, DROP COLUMN keep;
DROP TABLE keep_links;
DROP TABLE ways_to_pay;
DROP TABLE payers;
