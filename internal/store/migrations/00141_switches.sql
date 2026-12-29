-- SPDX-License-Identifier: AGPL-3.0-only
-- An account of a running server is switched over to its project here (ADR-0064).

-- +goose Up
CREATE TABLE switches (
    move_id uuid PRIMARY KEY REFERENCES moves ON DELETE CASCADE,
    old_server_id uuid NOT NULL REFERENCES old_servers ON DELETE CASCADE,
    -- What was wanted last. read: the records are read. ready: they are shortened. switch. lead:
    -- what did not work after the project was opened is done again. back: the old server
    -- serves the account again.
    job text NOT NULL CHECK (job IN ('read', 'ready', 'switch', 'lead', 'back')),
    -- waiting: for its turn. failed: with the problem, as sentences.
    state text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'running', 'done', 'failed')),
    problem text NOT NULL DEFAULT '',
    -- What could not be done although the rest was, as sentences.
    notes text[] NOT NULL DEFAULT '{}',
    wanted_by uuid REFERENCES users ON DELETE SET NULL,
    wanted_at timestamptz NOT NULL,
    -- Nothing is done before this: it is the time that somebody chose, or that of another try.
    not_before timestamptz,
    -- Somebody does not want it any more. It ends if the project is not open yet.
    cancelled boolean NOT NULL DEFAULT false,
    -- What it is at, since when, and what the server was asked for: it knows it by the ID.
    step text NOT NULL DEFAULT '',
    step_at timestamptz,
    task uuid NOT NULL DEFAULT gen_random_uuid(),
    asked_at timestamptz,
    -- The same for what makes the pause longer meanwhile.
    renewal uuid NOT NULL DEFAULT gen_random_uuid(),
    renewal_asked_at timestamptz,
    -- The old sites show that they are moving, since when, until when at least, and until when
    -- they did, once they lead on.
    paused_at timestamptz,
    paused_until timestamptz,
    unpaused_at timestamptz,
    -- Databases and mailboxes that could not be fetched before the pause either.
    known_problems text[] NOT NULL DEFAULT '{}',
    -- The records on the old server, as JSON of internal/moves, compressed with gzip.
    zones bytea,
    zones_at timestamptz,
    ready_at timestamptz,
    noticed_at timestamptz,
    -- What was changed there so far, in this order, and how it leads on: both are needed to
    -- go back.
    changes bytea,
    led bytea,
    -- Visitors of the account are to come here.
    here boolean NOT NULL DEFAULT false,
    switched_at timestamptz,
    back_at timestamptz
);
CREATE INDEX switches_open ON switches (old_server_id) WHERE state IN ('waiting', 'running');

-- An old server leads the mail of a domain on to here, so it is taken although the domain's MX
-- record does not lead here yet.
ALTER TABLE mail_domains ADD COLUMN led boolean NOT NULL DEFAULT false;

ALTER TABLE old_servers
    -- How many switches in a row did not work. After three, the rest waits for a person.
    ADD COLUMN switches_failed integer NOT NULL DEFAULT 0,
    ADD COLUMN switches_held boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE mail_domains DROP COLUMN led;
ALTER TABLE old_servers DROP COLUMN switches_failed, DROP COLUMN switches_held;
DROP TABLE switches;
