-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains that customers ordered (ADR-0053, decisions 14 to 20).

-- +goose Up
-- The domain that an order is for, until it is accepted. Then there is a row in domains.
CREATE TABLE order_domains (
    order_id uuid PRIMARY KEY REFERENCES orders ON DELETE CASCADE,
    name text NOT NULL,
    price_id uuid NOT NULL REFERENCES product_prices,
    registrar_id uuid NOT NULL REFERENCES registrars,
    -- Whose it is to be, as innkeeper.domain.v1.Holder.
    holder jsonb NOT NULL,
    -- Where its DNS goes, and the site to which it is to lead. Without a project, it leads to
    -- these name servers.
    project_id uuid REFERENCES hosting_accounts,
    site_id uuid REFERENCES sites ON DELETE SET NULL,
    name_servers text[] NOT NULL DEFAULT '{}',
    CHECK ((project_id IS NULL) = (name_servers <> '{}'))
);

CREATE TABLE domains (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- In lowercase ASCII.
    name text NOT NULL CHECK (name ~ '^[a-z0-9-]+(\.[a-z0-9-]+)+$'),
    -- A customer goes only once nothing of theirs is left. Whatever is in the host's account then is
    -- in the list of those that nobody has.
    customer_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    subscription_id uuid NOT NULL UNIQUE REFERENCES subscriptions ON DELETE CASCADE,
    order_id uuid REFERENCES orders ON DELETE SET NULL,
    registrar_id uuid NOT NULL REFERENCES registrars,
    holder jsonb NOT NULL,
    project_id uuid REFERENCES hosting_accounts,
    site_id uuid REFERENCES sites ON DELETE SET NULL,
    name_servers text[] NOT NULL DEFAULT '{}',
    -- ordered: nobody asked for it, or the registrar said no for now. asked: the registrar was
    -- asked, and it is not known what came of it, or it goes on there. lost: somebody else was
    -- faster, or it cannot be had, and the money went back.
    state text NOT NULL DEFAULT 'ordered' CHECK (state IN ('ordered', 'asked', 'active', 'lost', 'ended')),
    -- Its DNS here, and whether that was made for it.
    zone_id uuid REFERENCES zones ON DELETE SET NULL,
    made_zone boolean NOT NULL DEFAULT false,
    -- When the registrar was asked for the first time, and then whether it is certain that nothing
    -- came of it.
    asked_at timestamptz,
    registered_at timestamptz,
    -- When all of it was done: the site has it, and they had the email that says so.
    ready_at timestamptz,
    ended_at timestamptz,
    -- What the registrar said at the last look.
    ends_at timestamptz,
    locked boolean NOT NULL DEFAULT false,
    proof text NOT NULL DEFAULT '' CHECK (proof IN ('', 'given', 'open', 'late')),
    proof_by timestamptz,
    holder_email text NOT NULL DEFAULT '',
    looked_at timestamptz,
    -- The key of its zone at the registry: '' for none, due, there, or refused.
    key_state text NOT NULL DEFAULT '' CHECK (key_state IN ('', 'due', 'there', 'refused')),
    -- Why the site did not get it, for whoever ordered.
    left_out text NOT NULL DEFAULT '',
    -- Why it does not go on, for the staff, whether one of them has to do something, and when they
    -- were told.
    problem text NOT NULL DEFAULT '',
    stuck boolean NOT NULL DEFAULT false,
    told_at timestamptz,
    -- When Innkeeper goes on with it. NULL if there is nothing to do.
    next_at timestamptz,
    created_at timestamptz NOT NULL,
    CHECK ((state IN ('active', 'ended')) <= (registered_at IS NOT NULL)),
    CHECK ((state IN ('lost', 'ended')) = (ended_at IS NOT NULL)),
    CHECK (NOT stuck OR problem <> '')
);
CREATE UNIQUE INDEX domains_living ON domains (name) WHERE state NOT IN ('lost', 'ended');
CREATE INDEX domains_customer ON domains (customer_id);
CREATE INDEX domains_order ON domains (order_id);
CREATE INDEX domains_next ON domains (next_at) WHERE next_at IS NOT NULL;

ALTER TABLE domain_claims DROP CONSTRAINT domain_claims_proof_check;
-- registered: it was registered here for them.
ALTER TABLE domain_claims ADD CONSTRAINT domain_claims_proof_check CHECK (proof IN ('', 'record', 'led', 'staff', 'before', 'registered'));

-- host: Innkeeper itself takes something back that could not be had, and all of the money goes back.
ALTER TABLE withdrawals DROP CONSTRAINT withdrawals_how_check;
ALTER TABLE withdrawals ADD CONSTRAINT withdrawals_how_check CHECK (how IN ('page', 'panel', 'host'));

-- +goose Down
DELETE FROM withdrawals WHERE how = 'host';
ALTER TABLE withdrawals DROP CONSTRAINT withdrawals_how_check;
ALTER TABLE withdrawals ADD CONSTRAINT withdrawals_how_check CHECK (how IN ('page', 'panel'));
UPDATE domain_claims SET proof = 'staff' WHERE proof = 'registered';
ALTER TABLE domain_claims DROP CONSTRAINT domain_claims_proof_check;
ALTER TABLE domain_claims ADD CONSTRAINT domain_claims_proof_check CHECK (proof IN ('', 'record', 'led', 'staff', 'before'));
DROP TABLE domains;
DROP TABLE order_domains;
