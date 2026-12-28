-- SPDX-License-Identifier: AGPL-3.0-only
-- The status page (ADR-0055, decisions 11 to 15).

-- +goose Up
CREATE TABLE status_settings (
    only_one boolean PRIMARY KEY DEFAULT true CHECK (only_one),
    -- Whether there is a page.
    shown boolean NOT NULL DEFAULT false,
    -- Whether what Innkeeper finds stands on it by itself.
    by_itself boolean NOT NULL DEFAULT true,
    -- When the control plane last looked: if that is long ago, it was away.
    looked_at timestamptz
);
INSERT INTO status_settings DEFAULT VALUES;

-- What a server is called on the page. Its host name is nobody's business.
CREATE TABLE status_servers (
    node_id uuid PRIMARY KEY REFERENCES nodes ON DELETE CASCADE,
    name text NOT NULL
);

-- Faults, and work that is planned.
CREATE TABLE status_entries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    work boolean NOT NULL,
    -- NULL: all servers.
    node_id uuid REFERENCES nodes ON DELETE CASCADE,
    parts text[] NOT NULL CHECK (cardinality(parts) > 0 AND parts <@ ARRAY['sites', 'email', 'databases', 'panel', 'dns']),
    state text NOT NULL CHECK (state IN ('trouble', 'away')),
    began_at timestamptz NOT NULL,
    -- NULL: it goes on. For work, when it is planned to end.
    ends_at timestamptz,
    -- What Innkeeper found, and the alert that it was.
    found boolean NOT NULL DEFAULT false,
    alert_id uuid UNIQUE REFERENCES alerts ON DELETE SET NULL,
    shown boolean NOT NULL DEFAULT true,
    false_alarm boolean NOT NULL DEFAULT false,
    -- For work: whether its customers get a letter, and when they did.
    email boolean NOT NULL DEFAULT false,
    emailed_at timestamptz,
    emailed_customers integer NOT NULL DEFAULT 0,
    -- The letter is the second one, as something has changed.
    again boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    CHECK (ends_at >= began_at),
    CHECK (NOT work OR ends_at IS NOT NULL AND NOT found),
    CHECK (NOT email OR work)
);
CREATE INDEX status_entries_ends ON status_entries (ends_at);

CREATE TABLE status_words (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    entry_id uuid NOT NULL REFERENCES status_entries ON DELETE CASCADE,
    at timestamptz NOT NULL,
    -- One of them can be empty.
    english text NOT NULL,
    german text NOT NULL,
    CHECK (english <> '' OR german <> '')
);
CREATE INDEX status_words_entry ON status_words (entry_id, at);

-- +goose Down
DROP TABLE status_words;
DROP TABLE status_entries;
DROP TABLE status_servers;
DROP TABLE status_settings;
