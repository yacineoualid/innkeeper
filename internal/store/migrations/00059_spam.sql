-- SPDX-License-Identifier: AGPL-3.0-only
-- Spam and trust (ADR-0038).

-- +goose Up
ALTER TABLE mailboxes
    ADD COLUMN spam_level text NOT NULL DEFAULT 'normal' CHECK (spam_level IN ('off', 'careful', 'normal', 'strict')),
    -- Senders and domains whose mail always comes in, or never.
    ADD COLUMN allow_from text[] NOT NULL DEFAULT '{}',
    ADD COLUMN block_from text[] NOT NULL DEFAULT '{}';

-- What somebody chose for a server's mail server. One without a row has the usual.
CREATE TABLE node_mail (
    node_id uuid PRIMARY KEY REFERENCES nodes ON DELETE CASCADE,
    look_for_spam boolean NOT NULL DEFAULT true
);

-- +goose Down
DROP TABLE node_mail;
ALTER TABLE mailboxes DROP COLUMN spam_level, DROP COLUMN allow_from, DROP COLUMN block_from;
