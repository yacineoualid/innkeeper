-- SPDX-License-Identifier: AGPL-3.0-only
-- What goes out in the name of a brand (ADR-0067, decisions 18 to 23).

-- +goose Up
-- At whose address somebody wrote who may be nobody's customer. The answer comes from there.
ALTER TABLE cancellations ADD COLUMN brand_id uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001' REFERENCES brands;
ALTER TABLE withdrawals ADD COLUMN brand_id uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001' REFERENCES brands;
ALTER TABLE reports ADD COLUMN brand_id uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001' REFERENCES brands;

-- Whose customers write to a mailbox, and see its address in what they get. NULL: those of every
-- brand. One of today has the name of the first in its address, most likely.
ALTER TABLE support_mailboxes ADD COLUMN brand_id uuid DEFAULT '00000000-0000-4000-8000-000000000001' REFERENCES brands;

-- From which address the emails of a brand come, and through which relay. Without a row, those of
-- the installation; without a host, its relay.
CREATE TABLE brand_senders (
    brand_id uuid PRIMARY KEY REFERENCES brands ON DELETE CASCADE,
    address text NOT NULL,
    host text NOT NULL DEFAULT '',
    port integer NOT NULL DEFAULT 0 CHECK (port BETWEEN 0 AND 65535),
    username text NOT NULL DEFAULT '',
    password_sealed bytea,
    -- What came of the last email.
    sent_at timestamptz,
    problem text NOT NULL DEFAULT '',
    failed_at timestamptz,
    updated_at timestamptz NOT NULL,
    CHECK (host <> '' OR (port = 0 AND username = '' AND password_sealed IS NULL))
);

-- +goose Down
DROP TABLE brand_senders;
ALTER TABLE support_mailboxes DROP COLUMN brand_id;
ALTER TABLE reports DROP COLUMN brand_id;
ALTER TABLE withdrawals DROP COLUMN brand_id;
ALTER TABLE cancellations DROP COLUMN brand_id;
