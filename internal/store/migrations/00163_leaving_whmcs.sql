-- SPDX-License-Identifier: AGPL-3.0-only
-- Who came from another billing program, and what became of what they had there (ADR-0071). Unlike what was read of its
-- database, this stays.

-- +goose Up
-- The day on which a firm moves.
CREATE TABLE old_moves (
    seller_id uuid PRIMARY KEY REFERENCES sellers ON DELETE CASCADE,
    program text NOT NULL DEFAULT 'whmcs' CHECK (program IN ('whmcs')),
    -- Since when the other program writes no bills any more, as somebody has said.
    stopped_at timestamptz,
    stopped_by uuid REFERENCES users ON DELETE SET NULL
);

-- When what is read now was sent: clients come from a database that was sent after the other program was stopped.
ALTER TABLE old_billings ADD COLUMN sent_at timestamptz;

CREATE TABLE old_clients (
    seller_id uuid NOT NULL REFERENCES old_moves ON DELETE CASCADE,
    -- Their number there.
    client bigint NOT NULL,
    -- waiting: they come as soon as it is their turn. here: they are here. not: it did not work, and nothing was changed.
    -- back: they were here, and went back.
    state text NOT NULL CHECK (state IN ('waiting', 'here', 'not', 'back')),
    problem text NOT NULL DEFAULT '',
    asked_at timestamptz NOT NULL,
    asked_by uuid REFERENCES users ON DELETE SET NULL,
    -- The brand of a customer who is made for them.
    brand_id uuid NOT NULL REFERENCES brands,
    -- Who they are here; null for one who is not, or is gone.
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    came_at timestamptz,
    -- What the move has made, and takes away again with them: the customer, and their billing details.
    made_customer boolean NOT NULL DEFAULT false,
    made_buyer boolean NOT NULL DEFAULT false,
    PRIMARY KEY (seller_id, client),
    CHECK (state <> 'here' OR came_at IS NOT NULL)
);
CREATE INDEX old_clients_waiting ON old_clients (asked_at, client) WHERE state = 'waiting';
CREATE UNIQUE INDEX old_clients_customer ON old_clients (seller_id, customer_id) WHERE state = 'here';

-- What they had there, and what it is here. A bill is known by the number that stands on it.
CREATE TABLE old_moved (
    seller_id uuid NOT NULL,
    client bigint NOT NULL,
    kind text NOT NULL CHECK (kind IN ('service', 'addon', 'domain', 'item', 'bill')),
    number text NOT NULL,
    subscription_id uuid REFERENCES subscriptions ON DELETE SET NULL,
    invoice_id uuid REFERENCES invoices ON DELETE SET NULL,
    -- How it was with a project before, in JSON.
    was jsonb,
    PRIMARY KEY (seller_id, kind, number),
    FOREIGN KEY (seller_id, client) REFERENCES old_clients ON DELETE CASCADE
);
CREATE INDEX old_moved_client ON old_moved (seller_id, client);

-- What products there are here.
CREATE TABLE old_products (
    seller_id uuid NOT NULL REFERENCES old_moves ON DELETE CASCADE,
    key text NOT NULL,
    product_id uuid NOT NULL REFERENCES products ON DELETE CASCADE,
    PRIMARY KEY (seller_id, key)
);

-- What something is called on this customer's bills and pages, instead of what the product is: such as the work that was
-- done, or the domain on another server that it is for.
ALTER TABLE subscriptions ADD COLUMN called text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE subscriptions DROP COLUMN called;
DROP TABLE old_products;
DROP TABLE old_moved;
DROP TABLE old_clients;
ALTER TABLE old_billings DROP COLUMN sent_at;
DROP TABLE old_moves;
