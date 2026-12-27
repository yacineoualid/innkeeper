-- SPDX-License-Identifier: AGPL-3.0-only
-- The host's own legal texts, their versions, and who agreed to which (ADR-0045,
-- decisions 18 to 20).

-- +goose Up
CREATE TABLE terms (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    created_at timestamptz NOT NULL,
    -- NULL for a text that holds.
    retired_at timestamptz
);
CREATE UNIQUE INDEX terms_name ON terms (lower(name)) WHERE retired_at IS NULL;

CREATE TABLE term_versions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    terms_id uuid NOT NULL REFERENCES terms ON DELETE CASCADE,
    number integer NOT NULL CHECK (number > 0),
    body text NOT NULL,
    -- From this moment it holds.
    holds_from timestamptz NOT NULL,
    -- Customers are asked to agree to it. Otherwise they are only told.
    asks boolean NOT NULL,
    created_at timestamptz NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    UNIQUE (terms_id, number)
);

CREATE TABLE agreements (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    version_id uuid NOT NULL REFERENCES term_versions,
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    user_id uuid REFERENCES users ON DELETE SET NULL,
    -- As they were then, also when the customer or the person is gone.
    customer_name text NOT NULL,
    user_name text NOT NULL,
    user_email text NOT NULL,
    agreed_at timestamptz NOT NULL,
    ip inet
);
CREATE UNIQUE INDEX agreements_once ON agreements (version_id, customer_id);
CREATE INDEX agreements_customer ON agreements (customer_id);

-- What somebody agreed to stays as it was. Only who it was can be let go of, when the
-- customer or the person is removed: their names stay.
-- +goose StatementBegin
CREATE FUNCTION terms_never_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME = 'term_versions' THEN
        IF NEW.created_by IS NULL AND (to_jsonb(NEW) - 'created_by') = (to_jsonb(OLD) - 'created_by') THEN
            RETURN NEW;
        END IF;
    ELSIF (NEW.customer_id IS NULL OR NEW.customer_id = OLD.customer_id) AND (NEW.user_id IS NULL OR NEW.user_id = OLD.user_id)
        AND (to_jsonb(NEW) - 'customer_id' - 'user_id') = (to_jsonb(OLD) - 'customer_id' - 'user_id') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'what somebody agreed to never changes';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER term_versions_no_change BEFORE UPDATE ON term_versions
    FOR EACH ROW EXECUTE FUNCTION terms_never_change();
CREATE TRIGGER agreements_no_change BEFORE UPDATE ON agreements
    FOR EACH ROW EXECUTE FUNCTION terms_never_change();

-- +goose Down
DROP TABLE agreements;
DROP TABLE term_versions;
DROP TABLE terms;
DROP FUNCTION terms_never_change;
