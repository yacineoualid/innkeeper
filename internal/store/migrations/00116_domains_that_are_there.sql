-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains in the host's account at a registrar that no customer has here (ADR-0053, decision 27).

-- +goose Up
CREATE TABLE unsold_domains (
    registrar_id uuid NOT NULL REFERENCES registrars ON DELETE CASCADE,
    name text NOT NULL,
    -- As the registrar's list had it at the last look.
    ends_at timestamptz NOT NULL,
    locked boolean NOT NULL DEFAULT false,
    found_at timestamptz NOT NULL,
    -- The host's own: nobody is to get it.
    own boolean NOT NULL DEFAULT false,
    PRIMARY KEY (registrar_id, name)
);

-- +goose Down
DROP TABLE unsold_domains;
