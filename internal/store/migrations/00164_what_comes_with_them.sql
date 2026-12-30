-- SPDX-License-Identifier: AGPL-3.0-only
-- What comes with a client of another billing program besides contracts and what they owe (ADR-0071): domains, old bills
-- to read, and cards.

-- +goose Up
-- By when the first of their domains ends: they come first.
ALTER TABLE old_clients ADD COLUMN soon date;
-- A domain whose registrar did not answer comes later: its name, why it is not here yet, and when that was tried last.
ALTER TABLE old_moved
    ADD COLUMN name text NOT NULL DEFAULT '',
    ADD COLUMN waits text NOT NULL DEFAULT '',
    ADD COLUMN tried_at timestamptz,
    ADD CHECK (waits = '' OR kind = 'domain' AND subscription_id IS NULL AND tried_at IS NOT NULL);
CREATE INDEX old_moved_waits ON old_moved (tried_at) WHERE waits <> '';

-- The bills that the other program wrote, for people to read: they are in none of our sums. They come with the last
-- database, of all clients. Whoever comes finds theirs. Amounts are in ten-thousandths.
CREATE TABLE old_bills (
    seller_id uuid NOT NULL REFERENCES sellers ON DELETE CASCADE,
    -- That of the database, by which the old addresses know it. Number is what stands on it.
    id bigint NOT NULL,
    client bigint NOT NULL,
    number text NOT NULL,
    issued_on date NOT NULL,
    due_on date,
    paid_on date,
    -- As the other program calls it.
    status text NOT NULL,
    currency text NOT NULL,
    net bigint NOT NULL,
    tax bigint NOT NULL,
    total bigint NOT NULL,
    credit bigint NOT NULL,
    -- An array of {"text", "amount"}.
    lines jsonb NOT NULL,
    PRIMARY KEY (seller_id, id)
);
CREATE INDEX old_bills_client ON old_bills (seller_id, client, issued_on DESC, id DESC);

-- +goose Down
DROP TABLE old_bills;
ALTER TABLE old_moved DROP COLUMN tried_at, DROP COLUMN waits, DROP COLUMN name;
ALTER TABLE old_clients DROP COLUMN soon;
