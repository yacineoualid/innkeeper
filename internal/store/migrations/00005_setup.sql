-- SPDX-License-Identifier: AGPL-3.0-only
-- Setup wizard answers, the setup profile and sealed settings secrets
-- (ADR-0014).

-- +goose Up

ALTER TABLE installation
    -- The protojson of innkeeper.setup.v1.SetupAnswers.
    ADD COLUMN answers jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN profile text NOT NULL DEFAULT ''
        CHECK (profile IN ('', 'personal_server', 'personal_shared', 'commercial_single', 'commercial_shared')),
    ADD COLUMN setup_finished_at timestamptz,
    ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();

-- Secrets from the settings, sealed with the key-encryption key. Their
-- values never leave the control plane.
CREATE TABLE settings_secrets (
    name text PRIMARY KEY CHECK (name IN ('s3_secret_key', 'ai_key')),
    sealed bytea NOT NULL,
    updated_at timestamptz NOT NULL
);

-- +goose Down

DROP TABLE settings_secrets;
ALTER TABLE installation
    DROP COLUMN answers,
    DROP COLUMN profile,
    DROP COLUMN setup_finished_at,
    DROP COLUMN updated_at;
