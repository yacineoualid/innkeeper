-- SPDX-License-Identifier: AGPL-3.0-only
-- Who buys (ADR-0046).

-- name: GetBuyer :one
SELECT sqlc.embed(b), u.name AS accepted_by_name
FROM buyers b LEFT JOIN users u ON u.id = b.accepted_by
WHERE b.customer_id = @customer_id;

-- name: LockBuyer :one
SELECT * FROM buyers WHERE customer_id = @customer_id FOR UPDATE;

-- name: SaveBuyer :one
-- What is known of a tax number goes with it: another number begins anew.
INSERT INTO buyers (customer_id, firm, name, address_lines, postcode, city, region, country, email, language, copies, tax_number, number_state, created_at, updated_at)
VALUES (@customer_id, @firm, @name, @address_lines, @postcode, @city, @region, @country, @email, @language, @copies, @tax_number, @number_state, @now, @now)
ON CONFLICT (customer_id) DO UPDATE SET firm = @firm, name = @name, address_lines = @address_lines, postcode = @postcode, city = @city,
    region = @region, country = @country, email = @email, language = @language, copies = @copies, tax_number = @tax_number, number_state = @number_state, updated_at = @now,
    number_at = CASE WHEN @same_number::boolean THEN buyers.number_at END,
    number_name = CASE WHEN @same_number THEN buyers.number_name ELSE '' END,
    number_address = CASE WHEN @same_number THEN buyers.number_address ELSE '' END,
    number_proof = CASE WHEN @same_number THEN buyers.number_proof ELSE '' END,
    accepted_by = CASE WHEN @same_number THEN buyers.accepted_by END,
    accepted_why = CASE WHEN @same_number THEN buyers.accepted_why ELSE '' END
RETURNING *;

-- name: SetNumberAnswer :execrows
-- Only if it is still the number that was asked about, and nobody accepted it meanwhile.
UPDATE buyers SET number_state = @number_state, number_at = @now::timestamptz, number_name = @number_name, number_address = @number_address,
    number_proof = @number_proof
WHERE customer_id = @customer_id AND tax_number = @tax_number AND country = @country AND number_state <> 'accepted';

-- name: AskNumberAgain :exec
UPDATE buyers SET number_state = 'asking', number_at = @now::timestamptz, accepted_by = NULL, accepted_why = '' WHERE customer_id = @customer_id;

-- name: AcceptNumber :exec
UPDATE buyers SET number_state = 'accepted', number_at = @now::timestamptz, number_name = '', number_address = '', number_proof = '',
    accepted_by = @by, accepted_why = @why
WHERE customer_id = @customer_id;
