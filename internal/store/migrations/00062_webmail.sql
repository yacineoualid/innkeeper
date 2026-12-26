-- SPDX-License-Identifier: AGPL-3.0-only
-- Mailboxes that are open in webmail from the panel, without their passwords (ADR-0039,
-- decision 10), so that they can be closed once whoever opened one has no access to the
-- project any longer.

-- +goose Up
CREATE TABLE mailbox_openings (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    -- The panel's session in which it was opened.
    session_id uuid NOT NULL,
    -- What the server calls it.
    opening text NOT NULL,
    ends_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE mailbox_openings;
