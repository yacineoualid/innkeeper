-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains that strangers order together with their hosting (ADR-0053, decision 14).

-- +goose Up
-- They lead to the site that the order makes. Until that is there, nobody knows the project.
ALTER TABLE order_domains DROP CONSTRAINT order_domains_check;
ALTER TABLE order_domains ADD CONSTRAINT order_domains_leads CHECK (project_id IS NULL OR name_servers = '{}');
-- A voucher can be for the domain, and not for the hosting.
ALTER TABLE order_domains ADD COLUMN voucher boolean NOT NULL DEFAULT false;

-- back: it cannot be had, and its money goes back as soon as its turn comes. Somebody here had
-- ordered the same name a moment before, or the site to which it was to lead is not made any more.
ALTER TABLE domains DROP CONSTRAINT domains_state_check;
ALTER TABLE domains ADD CONSTRAINT domains_state_check CHECK (state IN ('ordered', 'asked', 'active', 'back', 'lost', 'ended'));
DROP INDEX domains_living;
CREATE UNIQUE INDEX domains_living ON domains (name) WHERE state NOT IN ('back', 'lost', 'ended');

-- When its turn began: when it was ordered, or when the site was there to which it leads.
ALTER TABLE domains ADD COLUMN began_at timestamptz;
UPDATE domains SET began_at = created_at;
ALTER TABLE domains ALTER COLUMN began_at SET NOT NULL;

-- The WordPress of its site was made for it, and moves there as soon as a visitor would see it
-- there. When Innkeeper looks next whether that is so. NULL if there is nothing to move.
ALTER TABLE domains ADD COLUMN move_at timestamptz;

-- +goose Down
ALTER TABLE domains DROP COLUMN move_at;
ALTER TABLE domains DROP COLUMN began_at;
UPDATE domains SET state = 'lost', ended_at = created_at, next_at = NULL WHERE state = 'back';
DROP INDEX domains_living;
CREATE UNIQUE INDEX domains_living ON domains (name) WHERE state NOT IN ('lost', 'ended');
ALTER TABLE domains DROP CONSTRAINT domains_state_check;
ALTER TABLE domains ADD CONSTRAINT domains_state_check CHECK (state IN ('ordered', 'asked', 'active', 'lost', 'ended'));
ALTER TABLE order_domains DROP COLUMN voucher;
DELETE FROM order_domains WHERE project_id IS NULL AND name_servers = '{}';
ALTER TABLE order_domains DROP CONSTRAINT order_domains_leads;
ALTER TABLE order_domains ADD CONSTRAINT order_domains_check CHECK ((project_id IS NULL) = (name_servers <> '{}'));
