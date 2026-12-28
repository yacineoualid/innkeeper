-- SPDX-License-Identifier: AGPL-3.0-only
-- What happened, for programs of others, and the addresses that hear of it (ADR-0057, decisions 19 to 26).

-- +goose Up
-- Triggers write these, in the transaction of the change itself: so none is forgotten, whatever part of
-- Innkeeper it was, and none is there of a change that did not happen. IDs only, and nothing of people.
-- They refer to nothing, as they stay when it is gone.
CREATE TABLE happenings (
    seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- For programs. No number: after a restore from a backup, numbers would come twice.
    id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    -- In which order programs get them. One place gives these out, after the transaction: seq has gaps
    -- that others fill later, and whoever asks for all after the last would miss those.
    n bigint UNIQUE,
    -- Such as bill.issued. All of them are in internal/hooks/kinds.go.
    kind text NOT NULL,
    at timestamptz NOT NULL DEFAULT now(),
    -- What the word before the dot is about, and whose it is.
    subject_id uuid NOT NULL,
    customer_id uuid,
    project_id uuid
);
CREATE INDEX happenings_new ON happenings (seq) WHERE n IS NULL;
CREATE INDEX happenings_at ON happenings (at);

-- An address that is told: a webhook.
CREATE TABLE hooks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    url text NOT NULL CHECK (url LIKE 'https://%'),
    -- Empty for all.
    kinds text[] NOT NULL DEFAULT '{}',
    -- It may be a machine in the own network.
    inside boolean NOT NULL DEFAULT false,
    -- Sealed. The old one counts, too, for a day after a change.
    secret bytea NOT NULL,
    old_secret bytea,
    old_until timestamptz,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    worked_at timestamptz,
    -- Since when nothing works, how often it was tried since, and when it gets its next try.
    failing_since timestamptz,
    failures integer NOT NULL DEFAULT 0,
    pause_until timestamptz,
    stopped_at timestamptz,
    -- staff: somebody did. failed: it did not work for days. gone: it said that it is gone.
    stopped_for text NOT NULL DEFAULT '' CHECK (stopped_for IN ('', 'staff', 'failed', 'gone')),
    CHECK ((old_secret IS NULL) = (old_until IS NULL)),
    CHECK ((failing_since IS NULL) = (failures = 0)),
    CHECK ((stopped_at IS NULL) = (stopped_for = ''))
);
CREATE UNIQUE INDEX hooks_name ON hooks (lower(name));

CREATE TABLE hook_deliveries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    hook_id uuid NOT NULL REFERENCES hooks ON DELETE CASCADE,
    -- NULL for a trial.
    happening_id uuid REFERENCES happenings (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    state text NOT NULL DEFAULT 'waits' CHECK (state IN ('waits', 'done', 'failed')),
    next_at timestamptz,
    tries integer NOT NULL DEFAULT 0,
    -- What came of the last try.
    tried_at timestamptz,
    status integer,
    problem text NOT NULL DEFAULT '',
    answer text NOT NULL DEFAULT '',
    took_ms integer,
    CHECK ((state = 'waits') = (next_at IS NOT NULL))
);
CREATE INDEX hook_deliveries_due ON hook_deliveries (hook_id, next_at) WHERE next_at IS NOT NULL;
CREATE INDEX hook_deliveries_of ON hook_deliveries (hook_id, created_at DESC, id);
CREATE INDEX hook_deliveries_happening ON hook_deliveries (happening_id);

-- +goose StatementBegin
CREATE FUNCTION happened(kind text, subject uuid, customer uuid, project uuid) RETURNS void LANGUAGE sql AS $$
    INSERT INTO happenings (kind, subject_id, customer_id, project_id)
    VALUES (kind, subject, coalesce(customer, (SELECT a.customer_id FROM hosting_accounts a WHERE a.id = project)), project);
$$;

CREATE FUNCTION customers_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        PERFORM happened('customer.created', NEW.id, NEW.id, NULL);
    ELSIF TG_OP = 'DELETE' THEN
        PERFORM happened('customer.removed', OLD.id, OLD.id, NULL);
    ELSIF NEW.name <> OLD.name THEN
        PERFORM happened('customer.changed', NEW.id, NEW.id, NULL);
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION projects_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        PERFORM happened('project.created', NEW.id, NEW.customer_id, NEW.id);
        RETURN NULL;
    END IF;
    IF NEW.removed_at IS NOT NULL THEN
        IF OLD.removed_at IS NULL THEN
            PERFORM happened('project.removed', NEW.id, NEW.customer_id, NEW.id);
        END IF;
        RETURN NULL;
    END IF;
    IF OLD.removed_at IS NOT NULL THEN
        PERFORM happened('project.restored', NEW.id, NEW.customer_id, NEW.id);
    END IF;
    IF NEW.customer_id IS DISTINCT FROM OLD.customer_id THEN
        -- Whose it is now. What it was before, whoever asks knows from before.
        PERFORM happened('project.moved', NEW.id, NEW.customer_id, NEW.id);
    END IF;
    IF OLD.suspended_at IS NULL AND NEW.suspended_at IS NOT NULL THEN
        PERFORM happened('project.suspended', NEW.id, NEW.customer_id, NEW.id);
    ELSIF OLD.suspended_at IS NOT NULL AND NEW.suspended_at IS NULL THEN
        PERFORM happened('project.resumed', NEW.id, NEW.customer_id, NEW.id);
    END IF;
    IF (NEW.cpu_percent, NEW.memory_bytes, NEW.processes, NEW.disk_bytes, NEW.plan_id) IS DISTINCT FROM (OLD.cpu_percent, OLD.memory_bytes, OLD.processes, OLD.disk_bytes, OLD.plan_id) THEN
        PERFORM happened('project.changed', NEW.id, NEW.customer_id, NEW.id);
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION sites_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        PERFORM happened('site.created', NEW.id, NULL, NEW.account_id);
    ELSIF OLD.removed_at IS NULL AND NEW.removed_at IS NOT NULL THEN
        PERFORM happened('site.removed', NEW.id, NULL, NEW.account_id);
    ELSIF OLD.removed_at IS NOT NULL AND NEW.removed_at IS NULL THEN
        PERFORM happened('site.restored', NEW.id, NULL, NEW.account_id);
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION orders_happen() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    project uuid := (SELECT s.account_id FROM subscriptions s WHERE s.id = NEW.subscription_id);
    -- An order has the ID that the customer gets, and there is none before it is accepted.
    customer uuid := (SELECT o.id FROM organizations o WHERE o.id = NEW.customer_id);
BEGIN
    IF OLD.accepted_at IS NULL AND NEW.accepted_at IS NOT NULL THEN
        PERFORM happened('order.accepted', NEW.id, customer, project);
    END IF;
    IF NEW.state <> OLD.state AND NEW.state IN ('review', 'refused', 'lapsed') THEN
        PERFORM happened(CASE NEW.state WHEN 'review' THEN 'order.waiting' WHEN 'refused' THEN 'order.refused' ELSE 'order.lapsed' END, NEW.id, customer, project);
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION subscriptions_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        PERFORM happened(CASE WHEN NEW.follows_id IS NULL THEN 'subscription.started' ELSE 'subscription.changed' END, NEW.id, NEW.customer_id, NEW.account_id);
    ELSIF NEW.ended_at IS NOT NULL OR NEW.becomes_price_id IS NOT NULL OR OLD.becomes_price_id IS NOT NULL THEN
        -- It is over, which the next function says, or becomes another one.
        RETURN NULL;
    ELSIF OLD.ends_on IS NULL AND NEW.ends_on IS NOT NULL THEN
        PERFORM happened('subscription.ending', NEW.id, NEW.customer_id, NEW.account_id);
    ELSIF OLD.ends_on IS NOT NULL AND NEW.ends_on IS NULL THEN
        PERFORM happened('subscription.goes_on', NEW.id, NEW.customer_id, NEW.account_id);
    END IF;
    RETURN NULL;
END;
$$;
-- At the end of the transaction: only then it is known whether another one took its place.
CREATE FUNCTION subscriptions_end() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM subscriptions s WHERE s.follows_id = NEW.id) THEN
        PERFORM happened('subscription.ended', NEW.id, NEW.customer_id, NEW.account_id);
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION invoices_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' OR OLD.number IS NULL THEN
        PERFORM happened(CASE NEW.kind WHEN 'invoice' THEN 'bill.issued' ELSE 'credit_note.issued' END, NEW.id, NEW.customer_id, NULL);
    END IF;
    RETURN NULL;
END;
$$;
-- Whether something is owed on a bill, only the ledger knows.
CREATE FUNCTION debts_happen() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    owed bigint := (SELECT sum(amount) FROM ledger_entries WHERE invoice_id = NEW.invoice_id);
BEGIN
    IF owed = 0 AND NEW.amount < 0 THEN
        PERFORM happened('bill.settled', NEW.invoice_id, NEW.customer_id, NULL);
    ELSIF owed = NEW.amount AND NEW.amount > 0 AND EXISTS (SELECT 1 FROM ledger_entries WHERE invoice_id = NEW.invoice_id AND id < NEW.id) THEN
        PERFORM happened('bill.reopened', NEW.invoice_id, NEW.customer_id, NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE FUNCTION payments_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM happened(CASE NEW.kind WHEN 'received' THEN 'payment.received' WHEN 'taken_back' THEN 'payment.taken_back' ELSE 'refund.made' END, NEW.id, NEW.customer_id, NULL);
    RETURN NULL;
END;
$$;

CREATE FUNCTION domains_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.state = 'active' THEN
        IF TG_OP = 'INSERT' OR OLD.state <> 'active' THEN
            PERFORM happened(CASE WHEN TG_OP = 'UPDATE' AND OLD.state = 'out' THEN 'domain.recovered' ELSE 'domain.registered' END, NEW.id, NEW.customer_id, NEW.project_id);
        -- Registrars mend a day or two now and then. A renewal is for a year.
        ELSIF NEW.ends_at >= OLD.ends_at + interval '180 days' THEN
            PERFORM happened('domain.renewed', NEW.id, NEW.customer_id, NEW.project_id);
        END IF;
    ELSIF TG_OP = 'UPDATE' AND NEW.state <> OLD.state AND NEW.state IN ('out', 'lost', 'ended') THEN
        PERFORM happened(CASE NEW.state WHEN 'out' THEN 'domain.ran_out' WHEN 'lost' THEN 'domain.failed' ELSE 'domain.ended' END, NEW.id, NEW.customer_id, NEW.project_id);
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION tickets_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        PERFORM happened('ticket.removed', OLD.id, OLD.customer_id, OLD.project_id);
    ELSE
        PERFORM happened(CASE TG_OP WHEN 'INSERT' THEN 'ticket.opened' ELSE 'ticket.closed' END, NEW.id, NEW.customer_id, NEW.project_id);
    END IF;
    RETURN NULL;
END;
$$;
CREATE FUNCTION ticket_messages_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- The first is the ticket itself.
    IF EXISTS (SELECT 1 FROM ticket_messages WHERE ticket_id = NEW.ticket_id AND id <> NEW.id AND kind <> 'note') THEN
        PERFORM happened(CASE NEW.kind WHEN 'staff' THEN 'ticket.answered' ELSE 'ticket.customer_wrote' END, t.id, t.customer_id, t.project_id) FROM tickets t WHERE t.id = NEW.ticket_id;
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION backups_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM happened('backup.' || NEW.state, NEW.id, NULL, NEW.account_id);
    RETURN NULL;
END;
$$;

CREATE FUNCTION alerts_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM happened(CASE TG_OP WHEN 'INSERT' THEN 'alert.began' ELSE 'alert.ended' END, NEW.id, NULL, NEW.account_id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER customers_happen AFTER INSERT OR UPDATE OF name ON organizations FOR EACH ROW WHEN (NEW.kind = 'customer') EXECUTE FUNCTION customers_happen();
CREATE TRIGGER customers_happen_no_more AFTER DELETE ON organizations FOR EACH ROW WHEN (OLD.kind = 'customer') EXECUTE FUNCTION customers_happen();
CREATE TRIGGER projects_happen AFTER INSERT OR UPDATE OF removed_at, customer_id, suspended_at, cpu_percent, memory_bytes, processes, disk_bytes, plan_id ON hosting_accounts FOR EACH ROW EXECUTE FUNCTION projects_happen();
CREATE TRIGGER sites_happen AFTER INSERT OR UPDATE OF removed_at ON sites FOR EACH ROW EXECUTE FUNCTION sites_happen();
CREATE TRIGGER orders_happen AFTER UPDATE OF state, accepted_at ON orders FOR EACH ROW EXECUTE FUNCTION orders_happen();
CREATE TRIGGER subscriptions_happen AFTER INSERT OR UPDATE OF ends_on ON subscriptions FOR EACH ROW EXECUTE FUNCTION subscriptions_happen();
CREATE CONSTRAINT TRIGGER subscriptions_end AFTER UPDATE OF ended_at ON subscriptions DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (OLD.ended_at IS NULL AND NEW.ended_at IS NOT NULL) EXECUTE FUNCTION subscriptions_end();
CREATE TRIGGER invoices_happen AFTER INSERT OR UPDATE OF number ON invoices FOR EACH ROW WHEN (NEW.number IS NOT NULL) EXECUTE FUNCTION invoices_happen();
CREATE TRIGGER debts_happen AFTER INSERT ON ledger_entries FOR EACH ROW WHEN (NEW.account = 'receivable') EXECUTE FUNCTION debts_happen();
CREATE TRIGGER payments_happen AFTER INSERT ON ledger_movements FOR EACH ROW WHEN (NEW.kind IN ('received', 'taken_back', 'refunded')) EXECUTE FUNCTION payments_happen();
CREATE TRIGGER domains_happen AFTER INSERT OR UPDATE OF state, ends_at ON domains FOR EACH ROW EXECUTE FUNCTION domains_happen();
CREATE TRIGGER tickets_happen AFTER INSERT OR DELETE ON tickets FOR EACH ROW EXECUTE FUNCTION tickets_happen();
CREATE TRIGGER tickets_happen_no_more AFTER UPDATE OF state ON tickets FOR EACH ROW WHEN (NEW.state = 'closed' AND OLD.state <> 'closed') EXECUTE FUNCTION tickets_happen();
CREATE TRIGGER ticket_messages_happen AFTER INSERT ON ticket_messages FOR EACH ROW WHEN (NEW.kind <> 'note') EXECUTE FUNCTION ticket_messages_happen();
CREATE TRIGGER backups_happen AFTER UPDATE OF state ON backups FOR EACH ROW WHEN (NEW.state <> OLD.state AND NEW.state IN ('incomplete', 'failed')) EXECUTE FUNCTION backups_happen();
CREATE TRIGGER alerts_happen AFTER INSERT ON alerts FOR EACH ROW EXECUTE FUNCTION alerts_happen();
CREATE TRIGGER alerts_happen_no_more AFTER UPDATE OF ended_at ON alerts FOR EACH ROW WHEN (OLD.ended_at IS NULL AND NEW.ended_at IS NOT NULL) EXECUTE FUNCTION alerts_happen();

-- +goose Down
DROP TRIGGER customers_happen ON organizations;
DROP TRIGGER customers_happen_no_more ON organizations;
DROP TRIGGER projects_happen ON hosting_accounts;
DROP TRIGGER sites_happen ON sites;
DROP TRIGGER orders_happen ON orders;
DROP TRIGGER subscriptions_happen ON subscriptions;
DROP TRIGGER subscriptions_end ON subscriptions;
DROP TRIGGER invoices_happen ON invoices;
DROP TRIGGER debts_happen ON ledger_entries;
DROP TRIGGER payments_happen ON ledger_movements;
DROP TRIGGER domains_happen ON domains;
DROP TRIGGER tickets_happen ON tickets;
DROP TRIGGER tickets_happen_no_more ON tickets;
DROP TRIGGER ticket_messages_happen ON ticket_messages;
DROP TRIGGER backups_happen ON backups;
DROP TRIGGER alerts_happen ON alerts;
DROP TRIGGER alerts_happen_no_more ON alerts;
DROP FUNCTION customers_happen, projects_happen, sites_happen, orders_happen, subscriptions_happen, subscriptions_end, invoices_happen, debts_happen, payments_happen,
    domains_happen, tickets_happen, ticket_messages_happen, backups_happen, alerts_happen, happened;
DROP TABLE hook_deliveries, hooks, happenings;
