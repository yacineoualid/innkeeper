-- SPDX-License-Identifier: AGPL-3.0-only
-- What customers do with a domain that they have (ADR-0053, decisions 20 to 22, and 29).

-- +goose Up
ALTER TABLE domains
    -- Whether its registry has a lock, as the registrar says.
    ADD COLUMN lockable boolean NOT NULL DEFAULT false,
    -- Since when its owners want it to have none. NULL: Innkeeper locks it.
    ADD COLUMN unlocked_at timestamptz,
    -- When somebody got the code to move it. Then Innkeeper looks whether it has left.
    ADD COLUMN code_read_at timestamptz,
    -- Where it is to lead soon, and since when somebody wants that. NULL for no change.
    ADD COLUMN lead_since timestamptz,
    ADD COLUMN lead_project_id uuid REFERENCES hosting_accounts,
    ADD COLUMN lead_servers text[] NOT NULL DEFAULT '{}',
    -- What a holder agreed to who came later, and when. What the first one did is with the order.
    ADD COLUMN agreed_text text NOT NULL DEFAULT '',
    ADD COLUMN agreed_at timestamptz,
    -- left: it moved to another registrar.
    ADD COLUMN ended_why text NOT NULL DEFAULT '' CHECK (ended_why IN ('', 'left')),
    ADD CONSTRAINT domains_lead CHECK ((lead_since IS NOT NULL) = (lead_project_id IS NOT NULL OR lead_servers <> '{}') AND (lead_project_id IS NULL OR lead_servers = '{}')),
    ADD CONSTRAINT domains_why CHECK (ended_why = '' OR state = 'ended');
-- leaving: it is taken from the registry, and some may still believe that the domain is signed.
ALTER TABLE domains DROP CONSTRAINT domains_key_state_check;
ALTER TABLE domains ADD CONSTRAINT domains_key_state_check CHECK (key_state IN ('', 'due', 'there', 'refused', 'leaving'));

-- +goose Down
UPDATE domains SET key_state = '' WHERE key_state = 'leaving';
ALTER TABLE domains DROP CONSTRAINT domains_key_state_check;
ALTER TABLE domains ADD CONSTRAINT domains_key_state_check CHECK (key_state IN ('', 'due', 'there', 'refused'));
ALTER TABLE domains DROP COLUMN ended_why, DROP COLUMN agreed_at, DROP COLUMN agreed_text, DROP COLUMN lead_servers, DROP COLUMN lead_project_id, DROP COLUMN lead_since,
    DROP COLUMN code_read_at, DROP COLUMN unlocked_at, DROP COLUMN lockable;
