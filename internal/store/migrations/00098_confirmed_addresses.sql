-- SPDX-License-Identifier: AGPL-3.0-only
-- Whose an email address is (ADR-0051, decisions 19 and 20): whoever orders in the shop makes
-- their account on the page of the order, and may have mistyped the address.

-- +goose Up

-- NULL: somebody entered it, and nobody has shown yet that they read what is sent there. Those
-- from before came with a link that was sent there, or that somebody handed over.
ALTER TABLE users ADD COLUMN email_confirmed_at timestamptz;
UPDATE users SET email_confirmed_at = created_at;

-- Only one account can have shown that an address is its own. Whoever just says so keeps nobody
-- from it.
DROP INDEX users_email_unique;
CREATE UNIQUE INDEX users_email_unique ON users (lower(email)) WHERE email_confirmed_at IS NOT NULL;
CREATE INDEX users_email ON users (lower(email));

-- Whether whoever has the link has it from the address, or from the staff.
ALTER TABLE invitations ADD COLUMN proves boolean NOT NULL DEFAULT true;
-- A second link, which is on the page of an order, and shows nothing about the address.
ALTER TABLE invitations ADD COLUMN page_token_hash bytea UNIQUE;

-- Emails with which somebody shows that an address is theirs. The link is made when the email is
-- sent.
CREATE TABLE address_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    email text NOT NULL,
    token_hash bytea UNIQUE,
    created_at timestamptz NOT NULL,
    used_at timestamptz
);
CREATE INDEX address_requests_user ON address_requests (user_id, created_at);

-- +goose Down

DROP TABLE address_requests;
ALTER TABLE invitations DROP COLUMN page_token_hash;
ALTER TABLE invitations DROP COLUMN proves;
DROP INDEX users_email;
DROP INDEX users_email_unique;
-- The older index allows each address once.
UPDATE users u SET email = u.id || '.' || u.email
WHERE u.email_confirmed_at IS NULL AND EXISTS (SELECT 1 FROM users o WHERE lower(o.email) = lower(u.email) AND o.id <> u.id AND (o.email_confirmed_at IS NOT NULL OR o.id < u.id));
CREATE UNIQUE INDEX users_email_unique ON users (lower(email));
ALTER TABLE users DROP COLUMN email_confirmed_at;
