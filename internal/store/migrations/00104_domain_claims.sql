-- SPDX-License-Identifier: AGPL-3.0-only
-- Whose a domain is (ADR-0052, decisions 14 to 17).

-- +goose Up
-- What is known of a customer's right to a domain, and with it to all names below it. The host's
-- own projects have none, and need none.
CREATE TABLE domain_claims (
    customer_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    -- Such as example.com, without www. in front.
    name text NOT NULL,
    -- waits: it led here before they entered it, so nothing is served under it. open: it led
    -- elsewhere, and nobody has proven anything. proven: it is theirs.
    state text NOT NULL CHECK (state IN ('waits', 'open', 'proven')),
    -- How it was proven. record: a record in its DNS has their word. led: it came to lead here
    -- after they entered it. staff: the staff said so. before: they had it before this was asked.
    proof text NOT NULL DEFAULT '' CHECK (proof IN ('', 'record', 'led', 'staff', 'before')),
    -- What they entered it for, which says what it is looked at for: a site or mail.
    used_for text NOT NULL DEFAULT 'site' CHECK (used_for IN ('site', 'mail')),
    -- What the record has to say.
    word text NOT NULL,
    entered_at timestamptz NOT NULL,
    looked_at timestamptz,
    proven_at timestamptz,
    -- Since when they have nothing under it.
    left_at timestamptz,
    PRIMARY KEY (customer_id, name),
    CHECK ((state = 'proven') = (proof <> '')),
    CHECK ((state = 'proven') = (proven_at IS NOT NULL))
);
CREATE INDEX domain_claims_name ON domain_claims (name);
CREATE INDEX domain_claims_unproven ON domain_claims (looked_at NULLS FIRST) WHERE state <> 'proven';

INSERT INTO domain_claims (customer_id, name, state, proof, word, entered_at, proven_at)
SELECT DISTINCT ON (customer_id, name) customer_id, name, 'proven', 'before', replace(gen_random_uuid()::text, '-', ''), now(), now() FROM (
    SELECT a.customer_id, regexp_replace(regexp_replace(d.name, '^\*\.', ''), '^www\.', '') AS name
    FROM site_domains d JOIN sites s ON s.id = d.site_id JOIN hosting_accounts a ON a.id = s.account_id
    UNION ALL
    SELECT a.customer_id, regexp_replace(regexp_replace(d.name, '^\*\.', ''), '^www\.', '')
    FROM removed_site_domains d JOIN sites s ON s.id = d.site_id JOIN hosting_accounts a ON a.id = s.account_id
    UNION ALL
    SELECT a.customer_id, m.name FROM mail_domains m JOIN hosting_accounts a ON a.id = m.account_id WHERE m.removed_at IS NULL
) had WHERE customer_id IS NOT NULL;

-- +goose Down
DROP TABLE domain_claims;
