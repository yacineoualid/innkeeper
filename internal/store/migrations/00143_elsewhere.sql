-- SPDX-License-Identifier: AGPL-3.0-only
-- What a program of the host's sells of what runs here, such as WHMCS (ADR-0065).

-- +goose Up

-- Whom the program knows, by its own number for them.
CREATE TABLE elsewhere_clients (
    program_id uuid NOT NULL REFERENCES programs ON DELETE CASCADE,
    number text NOT NULL,
    customer_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    -- Who comes from there; null until there is somebody, or for one who has an account already
    -- that has more than this.
    user_id uuid REFERENCES users ON DELETE SET NULL,
    -- What the program said last.
    email text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    PRIMARY KEY (program_id, number)
);
CREATE INDEX elsewhere_clients_customer ON elsewhere_clients (customer_id);

-- The projects that it looks after. One that is removed stays in here, as it may come back.
CREATE TABLE elsewhere_services (
    project_id uuid PRIMARY KEY REFERENCES hosting_accounts ON DELETE CASCADE,
    program_id uuid NOT NULL REFERENCES programs ON DELETE CASCADE,
    -- The program's own number for it; null until it asks for a project that was given to it.
    number text,
    client_number text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    -- When somebody of the staff gave it to the program, and who; null for one that it made.
    given_at timestamptz,
    given_by uuid REFERENCES users ON DELETE SET NULL
);
CREATE INDEX elsewhere_services_program ON elsewhere_services (program_id, number);

-- Links with which a program lets somebody into the panel, once.
CREATE TABLE sign_in_links (
    -- SHA-256 of the token; the token itself is never stored.
    token_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    program_id uuid NOT NULL REFERENCES programs ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at timestamptz
);
CREATE INDEX sign_in_links_user ON sign_in_links (user_id);

ALTER TABLE sessions
    -- Whoever came by such a link has not shown a passkey.
    ALTER COLUMN verified_at DROP NOT NULL,
    ADD COLUMN program_id uuid REFERENCES programs ON DELETE SET NULL,
    -- The program's name then, for the list of sessions. Empty for all others.
    ADD COLUMN came_from text NOT NULL DEFAULT '';

ALTER TABLE suspensions DROP CONSTRAINT suspensions_kind_check;
ALTER TABLE suspensions ADD CONSTRAINT suspensions_kind_check CHECK (kind IN ('staff', 'fraud', 'unpaid', 'ended', 'elsewhere'));

-- +goose Down
DELETE FROM suspensions WHERE kind = 'elsewhere';
ALTER TABLE suspensions DROP CONSTRAINT suspensions_kind_check;
ALTER TABLE suspensions ADD CONSTRAINT suspensions_kind_check CHECK (kind IN ('staff', 'fraud', 'unpaid', 'ended'));
DELETE FROM sessions WHERE verified_at IS NULL;
ALTER TABLE sessions ALTER COLUMN verified_at SET NOT NULL, DROP COLUMN program_id, DROP COLUMN came_from;
DROP TABLE sign_in_links;
DROP TABLE elsewhere_services;
DROP TABLE elsewhere_clients;
