-- SPDX-License-Identifier: AGPL-3.0-only
-- What another billing program says itself of its clients (ADR-0070, decision 8), beside what was read of its database.

-- +goose Up
CREATE TABLE old_words (
    seller_id uuid PRIMARY KEY REFERENCES old_billings ON DELETE CASCADE,
    url text NOT NULL,
    -- It may be a machine in a private network.
    inside boolean NOT NULL DEFAULT false,
    -- The key, sealed. It goes as soon as every client was asked for.
    key_sealed bytea,
    asked_by uuid REFERENCES users ON DELETE SET NULL,
    -- Since when Innkeeper asks, until it is done or somebody stops it.
    asking_since timestamptz,
    asked_at timestamptz,
    -- Why it stopped before the end.
    problem text NOT NULL DEFAULT '',
    CHECK ((asking_since IS NULL) = (key_sealed IS NULL))
);

CREATE TABLE old_said (
    seller_id uuid NOT NULL REFERENCES old_words ON DELETE CASCADE,
    client bigint NOT NULL,
    -- In ten-thousandths, as whmcs.Amount.
    owed bigint NOT NULL,
    credit bigint NOT NULL,
    -- What is owed was said without cents.
    whole boolean NOT NULL DEFAULT false,
    -- The program does not know the client any more.
    gone boolean NOT NULL DEFAULT false,
    PRIMARY KEY (seller_id, client)
);

-- +goose Down
DROP TABLE old_said;
DROP TABLE old_words;
