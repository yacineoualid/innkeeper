-- SPDX-License-Identifier: AGPL-3.0-only
-- What somebody chose for the servers' firewalls (ADR-0029, decisions 9 to 11).

-- +goose Up

CREATE TABLE firewalls (
    node_id uuid PRIMARY KEY REFERENCES nodes ON DELETE CASCADE,
    -- innkeeper.firewall.v1.FirewallSettings as JSON.
    settings jsonb NOT NULL,
    -- Nobody chose them: a new server turns its firewall on if nothing else on
    -- it can be reached.
    cautious boolean NOT NULL DEFAULT false,
    -- Settings that are being tried, and since when.
    trial jsonb,
    trial_at timestamptz,
    -- When somebody last chose something.
    chosen_at timestamptz NOT NULL,
    CHECK ((trial IS NULL) = (trial_at IS NULL))
);

-- The firewalls of servers that are there already stay off.
INSERT INTO firewalls (node_id, settings, chosen_at) SELECT id, '{}', now() FROM nodes;

-- +goose Down

DROP TABLE firewalls;
