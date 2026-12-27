-- SPDX-License-Identifier: AGPL-3.0-only
-- A bank warns that somebody paid with the card of somebody else (ADR-0052, decision 13).

-- +goose Up
-- fraud: a bank says that the owner of the card did not pay.
ALTER TABLE suspensions DROP CONSTRAINT suspensions_kind_check;
ALTER TABLE suspensions ADD CONSTRAINT suspensions_kind_check CHECK (kind IN ('staff', 'fraud', 'unpaid', 'ended'));

-- One for each payment, whether the bank warned or took the money back at once.
CREATE TABLE fraud_warnings (
    attempt_id uuid PRIMARY KEY REFERENCES payment_attempts,
    -- Why, in the word of the payment service.
    reason text NOT NULL,
    -- The bank has taken the money back.
    taken boolean NOT NULL,
    -- Innkeeper suspended the customer's projects, as they were new.
    stopped boolean NOT NULL,
    heard_at timestamptz NOT NULL,
    -- open: nobody has decided. let_go: all is well. gave_back: the money went back, and all of
    -- theirs ended.
    state text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'let_go', 'gave_back')),
    decided_at timestamptz,
    decided_by uuid REFERENCES users ON DELETE SET NULL,
    CHECK ((state = 'open') = (decided_at IS NULL))
);
CREATE INDEX fraud_warnings_open ON fraud_warnings (heard_at) WHERE state = 'open';

-- +goose Down
DROP TABLE fraud_warnings;
DELETE FROM suspensions WHERE kind = 'fraud';
ALTER TABLE suspensions DROP CONSTRAINT suspensions_kind_check;
ALTER TABLE suspensions ADD CONSTRAINT suspensions_kind_check CHECK (kind IN ('staff', 'unpaid', 'ended'));
