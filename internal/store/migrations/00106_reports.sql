-- SPDX-License-Identifier: AGPL-3.0-only
-- Reports of what is wrong with something that is hosted here, and reasons for whoever is
-- suspended (ADR-0052, decisions 21 to 25).

-- +goose Up
CREATE TABLE reports (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    number text NOT NULL UNIQUE,
    received_at timestamptz NOT NULL,
    kind text NOT NULL CHECK (kind IN ('false_page', 'harmful_files', 'attack', 'copyright', 'child_abuse', 'law', 'other')),
    addresses text[] NOT NULL,
    -- Those of them that are nobody's here.
    not_here text[] NOT NULL,
    why text NOT NULL,
    -- Who sent it. Empty if they did not say, and a year after the decision.
    name text NOT NULL,
    email text NOT NULL,
    language text NOT NULL,
    -- For copyright in the USA: the work, where they are reached, and their signature.
    work text NOT NULL DEFAULT '',
    postal text NOT NULL DEFAULT '',
    phone text NOT NULL DEFAULT '',
    signature text NOT NULL DEFAULT '',
    -- When the staff were told.
    told_at timestamptz,
    outcome text NOT NULL DEFAULT '' CHECK (outcome IN ('', 'suspended', 'dealt_with', 'nothing')),
    note text NOT NULL DEFAULT '',
    decided_at timestamptz,
    decided_by uuid REFERENCES users ON DELETE SET NULL,
    CHECK ((outcome = '') = (decided_at IS NULL))
);
CREATE INDEX reports_waiting ON reports (received_at) WHERE outcome = '';
CREATE INDEX reports_untold ON reports (received_at) WHERE told_at IS NULL;
CREATE INDEX reports_email ON reports (email, received_at) WHERE email <> '';

-- Whose the addresses were when the report came in.
CREATE TABLE reported_projects (
    report_id uuid NOT NULL REFERENCES reports ON DELETE CASCADE,
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    PRIMARY KEY (report_id, account_id)
);
CREATE INDEX reported_projects_account ON reported_projects (account_id);

-- Where authorities, customers and owners of copyrights in the USA reach the host. One row.
CREATE TABLE report_contacts (
    only_one boolean PRIMARY KEY DEFAULT true CHECK (only_one),
    authorities_email text NOT NULL,
    authorities_languages text[] NOT NULL,
    customers_email text NOT NULL,
    agent_name text NOT NULL,
    agent_address text[] NOT NULL,
    agent_phone text NOT NULL,
    agent_email text NOT NULL,
    updated_at timestamptz NOT NULL
);

-- What the EU wants somebody to be told who is suspended for the law or for the terms.
ALTER TABLE suspensions
    ADD COLUMN ground text NOT NULL DEFAULT '' CHECK (ground IN ('', 'broken_into', 'law', 'terms', 'other')),
    ADD COLUMN basis text NOT NULL DEFAULT '',
    ADD COLUMN because text NOT NULL DEFAULT '',
    ADD COLUMN found text NOT NULL DEFAULT '' CHECK (found IN ('', 'reported', 'looked', 'program')),
    ADD COLUMN for_good boolean NOT NULL DEFAULT false;

ALTER TABLE notice_choices DROP CONSTRAINT notice_choices_kind_check;
ALTER TABLE notice_choices ADD CONSTRAINT notice_choices_kind_check
    CHECK (kind IN ('sites', 'space', 'limits', 'backups', 'servers', 'updates', 'mail', 'billing', 'reports'));

-- +goose Down
DELETE FROM notice_choices WHERE kind = 'reports';
ALTER TABLE notice_choices DROP CONSTRAINT notice_choices_kind_check;
ALTER TABLE notice_choices ADD CONSTRAINT notice_choices_kind_check
    CHECK (kind IN ('sites', 'space', 'limits', 'backups', 'servers', 'updates', 'mail', 'billing'));
ALTER TABLE suspensions DROP COLUMN ground, DROP COLUMN basis, DROP COLUMN because, DROP COLUMN found, DROP COLUMN for_good;
DROP TABLE report_contacts;
DROP TABLE reported_projects;
DROP TABLE reports;
