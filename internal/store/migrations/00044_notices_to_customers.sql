-- SPDX-License-Identifier: AGPL-3.0-only
-- Notices go to those whom they are about, and everybody chooses (ADR-0034,
-- decision 20).

-- +goose Up

-- A topic has one row for the staff, and one for each customer that was told of
-- it.
ALTER TABLE notices DROP CONSTRAINT notices_pkey;
ALTER TABLE notices ADD COLUMN customer_id uuid REFERENCES organizations ON DELETE CASCADE;
CREATE UNIQUE INDEX notices_to ON notices (topic, customer_id) NULLS NOT DISTINCT;

-- What people chose. Without a row, those who are written to anyway are.
CREATE TABLE notice_choices (
    user_id uuid NOT NULL,
    organization_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('sites', 'space', 'backups', 'servers', 'updates')),
    wanted boolean NOT NULL,
    PRIMARY KEY (user_id, organization_id, kind),
    FOREIGN KEY (user_id, organization_id) REFERENCES memberships ON DELETE CASCADE
);

-- Who hears about a project: its customer, or the staff if that is NULL. The
-- staff do too while the customer has no owner yet, as nobody else would.
CREATE VIEW project_audiences AS
SELECT a.id AS account_id, o.id AS customer_id
FROM hosting_accounts a
LEFT JOIN organizations o ON o.id = a.customer_id
    AND EXISTS (SELECT 1 FROM memberships m WHERE m.organization_id = o.id AND m.role = 'owner');

-- +goose Down

DROP VIEW project_audiences;
DROP TABLE notice_choices;
DELETE FROM notices WHERE customer_id IS NOT NULL;
DROP INDEX notices_to;
ALTER TABLE notices DROP COLUMN customer_id;
ALTER TABLE notices ADD PRIMARY KEY (topic);
