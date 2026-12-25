-- SPDX-License-Identifier: AGPL-3.0-only
-- Failed sign-ins, and the addresses that are banned for them (ADR-0029,
-- decisions 12 to 17). An address is an IPv4 address, or an IPv6 network of 64
-- bits, which one machine usually has as a whole.

-- +goose Up

-- One row: whoever changes bans locks it.
CREATE TABLE guard_settings (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    enabled boolean NOT NULL DEFAULT true
);
INSERT INTO guard_settings DEFAULT VALUES;

-- Addresses that are never banned.
CREATE TABLE guard_never (
    network cidr PRIMARY KEY,
    note text NOT NULL DEFAULT ''
);

-- Failures of the last minutes. A ban takes those that led to it away.
CREATE TABLE sign_in_failures (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    network cidr NOT NULL,
    service text NOT NULL CHECK (service IN ('ssh', 'panel', 'servers')),
    at timestamptz NOT NULL,
    failures integer NOT NULL CHECK (failures > 0)
);
CREATE INDEX sign_in_failures_network ON sign_in_failures (network, service, at);
CREATE INDEX sign_in_failures_at ON sign_in_failures (at);

-- How many there were in each hour, without where they came from.
CREATE TABLE sign_in_failure_hours (
    hour timestamptz NOT NULL,
    service text NOT NULL,
    failures bigint NOT NULL,
    PRIMARY KEY (hour, service)
);

CREATE TABLE bans (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    network cidr NOT NULL,
    service text NOT NULL,
    -- The server that it tried to sign in to, for SSH.
    node_id uuid REFERENCES nodes ON DELETE SET NULL,
    failures integer NOT NULL,
    began_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    lifted_at timestamptz
);
CREATE INDEX bans_began_at ON bans (began_at);
CREATE INDEX bans_network ON bans (network, began_at);
CREATE INDEX bans_ends_at ON bans (ends_at) WHERE lifted_at IS NULL;

-- Addresses that would have been banned, but for a reason.
CREATE TABLE spared_addresses (
    network cidr PRIMARY KEY,
    reason text NOT NULL,
    service text NOT NULL,
    node_id uuid REFERENCES nodes ON DELETE SET NULL,
    failures bigint NOT NULL,
    at timestamptz NOT NULL
);

-- Where somebody who is not a hosting account signed in over SSH.
CREATE TABLE ssh_sign_ins (
    network cidr PRIMARY KEY,
    at timestamptz NOT NULL
);

-- Whether the edge slows down failed sign-ins to the site's WordPress.
ALTER TABLE sites ADD COLUMN sign_ins_limited boolean NOT NULL DEFAULT true;

-- +goose Down

ALTER TABLE sites DROP COLUMN sign_ins_limited;
DROP TABLE ssh_sign_ins;
DROP TABLE spared_addresses;
DROP TABLE bans;
DROP TABLE sign_in_failure_hours;
DROP TABLE sign_in_failures;
DROP TABLE guard_never;
DROP TABLE guard_settings;
