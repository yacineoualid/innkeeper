-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains that customers have with another registrar, and move here (ADR-0053, decision 28).

-- +goose Up
ALTER TABLE order_domains
    -- brought: it is theirs already, and comes here with a code, which is sealed. records are those of its
    -- DNS that go along, as in zone_versions.
    ADD COLUMN brought boolean NOT NULL DEFAULT false,
    ADD COLUMN code_sealed bytea,
    ADD COLUMN records jsonb,
    ADD CONSTRAINT order_domains_brought CHECK (brought OR code_sealed IS NULL AND records IS NULL);
ALTER TABLE domains
    ADD COLUMN brought boolean NOT NULL DEFAULT false,
    -- Until it is here, and no longer.
    ADD COLUMN code_sealed bytea,
    ADD COLUMN records jsonb,
    -- For whom it waits on its way: the holder, or the registry with the old registrar.
    ADD COLUMN waits text NOT NULL DEFAULT '' CHECK (waits IN ('', 'holder', 'registry')),
    -- What whoever ordered has to do before it goes on: enter another code, unlock it, or have it tried
    -- again. needs_why is what the registry said.
    ADD COLUMN needs text NOT NULL DEFAULT '' CHECK (needs IN ('', 'code', 'unlock', 'again')),
    ADD COLUMN needs_why text NOT NULL DEFAULT '',
    ADD CONSTRAINT domains_brought CHECK (brought OR code_sealed IS NULL AND records IS NULL AND needs = '' AND waits = ''),
    ADD CONSTRAINT domains_code CHECK (state IN ('ordered', 'asked') OR code_sealed IS NULL AND needs = '');

-- +goose Down
ALTER TABLE domains DROP CONSTRAINT domains_code, DROP CONSTRAINT domains_brought, DROP COLUMN needs_why, DROP COLUMN needs, DROP COLUMN waits, DROP COLUMN records, DROP COLUMN code_sealed, DROP COLUMN brought;
ALTER TABLE order_domains DROP CONSTRAINT order_domains_brought, DROP COLUMN records, DROP COLUMN code_sealed, DROP COLUMN brought;
