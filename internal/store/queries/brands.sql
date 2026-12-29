-- SPDX-License-Identifier: AGPL-3.0-only
-- Several names (ADR-0067).

-- name: ListBrands :many
-- The first one first. Its name is that of the seller if nobody gave it one.
SELECT b.id, b.host, b.email, b.leads_here, b.found, b.problem, b.looked_at, b.created_at, b.updated_at, b.name_servers, b.shop_open, b.reseller_id,
    coalesce((SELECT o.name FROM organizations o WHERE o.id = b.reseller_id), '')::text AS reseller_name,
    coalesce(nullif(b.name, ''), CASE WHEN b.host IS NULL THEN (SELECT coalesce(nullif(s.trade_name, ''), s.legal_name) FROM sellers s WHERE s.id = b.seller_id) END, '')::text AS name,
    b.name AS own_name,
    (SELECT count(*) FROM organizations o WHERE o.brand_id = b.id AND o.kind = 'customer')::integer AS customers,
    (SELECT count(*) FROM users u WHERE u.brand_id = b.id AND NOT u.program)::integer AS people,
    EXISTS (SELECT 1 FROM sellers s WHERE s.reseller_id = b.reseller_id)::boolean AS sells
FROM brands b WHERE b.removed_at IS NULL ORDER BY b.host IS NOT NULL, lower(b.name), b.id;

-- name: KnownBrands :many
-- The same, with what every page needs to know.
SELECT b.id, b.host, b.email, b.color, b.says_innkeeper, b.shop_open, b.reseller_id, b.seller_id,
    -- At that of a reseller, nobody sells before they do so themselves.
    (b.reseller_id IS NOT DISTINCT FROM (SELECT s.reseller_id FROM sellers s WHERE s.id = b.seller_id))::boolean AS sells,
    coalesce(nullif(b.name, ''), CASE WHEN b.host IS NULL THEN (SELECT coalesce(nullif(s.trade_name, ''), s.legal_name) FROM sellers s WHERE s.id = b.seller_id) END, '')::text AS name
FROM brands b WHERE b.removed_at IS NULL ORDER BY b.host IS NOT NULL, lower(b.name), b.id;

-- name: PicturesOfBrands :many
SELECT id, brand_id, kind, width, height FROM brand_pictures;

-- name: SetPicture :one
-- In the place of the one that was there, and with another ID.
INSERT INTO brand_pictures (brand_id, kind, content, width, height, created_at) VALUES (@brand_id, @kind, @content, @width, @height, @now)
ON CONFLICT (brand_id, kind) DO UPDATE SET id = excluded.id, content = excluded.content, width = excluded.width, height = excluded.height, created_at = excluded.created_at RETURNING id;

-- name: DeletePicture :execrows
DELETE FROM brand_pictures WHERE brand_id = @brand_id AND kind = @kind;

-- name: GetPicture :one
SELECT content FROM brand_pictures WHERE id = @id;

-- name: SetLook :exec
UPDATE brands SET color = @color, says_innkeeper = @says_innkeeper, updated_at = @now WHERE id = @id;

-- name: BrandOfReseller :one
SELECT id FROM brands WHERE reseller_id = @reseller_id::uuid AND removed_at IS NULL;

-- name: BrandSells :one
-- Whether somebody sells at a brand: at that of a reseller, only they do.
SELECT (b.reseller_id IS NOT DISTINCT FROM s.reseller_id)::boolean FROM brands b JOIN sellers s ON s.id = b.seller_id WHERE b.id = @id AND b.removed_at IS NULL;

-- name: BrandEntered :one
-- What somebody entered for how its people know who hosts them. Empty for that of the seller.
SELECT name, email FROM brands WHERE id = @id AND removed_at IS NULL;

-- name: BrandNameServers :many
-- The names under which the people of brands know the name servers here, where they have others.
SELECT id, name_servers FROM brands WHERE name_servers <> '{}' AND removed_at IS NULL ORDER BY id;

-- name: SetBrandNameServers :exec
UPDATE brands SET name_servers = @names::text[], updated_at = @now WHERE id = @id;

-- name: SetBrandShop :exec
UPDATE brands SET shop_open = @open, updated_at = @now WHERE id = @id;

-- name: GetBrandSender :one
SELECT s.*, b.reseller_id FROM brand_senders s JOIN brands b ON b.id = s.brand_id WHERE s.brand_id = @brand_id;

-- name: BrandSenders :many
SELECT * FROM brand_senders;

-- name: BrandsWhoseEmailsFail :many
SELECT b.name, s.problem FROM brand_senders s JOIN brands b ON b.id = s.brand_id WHERE s.problem <> '' AND b.removed_at IS NULL ORDER BY lower(b.name), b.id;

-- name: SetBrandSender :exec
-- What came of the emails before says nothing of the next.
INSERT INTO brand_senders (brand_id, address, host, port, username, password_sealed, updated_at)
VALUES (@brand_id, @address, @host, @port, @username, @password_sealed, @now)
ON CONFLICT (brand_id) DO UPDATE SET address = excluded.address, host = excluded.host, port = excluded.port, username = excluded.username,
    password_sealed = excluded.password_sealed, sent_at = NULL, problem = '', failed_at = NULL, updated_at = excluded.updated_at;

-- name: DeleteBrandSender :execrows
DELETE FROM brand_senders WHERE brand_id = @brand_id;

-- name: SentForBrand :exec
UPDATE brand_senders SET sent_at = @now::timestamptz, problem = '', failed_at = NULL WHERE brand_id = @brand_id;

-- name: FailedForBrand :exec
UPDATE brand_senders SET problem = @problem, failed_at = @now::timestamptz WHERE brand_id = @brand_id;

-- name: SetColorOfHost :exec
-- The colour that somebody chose in the wizard is that of the first brand.
UPDATE brands SET color = upper(@color::text), updated_at = @now WHERE host IS NULL;

-- name: BrandHosts :many
-- The host names of all panels but the first one's, which comes from the installer. Sorted.
SELECT host::text FROM brands WHERE host IS NOT NULL AND removed_at IS NULL ORDER BY host COLLATE "C";

-- name: LockBrand :one
SELECT * FROM brands WHERE id = @id AND removed_at IS NULL FOR UPDATE;

-- name: InsertBrand :one
INSERT INTO brands (seller_id, name, host, email, reseller_id, created_at, updated_at) VALUES (@seller_id, @name, @host::text, @email, sqlc.narg('reseller_id'), @now, @now) RETURNING id;

-- name: ResellerOfBrand :one
-- Whose brand it is; NULL for the host's.
SELECT reseller_id FROM brands WHERE id = @id AND removed_at IS NULL;

-- name: TakeIdlePeopleAlong :exec
-- Whoever has an account in a brand, and no role any more, goes to another one with the customers who had
-- it, unless the same address is there already.
UPDATE users u SET brand_id = @to_brand WHERE u.brand_id = @brand_id AND NOT u.program
    AND NOT EXISTS (SELECT 1 FROM memberships m WHERE m.user_id = u.id) AND NOT EXISTS (SELECT 1 FROM project_members p WHERE p.user_id = u.id)
    AND NOT EXISTS (SELECT 1 FROM users o WHERE o.brand_id = @to_brand AND lower(o.email) = lower(u.email));

-- name: UpdateBrand :exec
UPDATE brands SET name = @name, host = sqlc.narg('host'), email = @email, updated_at = @now WHERE id = @id;

-- name: BrandLookedAt :execrows
-- No row if it has another address meanwhile.
UPDATE brands SET leads_here = @leads_here, found = @found, problem = @problem, looked_at = @now::timestamptz WHERE id = @id AND host = @host::text AND removed_at IS NULL;

-- name: PeopleOfBrand :many
-- Those who can sign in, or could.
SELECT u.id, u.email, u.email_confirmed_at FROM users u WHERE u.brand_id = @brand_id AND u.disabled_at IS NULL AND NOT u.program ORDER BY u.created_at, u.id;

-- name: EndSessionsOf :exec
UPDATE sessions SET revoked_at = @now::timestamptz WHERE user_id = ANY(@users::uuid[]) AND revoked_at IS NULL;

-- name: RemoveBrand :exec
UPDATE brands SET removed_at = @now::timestamptz, updated_at = @now WHERE id = @id;

-- name: BrandHasPeople :one
-- Whether anybody belongs to it, with a customer or without; and whether somebody is ordering at
-- its address, who becomes a customer once the money is here.
SELECT (EXISTS (SELECT 1 FROM organizations o WHERE o.brand_id = @id) OR EXISTS (SELECT 1 FROM users u WHERE u.brand_id = @id))::boolean AS people,
    EXISTS (SELECT 1 FROM orders o WHERE o.brand_id = @id AND o.state IN ('open', 'moving', 'review')) AS ordering,
    EXISTS (SELECT 1 FROM support_mailboxes m WHERE m.brand_id = @id) AS mailboxes;

-- name: BrandOfCustomer :one
SELECT brand_id FROM organizations WHERE id = @id;

-- name: PanelOfProject :one
-- The host name of the panel that a project's customer knows; empty for the first one's.
SELECT coalesce((SELECT b.host FROM organizations o JOIN brands b ON b.id = o.brand_id WHERE o.id = a.customer_id), '')::text FROM hosting_accounts a WHERE a.id = @id;

-- name: TouchSuspendedOfBrand :many
-- The suspended projects of a brand's customers, or of one customer: their sites say where the panel is.
UPDATE hosting_accounts SET generation = generation + 1, updated_at = @now
WHERE suspended_at IS NOT NULL AND removed_at IS NULL
    AND customer_id IN (SELECT o.id FROM organizations o WHERE o.id = @of::uuid OR o.brand_id = @of::uuid AND o.kind = 'customer')
RETURNING id;

-- name: BrandOfUser :one
SELECT brand_id FROM users WHERE id = @id;

-- name: SetBrandOfCustomer :exec
UPDATE organizations SET brand_id = @brand_id WHERE id = @id AND kind = 'customer';

-- name: PeopleOfBrandMove :many
-- The people of a customer, and the guests in its projects, with whether they have a role anywhere
-- else; and their account in the brand that they go to, if both have shown that the address is
-- theirs. Whoever only says so may be anybody.
SELECT u.id, u.email, u.email_confirmed_at, u.name, there.id AS there,
    (EXISTS (SELECT 1 FROM memberships m WHERE m.user_id = u.id AND m.organization_id <> @customer_id::uuid)
        OR EXISTS (SELECT 1 FROM project_members p JOIN hosting_accounts a ON a.id = p.account_id WHERE p.user_id = u.id AND a.customer_id IS DISTINCT FROM @customer_id::uuid))::boolean AS elsewhere
FROM users u
LEFT JOIN users there ON there.brand_id = @brand_id AND lower(there.email) = lower(u.email) AND there.email_confirmed_at IS NOT NULL AND u.email_confirmed_at IS NOT NULL
WHERE EXISTS (SELECT 1 FROM memberships m WHERE m.user_id = u.id AND m.organization_id = @customer_id::uuid)
    OR EXISTS (SELECT 1 FROM project_members p JOIN hosting_accounts a ON a.id = p.account_id WHERE p.user_id = u.id AND a.customer_id = @customer_id::uuid)
ORDER BY u.created_at, u.id FOR UPDATE OF u;

-- name: SetBrandOfUser :exec
UPDATE users SET brand_id = @brand_id WHERE id = @id;

-- name: HandRolesOver :exec
-- What somebody has with a customer is another account's from now on.
WITH roles AS (
    INSERT INTO memberships (user_id, organization_id, role, created_at)
    SELECT @to_user, m.organization_id, m.role, m.created_at FROM memberships m WHERE m.user_id = @from_user AND m.organization_id = @customer_id::uuid
    ON CONFLICT DO NOTHING
), guests AS (
    INSERT INTO project_members (account_id, user_id, role, created_at)
    SELECT p.account_id, @to_user, p.role, p.created_at FROM project_members p JOIN hosting_accounts a ON a.id = p.account_id WHERE p.user_id = @from_user AND a.customer_id = @customer_id::uuid
    ON CONFLICT DO NOTHING
), gone AS (
    DELETE FROM memberships m WHERE m.user_id = @from_user AND m.organization_id = @customer_id::uuid
)
DELETE FROM project_members p USING hosting_accounts a WHERE a.id = p.account_id AND p.user_id = @from_user AND a.customer_id = @customer_id::uuid;

-- name: AllBrandIDs :many
-- Those that were taken away, too.
SELECT id FROM brands;
