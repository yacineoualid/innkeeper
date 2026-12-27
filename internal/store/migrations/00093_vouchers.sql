-- SPDX-License-Identifier: AGPL-3.0-only
-- Vouchers, with which somebody pays less (ADR-0051).

-- +goose Up
CREATE TABLE vouchers (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- As people write it, in capital letters.
    code text NOT NULL UNIQUE CHECK (code ~ '^[A-Z0-9][A-Z0-9-]{1,30}[A-Z0-9]$'),
    kind text NOT NULL CHECK (kind IN ('percent', 'amount', 'no_fee')),
    -- In hundredths of a percent.
    percent integer CHECK (percent BETWEEN 1 AND 10000),
    amount bigint CHECK (amount > 0),
    currency text,
    -- For how many periods it holds. NULL for as long as somebody has it.
    periods integer CHECK (periods BETWEEN 1 AND 120),
    -- What it can be used for. None for everything.
    only_products uuid[] NOT NULL DEFAULT '{}',
    only_periods text[] NOT NULL DEFAULT '{}',
    new_only boolean NOT NULL DEFAULT false,
    -- NULL for no limit.
    most_uses integer CHECK (most_uses > 0),
    uses integer NOT NULL DEFAULT 0,
    holds_from date,
    holds_to date,
    -- For the staff.
    note text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    stopped_at timestamptz,
    CHECK ((kind = 'percent') = (percent IS NOT NULL)),
    CHECK ((kind = 'amount') = (amount IS NOT NULL) AND (amount IS NULL) = (currency IS NULL)),
    CHECK (kind <> 'no_fee' OR periods = 1),
    CHECK (holds_to >= holds_from)
);

-- What somebody pays less, as it was promised to them. It ends with the subscription: what
-- comes in its place costs what it costs.
ALTER TABLE subscriptions
    ADD COLUMN voucher_id uuid REFERENCES vouchers,
    -- For how many more periods. NULL for as long as they have it.
    ADD COLUMN voucher_left integer CHECK (voucher_left >= 0),
    ADD CHECK (voucher_id IS NOT NULL OR voucher_left IS NULL);
CREATE INDEX subscriptions_voucher ON subscriptions (voucher_id) WHERE voucher_id IS NOT NULL;

-- What was promised stays: only the notes, the count and the end of a voucher change.
-- +goose StatementBegin
CREATE FUNCTION vouchers_keep_their_word() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (to_jsonb(NEW) - 'uses' - 'note' - 'stopped_at' - 'created_by') = (to_jsonb(OLD) - 'uses' - 'note' - 'stopped_at' - 'created_by') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'a voucher keeps what it promises: make another one';
END $$;
-- +goose StatementEnd
CREATE TRIGGER vouchers_keep_their_word BEFORE UPDATE ON vouchers FOR EACH ROW EXECUTE FUNCTION vouchers_keep_their_word();

-- +goose Down
ALTER TABLE subscriptions DROP COLUMN voucher_left, DROP COLUMN voucher_id;
DROP TABLE vouchers;
DROP FUNCTION vouchers_keep_their_word;
