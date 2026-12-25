-- SPDX-License-Identifier: AGPL-3.0-only
-- Apps of the catalogue that are installed into a site (ADR-0027, decision
-- 5), such as WordPress.

-- +goose Up

CREATE TABLE app_installations (
    id uuid PRIMARY KEY,
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    -- What was made for it. Its database and user are its own.
    site_id uuid NOT NULL REFERENCES sites,
    database_id uuid NOT NULL REFERENCES databases,
    database_user_id uuid NOT NULL REFERENCES database_users,
    -- The app of the catalogue, and what people chose for it.
    catalog_app text NOT NULL CHECK (catalog_app ~ '^[a-z][a-z0-9-]{0,30}[a-z0-9]$'),
    title text NOT NULL,
    language text NOT NULL,
    admin_user text NOT NULL,
    admin_email text NOT NULL,
    -- The database user's password, sealed, until the app is installed. The
    -- app's own settings then hold the only copy.
    password_sealed bytea,
    -- Goes up when a failed one is tried again, and when it goes.
    generation bigint NOT NULL DEFAULT 1,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    -- The app is in the site.
    finished_at timestamptz,
    -- The site was removed first.
    removed_at timestamptz,
    -- The server confirmed that nothing of the installation is left on it.
    deleted_at timestamptz,
    CHECK (num_nonnulls(finished_at, removed_at) <= 1),
    CONSTRAINT app_installations_password_while_needed CHECK ((password_sealed IS NOT NULL) = (num_nonnulls(finished_at, removed_at) = 0)),
    CHECK (deleted_at IS NULL OR num_nonnulls(finished_at, removed_at) = 1)
);
CREATE UNIQUE INDEX app_installations_site ON app_installations (site_id);
CREATE INDEX app_installations_account ON app_installations (account_id);
CREATE INDEX app_installations_database ON app_installations (database_id);
CREATE INDEX app_installations_database_user ON app_installations (database_user_id);

-- +goose Down

DROP TABLE app_installations;
