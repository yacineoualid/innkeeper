-- SPDX-License-Identifier: AGPL-3.0-only
-- More than one name server, and signed zones (ADR-0036, decisions 18 to 24).

-- +goose Up
-- Where the internet reaches a server, if that is not what the server says of
-- itself; empty for that.
ALTER TABLE nodes
    ADD COLUMN public_ipv4 text NOT NULL DEFAULT '',
    ADD COLUMN public_ipv6 text NOT NULL DEFAULT '';

-- Name servers elsewhere that copy all zones, each with a key of its own.
CREATE TABLE name_server_copies (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL UNIQUE,
    addresses text[] NOT NULL,
    key_name text NOT NULL UNIQUE,
    -- Sealed with the key-encryption key.
    secret bytea NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL
);

ALTER TABLE zones
    -- '' is not signed, 'on' is, and 'leaving' still is, until the registry has
    -- forgotten the key for long enough.
    ADD COLUMN signing text NOT NULL DEFAULT '' CHECK (signing IN ('', 'on', 'leaving')),
    -- When the registry was last seen to have a DS record for it.
    ADD COLUMN signers_seen_at timestamptz;

-- What the zones say of the name servers, in one line. If it is not that any
-- more, all of them need a new version.
ALTER TABLE installation ADD COLUMN name_servers_told text NOT NULL DEFAULT '';

CREATE TABLE zone_keys (
    zone_id uuid PRIMARY KEY REFERENCES zones ON DELETE CASCADE,
    -- The DNSKEY record's data, and the private key, sealed.
    dnskey text NOT NULL,
    private bytea NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL
);

ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project', 'limit', 'dnssec'));

-- +goose Down
DELETE FROM alerts WHERE kind = 'dnssec';
ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project', 'limit'));
DROP TABLE zone_keys;
ALTER TABLE installation DROP COLUMN name_servers_told;
ALTER TABLE zones DROP COLUMN signing, DROP COLUMN signers_seen_at;
DROP TABLE name_server_copies;
ALTER TABLE nodes DROP COLUMN public_ipv4, DROP COLUMN public_ipv6;
