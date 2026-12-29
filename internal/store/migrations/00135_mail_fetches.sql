-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up

-- Mail that comes from a mailbox on another server, over IMAP (ADR-0061).
CREATE TABLE mail_fetches (
    mailbox_id uuid PRIMARY KEY REFERENCES mailboxes ON DELETE CASCADE,
    host text NOT NULL,
    -- 993 is encrypted from the first byte on, and 143 with STARTTLS.
    port integer NOT NULL CHECK (port IN (143, 993)),
    username text NOT NULL,
    -- Sealed. It goes at forget_at, or when somebody ends the fetching.
    password_sealed bytea,
    forget_at timestamptz NOT NULL,
    -- Whether it is fetched again each hour until then.
    hourly boolean NOT NULL,
    -- waiting: for the server to begin. fetching: it goes on. done, failed: what came of the
    -- last time. ended: nothing is fetched any more, and the password is gone.
    state text NOT NULL CHECK (state IN ('waiting', 'fetching', 'done', 'failed', 'ended')),
    problem text NOT NULL DEFAULT '',
    -- When it is to be fetched next; the server knows each time by its attempt.
    next_at timestamptz,
    attempt uuid NOT NULL DEFAULT gen_random_uuid(),
    began_at timestamptz,
    -- How far the server is.
    at text NOT NULL DEFAULT '',
    bytes_read bigint NOT NULL DEFAULT 0 CHECK (bytes_read >= 0),
    -- What came of the last time that went well, and how much came in all.
    fetched_at timestamptz,
    messages bigint NOT NULL DEFAULT 0,
    there bigint NOT NULL DEFAULT 0,
    same boolean NOT NULL DEFAULT false,
    brought bigint NOT NULL DEFAULT 0,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    CHECK (state NOT IN ('waiting', 'fetching') OR password_sealed IS NOT NULL)
);
CREATE INDEX mail_fetches_next ON mail_fetches (next_at) WHERE next_at IS NOT NULL;
CREATE INDEX mail_fetches_forget ON mail_fetches (forget_at) WHERE password_sealed IS NOT NULL;

-- +goose Down
DROP TABLE mail_fetches;
