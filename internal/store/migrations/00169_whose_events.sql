-- SPDX-License-Identifier: AGPL-3.0-only
-- Of which project and which customer an entry of the audit log is (ADR-0078), so
-- that its people can read what happened there. As with seller_id, neither is in
-- the hash: they say nothing that the entry does not. A customer is the one whose
-- project it was at that moment. Whoever gets the project later does not read what
-- was before.

-- +goose Up

ALTER TABLE audit_events ADD COLUMN project_id uuid, ADD COLUMN customer_id uuid;

-- The project that something belongs to: by its ID, also once it was removed, or
-- else by the name in the details.
-- +goose StatementBegin
CREATE FUNCTION project_of_event(kind text, target text, details jsonb) RETURNS uuid LANGUAGE plpgsql STABLE AS $$
DECLARE
    it uuid;
    project uuid;
BEGIN
    IF target ~ '^[0-9a-f]{8}-([0-9a-f]{4}-){3}[0-9a-f]{12}$' THEN
        it := target::uuid;
        CASE kind
        WHEN 'hosting_account' THEN RETURN it;
        WHEN 'site' THEN SELECT account_id INTO project FROM sites WHERE id = it;
        WHEN 'process' THEN SELECT account_id INTO project FROM processes WHERE id = it;
        WHEN 'container_app' THEN SELECT account_id INTO project FROM container_apps WHERE id = it;
        WHEN 'database' THEN SELECT account_id INTO project FROM databases WHERE id = it;
        WHEN 'database_user' THEN SELECT account_id INTO project FROM database_users WHERE id = it;
        WHEN 'ssh_key' THEN SELECT account_id INTO project FROM ssh_keys WHERE id = it;
        WHEN 'ftp_account' THEN SELECT account_id INTO project FROM ftp_accounts WHERE id = it;
        WHEN 'zone' THEN SELECT account_id INTO project FROM zones WHERE id = it;
        WHEN 'mail_domain' THEN SELECT account_id INTO project FROM mail_domains WHERE id = it;
        WHEN 'mailbox' THEN SELECT d.account_id INTO project FROM mailboxes b JOIN mail_domains d ON d.id = b.domain_id WHERE b.id = it;
        WHEN 'invitation' THEN SELECT account_id INTO project FROM invitations WHERE id = it;
        ELSE NULL;
        END CASE;
    END IF;
    IF project IS NULL AND kind IN ('process', 'container_app', 'database', 'database_user', 'ssh_key', 'ftp_account', 'zone', 'mail_domain', 'mailbox', 'move') THEN
        SELECT id INTO project FROM hosting_accounts WHERE name = details ->> 'project' AND deleted_at IS NULL;
    END IF;
    RETURN project;
END $$;

CREATE FUNCTION customer_of_event(kind text, target text, project uuid) RETURNS uuid LANGUAGE plpgsql STABLE AS $$
DECLARE
    it uuid;
    customer uuid;
BEGIN
    IF project IS NOT NULL THEN
        SELECT a.customer_id INTO customer FROM hosting_accounts a WHERE a.id = project;
    ELSIF target ~ '^[0-9a-f]{8}-([0-9a-f]{4}-){3}[0-9a-f]{12}$' THEN
        it := target::uuid;
        CASE kind
        WHEN 'customer' THEN customer := it;
        WHEN 'domain' THEN SELECT d.customer_id INTO customer FROM domains d WHERE d.id = it;
        WHEN 'invitation' THEN SELECT o.id INTO customer FROM invitations i JOIN organizations o ON o.id = i.organization_id AND o.kind = 'customer' WHERE i.id = it;
        WHEN 'program' THEN SELECT p.customer_id INTO customer FROM programs p WHERE p.id = it;
        ELSE NULL;
        END CASE;
    END IF;
    RETURN customer;
END $$;

CREATE FUNCTION audit_events_whose() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.project_id := project_of_event(NEW.target_type, NEW.target_id, NEW.details);
    NEW.customer_id := customer_of_event(NEW.target_type, NEW.target_id, NEW.project_id);
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER audit_events_whose BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION audit_events_whose();

-- Those that are there already. Nothing that the hashes cover changes.
ALTER TABLE audit_events DISABLE TRIGGER audit_events_no_change;
UPDATE audit_events SET project_id = project_of_event(target_type, target_id, details)
WHERE target_type IN ('hosting_account', 'site', 'process', 'container_app', 'database', 'database_user', 'ssh_key', 'ftp_account', 'zone', 'mail_domain', 'mailbox', 'move', 'invitation');
UPDATE audit_events SET customer_id = customer_of_event(target_type, target_id, project_id)
WHERE project_id IS NOT NULL OR target_type IN ('customer', 'domain', 'invitation', 'program');
ALTER TABLE audit_events ENABLE TRIGGER audit_events_no_change;

CREATE INDEX audit_events_project ON audit_events (project_id, id DESC) WHERE project_id IS NOT NULL;
CREATE INDEX audit_events_customer ON audit_events (customer_id, id DESC) WHERE customer_id IS NOT NULL AND project_id IS NULL;

-- +goose Down

DROP TRIGGER audit_events_whose ON audit_events;
DROP FUNCTION audit_events_whose;
DROP FUNCTION customer_of_event;
DROP FUNCTION project_of_event;
ALTER TABLE audit_events DROP COLUMN project_id, DROP COLUMN customer_id;
