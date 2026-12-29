-- SPDX-License-Identifier: AGPL-3.0-only
-- Several names (ADR-0067): how the host looks to some of its customers.

-- +goose Up
CREATE TABLE brands (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Empty for the first one if nobody gave it one: then it is that of the seller.
    name text NOT NULL,
    -- The host name of its panel; NULL for the first one, whose address comes from the installer.
    host text CHECK (host = lower(host)),
    -- Where its customers write to; empty for nowhere, or for where those of the first one do.
    email text NOT NULL DEFAULT '',
    -- Whether its address leads here, as it was seen last, and what was found instead.
    leads_here boolean NOT NULL DEFAULT false,
    found text[] NOT NULL DEFAULT '{}',
    problem text NOT NULL DEFAULT '',
    looked_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    removed_at timestamptz,
    -- The first one is the installation itself. Its ID is always the same (internal/brands).
    CHECK ((host IS NULL) = (id = '00000000-0000-4000-8000-000000000001')),
    CHECK (id <> '00000000-0000-4000-8000-000000000001' OR removed_at IS NULL)
);
CREATE UNIQUE INDEX brands_host ON brands (host) WHERE removed_at IS NULL;
CREATE UNIQUE INDEX brands_name ON brands (lower(name)) WHERE removed_at IS NULL AND name <> '';
INSERT INTO brands (id, name, created_at, updated_at) VALUES ('00000000-0000-4000-8000-000000000001', '', now(), now());

-- Every customer has one, and the host is the first.
ALTER TABLE organizations ADD COLUMN brand_id uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001' REFERENCES brands;
ALTER TABLE organizations ADD CONSTRAINT organizations_host_brand CHECK (kind <> 'host' OR brand_id = '00000000-0000-4000-8000-000000000001');
CREATE INDEX organizations_brand ON organizations (brand_id);

-- An account belongs to one: whoever is with two of them has two accounts.
ALTER TABLE users ADD COLUMN brand_id uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001' REFERENCES brands;
DROP INDEX users_email_unique;
CREATE UNIQUE INDEX users_email_unique ON users (brand_id, lower(email)) WHERE email_confirmed_at IS NOT NULL;
-- A passkey works at the address where it was made, and nowhere else: the host name of a brand, or
-- nothing for that of the first.
ALTER TABLE passkeys ADD COLUMN host text NOT NULL DEFAULT '';
-- At whose address somebody ordered.
ALTER TABLE orders ADD COLUMN brand_id uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001' REFERENCES brands;

-- What holds brands apart is this: nobody has a role with a customer, or in a project, of another
-- brand. Whoever writes a query that forgets it hears of it.
-- +goose StatementBegin
CREATE FUNCTION same_brand() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    theirs uuid := (SELECT u.brand_id FROM users u WHERE u.id = NEW.user_id);
    there uuid;
BEGIN
    IF TG_TABLE_NAME = 'memberships' THEN
        there := (SELECT o.brand_id FROM organizations o WHERE o.id = NEW.organization_id);
    ELSE
        there := (SELECT coalesce(o.brand_id, '00000000-0000-4000-8000-000000000001') FROM hosting_accounts a
            LEFT JOIN organizations o ON o.id = a.customer_id WHERE a.id = NEW.account_id);
    END IF;
    IF theirs IS DISTINCT FROM there THEN
        RAISE EXCEPTION 'somebody of one brand cannot have a role in another';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER memberships_same_brand BEFORE INSERT OR UPDATE ON memberships FOR EACH ROW EXECUTE FUNCTION same_brand();
CREATE TRIGGER project_members_same_brand BEFORE INSERT OR UPDATE ON project_members FOR EACH ROW EXECUTE FUNCTION same_brand();

-- +goose Down
DROP TRIGGER project_members_same_brand ON project_members;
DROP TRIGGER memberships_same_brand ON memberships;
DROP FUNCTION same_brand;
ALTER TABLE orders DROP COLUMN brand_id;
ALTER TABLE passkeys DROP COLUMN host;
DROP INDEX users_email_unique;
CREATE UNIQUE INDEX users_email_unique ON users (lower(email)) WHERE email_confirmed_at IS NOT NULL;
ALTER TABLE users DROP COLUMN brand_id;
ALTER TABLE organizations DROP COLUMN brand_id;
DROP TABLE brands;
