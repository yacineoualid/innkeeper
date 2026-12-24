-- SPDX-License-Identifier: AGPL-3.0-only
-- What is wrong with servers and sites (ADR-0029, decisions 5 to 8).

-- +goose Up

-- Whether the site's server checks that it answers.
ALTER TABLE sites ADD COLUMN watched boolean NOT NULL DEFAULT true;

-- How the checks of each site went.
CREATE TABLE site_checks (
    site_id uuid PRIMARY KEY REFERENCES sites ON DELETE CASCADE,
    checked_at timestamptz NOT NULL,
    -- How many in a row went well, or failed: one of the two is 0.
    good integer NOT NULL,
    bad integer NOT NULL,
    -- What was wrong at the last one, or empty.
    problem text NOT NULL,
    took_ms integer NOT NULL
);

CREATE TABLE alerts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site')),
    -- What it is about: a path, the number of a service, or a domain.
    subject text NOT NULL,
    node_id uuid NOT NULL REFERENCES nodes ON DELETE CASCADE,
    site_id uuid REFERENCES sites ON DELETE CASCADE,
    -- Something breaks soon, or is broken.
    grave boolean NOT NULL,
    summary text NOT NULL,
    began_at timestamptz NOT NULL,
    ended_at timestamptz,
    -- When an email last had it, and whether it was grave then.
    told_at timestamptz,
    told_grave boolean NOT NULL DEFAULT false,
    -- Whether an email said that it is over, or none has to.
    end_told boolean NOT NULL DEFAULT false
);
-- The same thing is wrong only once at a time.
CREATE UNIQUE INDEX alerts_open ON alerts (kind, node_id, site_id, subject) NULLS NOT DISTINCT WHERE ended_at IS NULL;
CREATE INDEX alerts_ended ON alerts (ended_at);

INSERT INTO notices (topic) VALUES ('alerts');

-- What came of the last calls of the watchdog outside.
CREATE TABLE watchdog_status (
    id boolean PRIMARY KEY DEFAULT true CHECK (id),
    called_at timestamptz,
    problem text NOT NULL DEFAULT ''
);
INSERT INTO watchdog_status DEFAULT VALUES;

-- +goose Down

DROP TABLE watchdog_status;
DELETE FROM notices WHERE topic = 'alerts';
DROP TABLE alerts;
DROP TABLE site_checks;
ALTER TABLE sites DROP COLUMN watched;
