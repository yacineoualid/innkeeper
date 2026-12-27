-- SPDX-License-Identifier: AGPL-3.0-only

-- name: GetClaim :one
SELECT * FROM domain_claims WHERE customer_id = @customer_id AND name = @name;

-- name: ProvenClaim :one
-- What proves that one of these names is a customer's, the longest name first.
SELECT * FROM domain_claims WHERE customer_id = @customer_id AND name = ANY (@names::text[]) AND state = 'proven' ORDER BY length(name) DESC LIMIT 1;

-- name: ZoneProves :one
-- Whether one of these names is a customer's zone that leads here: nobody gets such a zone who
-- does not have the domain (ADR-0036, decision 12).
SELECT EXISTS (SELECT 1 FROM zones z JOIN hosting_accounts a ON a.id = z.account_id
    WHERE a.customer_id = @customer_id::uuid AND z.removed_at IS NULL AND z.leads IN ('used', 'partly') AND z.name = ANY (@names::text[]))::boolean;

-- name: SaveClaim :execrows
-- One that is proven stays so.
INSERT INTO domain_claims (customer_id, name, state, proof, used_for, word, entered_at, looked_at, proven_at)
VALUES (@customer_id, @name, @state, @proof, @used_for, @word, @now, @now, CASE WHEN @state = 'proven' THEN @now::timestamptz END)
ON CONFLICT (customer_id, name) DO UPDATE SET state = @state, proof = @proof, used_for = @used_for, looked_at = @now, left_at = NULL,
    proven_at = CASE WHEN @state = 'proven' THEN @now::timestamptz END
WHERE domain_claims.state <> 'proven';

-- name: ClaimLookedAt :exec
UPDATE domain_claims SET looked_at = @now::timestamptz WHERE customer_id = @customer_id AND name = @name;

-- name: ClaimIsBack :exec
UPDATE domain_claims SET left_at = NULL WHERE customer_id = @customer_id AND name = @name AND left_at IS NOT NULL;

-- name: ProveBelow :exec
-- Whoever has a domain has all names below it.
UPDATE domain_claims SET state = 'proven', proof = @proof, proven_at = @now::timestamptz
WHERE customer_id = @customer_id AND right(name, length(@name::text) + 1) = '.' || @name::text AND state <> 'proven';

-- name: RegisteredClaim :exec
-- It was registered here for them.
INSERT INTO domain_claims (customer_id, name, state, proof, used_for, word, entered_at, looked_at, proven_at)
VALUES (@customer_id, @name, 'proven', 'registered', 'site', @word, @now, @now, @now)
ON CONFLICT (customer_id, name) DO UPDATE SET state = 'proven', proof = 'registered', looked_at = @now, left_at = NULL, proven_at = coalesce(domain_claims.proven_at, @now);

-- name: ForgetClaimsOfOthers :exec
-- A domain was registered for somebody: whatever others claimed of it, and of names below, is over.
DELETE FROM domain_claims WHERE customer_id <> @customer_id AND (name = @name::text OR right(name, length(@name::text) + 1) = '.' || @name::text);

-- name: WeakenClaims :exec
-- Somebody else's record is in the DNS now, and theirs is not any more.
UPDATE domain_claims SET proof = 'led' WHERE name = @name AND customer_id <> @customer_id AND proof IN ('record', 'registered') AND NOT word = ANY (@found::text[]);

-- name: WaitingClaims :many
-- The names of a customer's that nothing is served under.
SELECT * FROM domain_claims WHERE customer_id = @customer_id AND state = 'waits';

-- name: ClaimsToLookAt :many
-- Those that somebody waits for more often than the others.
SELECT * FROM domain_claims WHERE state <> 'proven' AND left_at IS NULL AND (looked_at IS NULL OR looked_at < CASE
        WHEN entered_at > @fresh::timestamptz THEN @soon::timestamptz WHEN entered_at > @newer::timestamptz THEN @later::timestamptz ELSE @rarely::timestamptz END)
ORDER BY looked_at NULLS FIRST LIMIT 200;

-- name: NamesOfClaim :many
-- The domains of a customer's sites for which a claim speaks itself.
SELECT d.name FROM site_domains d JOIN sites s ON s.id = d.site_id JOIN hosting_accounts a ON a.id = s.account_id
WHERE a.customer_id = @customer_id::uuid AND d.name IN (@name::text, 'www.' || @name::text) ORDER BY d.name;

-- name: UnderClaim :many
-- The sites and the domains with mail that have a name for which a claim speaks.
SELECT DISTINCT s.id, 'site'::text AS kind FROM site_domains d JOIN sites s ON s.id = d.site_id JOIN hosting_accounts a ON a.id = s.account_id
WHERE a.customer_id = @customer_id::uuid AND s.removed_at IS NULL AND (d.name = @name::text OR right(d.name, length(@name::text) + 1) = '.' || @name::text)
UNION ALL
SELECT m.id, 'mail' FROM mail_domains m JOIN hosting_accounts a ON a.id = m.account_id
WHERE a.customer_id = @customer_id::uuid AND m.removed_at IS NULL AND (m.name = @name::text OR right(m.name, length(@name::text) + 1) = '.' || @name::text);

-- name: MarkLeftClaims :exec
-- A claim without anything under it does not speak for its customer for ever.
UPDATE domain_claims c SET left_at = @now::timestamptz WHERE c.left_at IS NULL AND c.entered_at < @before::timestamptz
    AND NOT EXISTS (SELECT 1 FROM site_domains d JOIN sites s ON s.id = d.site_id JOIN hosting_accounts a ON a.id = s.account_id
        WHERE a.customer_id = c.customer_id AND (d.name = c.name OR right(d.name, length(c.name) + 1) = '.' || c.name))
    AND NOT EXISTS (SELECT 1 FROM removed_site_domains d JOIN sites s ON s.id = d.site_id JOIN hosting_accounts a ON a.id = s.account_id
        WHERE a.customer_id = c.customer_id AND (d.name = c.name OR right(d.name, length(c.name) + 1) = '.' || c.name))
    AND NOT EXISTS (SELECT 1 FROM mail_domains m JOIN hosting_accounts a ON a.id = m.account_id
        WHERE a.customer_id = c.customer_id AND m.removed_at IS NULL AND (m.name = c.name OR right(m.name, length(c.name) + 1) = '.' || c.name));

-- name: DeleteLeftClaims :exec
DELETE FROM domain_claims WHERE left_at < CASE WHEN state = 'proven' THEN @proven_before::timestamptz ELSE @before::timestamptz END;

-- name: ClaimsOfMoved :exec
-- The domains of a project are its new customer's: the staff say so.
INSERT INTO domain_claims (customer_id, name, state, proof, word, entered_at, proven_at)
SELECT DISTINCT ON (name) @customer_id::uuid, name, 'proven', 'staff', replace(gen_random_uuid()::text, '-', ''), @now::timestamptz, @now::timestamptz FROM (
    SELECT regexp_replace(regexp_replace(d.name, '^\*\.', ''), '^www\.', '') AS name FROM site_domains d JOIN sites s ON s.id = d.site_id WHERE s.account_id = @account_id
    UNION ALL
    SELECT m.name FROM mail_domains m WHERE m.account_id = @account_id AND m.removed_at IS NULL
) has
ON CONFLICT (customer_id, name) DO UPDATE SET state = 'proven', proof = 'staff', proven_at = @now::timestamptz, left_at = NULL WHERE domain_claims.state <> 'proven';

-- name: SiteOfDomain :one
SELECT s.id, s.name, s.account_id, a.name AS project, a.customer_id FROM site_domains d JOIN sites s ON s.id = d.site_id JOIN hosting_accounts a ON a.id = s.account_id WHERE d.name = @name;

-- name: PromoteSiteDomain :exec
-- A site whose primary domain is gone has the oldest of the others in its place.
UPDATE site_domains SET is_primary = true WHERE name = (SELECT d.name FROM site_domains d WHERE d.site_id = @site_id AND d.redirect_to IS NULL AND d.name NOT LIKE '*%' ORDER BY d.created_at, d.name LIMIT 1)
    AND NOT EXISTS (SELECT 1 FROM site_domains p WHERE p.site_id = @site_id AND p.is_primary);

-- name: NodeOfMail :one
-- The server with a customer's mail for a domain.
SELECT a.node_id FROM mail_domains m JOIN hosting_accounts a ON a.id = m.account_id WHERE a.customer_id = @customer_id::uuid AND m.name = @name AND m.removed_at IS NULL LIMIT 1;

-- name: TakeSiteDomains :many
DELETE FROM site_domains WHERE site_id = @site_id AND name = ANY (@names::text[]) RETURNING name;

-- name: RedirectToPrimary :exec
-- Aliases that led to a domain which is gone lead to the primary one.
UPDATE site_domains d SET redirect_to = p.name FROM site_domains p
WHERE p.site_id = @site_id AND p.is_primary AND d.site_id = @site_id AND d.redirect_to = ANY (@gone::text[]);

-- name: DropAliases :exec
-- Those that lead to a domain which is gone, if there is no other.
DELETE FROM site_domains WHERE site_id = @site_id AND redirect_to = ANY (@gone::text[]);

-- name: UnproveClaims :exec
-- Somebody else has shown that a name is theirs, so that it once led here says nothing any more
-- for whoever had it, nor for the names below it.
UPDATE domain_claims SET state = 'waits', proof = '', proven_at = NULL
WHERE customer_id = @customer_id AND proof IN ('', 'led') AND (name = @name::text OR right(name, length(@name::text) + 1) = '.' || @name::text);
