-- SPDX-License-Identifier: AGPL-3.0-only
-- Cards that clients have saved with another billing program (ADR-0071, decision 18): it is asked for each who is here.

-- +goose Up
CREATE TABLE old_cards (
    seller_id uuid PRIMARY KEY REFERENCES old_moves ON DELETE CASCADE,
    url text NOT NULL,
    -- It may be a machine in a private network.
    inside boolean NOT NULL DEFAULT false,
    -- The key, sealed. It goes as soon as every client was asked for.
    key_sealed bytea,
    asked_by uuid REFERENCES users ON DELETE SET NULL,
    asking_since timestamptz,
    asked_at timestamptz,
    -- Why it stopped before the end.
    problem text NOT NULL DEFAULT '',
    CHECK ((asking_since IS NULL) = (key_sealed IS NULL))
);

ALTER TABLE old_clients
    -- What came of their card. Empty as long as nobody has asked. kept: they pay with it here. there: they had another way
    -- here already. none: they have saved none. elsewhere: it is at a service that we do not have. gone: the payment
    -- service does not have it any more. taken: it is that of another customer here.
    ADD COLUMN card text NOT NULL DEFAULT '' CHECK (card IN ('', 'kept', 'there', 'none', 'elsewhere', 'gone', 'taken')),
    ADD COLUMN way_id uuid REFERENCES ways_to_pay ON DELETE SET NULL;

-- +goose Down
ALTER TABLE old_clients DROP COLUMN way_id, DROP COLUMN card;
DROP TABLE old_cards;
