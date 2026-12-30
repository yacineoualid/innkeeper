-- SPDX-License-Identifier: AGPL-3.0-only
-- What was read of another billing program, for a try (ADR-0070). It changes nothing else.

-- +goose Up
CREATE TABLE old_billings (
    seller_id uuid PRIMARY KEY REFERENCES sellers ON DELETE CASCADE,
    program text NOT NULL DEFAULT 'whmcs' CHECK (program IN ('whmcs')),
    -- A dump that is being uploaded: its name and size, and the SHA-256 of its first MiB, by which it is known
    -- again. It lies in the control plane's folder until it is read.
    file_name text NOT NULL DEFAULT '',
    file_size bigint NOT NULL DEFAULT 0 CHECK (file_size >= 0),
    file_beginning bytea NOT NULL DEFAULT '',
    file_at timestamptz,
    file_by uuid REFERENCES users ON DELETE SET NULL,
    -- Since when it is read, and why the last one could not be.
    reading_since timestamptz,
    problem text NOT NULL DEFAULT '',
    -- What was read, as innkeeper's whmcs.Book in JSON, compressed. There is nothing secret in it, but the names and
    -- addresses of all clients.
    book bytea,
    read_at timestamptz,
    read_by uuid REFERENCES users ON DELETE SET NULL,
    -- What somebody has decided. It is kept from one dump to the next.
    answers jsonb NOT NULL DEFAULT '{}',
    -- When it was used last: it goes by itself some time after that.
    used_at timestamptz NOT NULL,
    CHECK ((book IS NULL) = (read_at IS NULL)),
    CHECK ((file_name = '') = (file_at IS NULL)),
    CHECK (reading_since IS NULL OR file_name <> '')
);

-- +goose Down
DROP TABLE old_billings;
