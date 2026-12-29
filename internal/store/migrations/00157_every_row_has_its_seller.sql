-- SPDX-License-Identifier: AGPL-3.0-only
-- Everything about money says which firm it is of, or leads to exactly one (ADR-0069).

-- +goose Up
-- The first seller is there from the start, without a name until somebody says who it is. So a brand
-- always has one, and nothing needs a word for none.
ALTER TABLE sellers DROP CONSTRAINT sellers_country_check, DROP CONSTRAINT sellers_currency_check,
    ADD CONSTRAINT sellers_said CHECK (legal_name = '' OR country ~ '^[A-Z]{2}$' AND currency ~ '^[A-Z]{3}$');
INSERT INTO sellers (legal_name, address_lines, city, country, currency, created_at, updated_at)
SELECT '', '{}', '', '', '', now(), now() WHERE NOT EXISTS (SELECT 1 FROM sellers);

-- Until now there was one, so all of it is of that one. It comes as a default, since the ledger cannot be
-- changed, and nothing is of the first one by default afterwards.
-- +goose StatementBegin
CREATE FUNCTION the_only_seller() RETURNS uuid LANGUAGE sql STABLE AS $$ SELECT id FROM sellers ORDER BY created_at, id LIMIT 1 $$;
-- +goose StatementEnd
ALTER TABLE brands ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE products ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE terms ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE vouchers ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE unwelcome ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE cancellations ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE withdrawals ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE billing_problems ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE orders ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE ledger_movements ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE income_months ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE income_marks ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE income_ends ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE new_sites ADD COLUMN seller_id uuid NOT NULL DEFAULT the_only_seller() REFERENCES sellers;
ALTER TABLE brands ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE products ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE terms ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE vouchers ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE unwelcome ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE cancellations ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE withdrawals ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE billing_problems ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE orders ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE ledger_movements ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE income_months ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE income_marks ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE income_ends ALTER COLUMN seller_id DROP DEFAULT;
ALTER TABLE new_sites ALTER COLUMN seller_id DROP DEFAULT;
DROP FUNCTION the_only_seller;

-- What was the only one of its name is so for one seller now.
DROP INDEX products_name, terms_name, terms_role;
CREATE UNIQUE INDEX products_name ON products (seller_id, lower(name));
CREATE UNIQUE INDEX terms_name ON terms (seller_id, lower(name)) WHERE retired_at IS NULL;
CREATE UNIQUE INDEX terms_role ON terms (seller_id, role) WHERE retired_at IS NULL AND role <> 'other';
ALTER TABLE vouchers DROP CONSTRAINT vouchers_code_key, ADD UNIQUE (seller_id, code);
ALTER TABLE unwelcome DROP CONSTRAINT unwelcome_kind_value_key, ADD UNIQUE (seller_id, kind, value);
ALTER TABLE income_marks DROP CONSTRAINT income_marks_month_fkey, DROP CONSTRAINT income_marks_pkey, ADD PRIMARY KEY (seller_id, month, subscription_id);
ALTER TABLE income_months DROP CONSTRAINT income_months_pkey, ADD PRIMARY KEY (seller_id, month);
ALTER TABLE income_marks ADD FOREIGN KEY (seller_id, month) REFERENCES income_months ON DELETE CASCADE;
ALTER TABLE new_sites DROP COLUMN id, ADD PRIMARY KEY (seller_id);
CREATE INDEX brands_seller ON brands (seller_id);
CREATE INDEX ledger_movements_seller ON ledger_movements (seller_id, happened_at);
-- What it is about can have its name from elsewhere, such as a dispute at a payment service.
ALTER TABLE ledger_movements DROP CONSTRAINT ledger_movements_key_key, ADD CONSTRAINT ledger_movements_key UNIQUE (seller_id, key);
CREATE INDEX orders_seller ON orders (seller_id, created_at DESC);

-- +goose StatementBegin
-- Whom somebody buys from is up to their brand.
CREATE FUNCTION seller_of_customer(customer uuid) RETURNS uuid LANGUAGE sql STABLE AS $$
    SELECT b.seller_id FROM organizations o JOIN brands b ON b.id = o.brand_id WHERE o.id = customer
$$;
-- +goose StatementEnd

-- +goose StatementBegin
-- Nothing mixes two sellers, whatever forgot to ask.
CREATE FUNCTION of_one_seller() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    this uuid;
    other uuid;
BEGIN
    CASE TG_TABLE_NAME
    WHEN 'subscriptions' THEN
        this := (SELECT p.seller_id FROM products p WHERE p.id = NEW.product_id);
        other := seller_of_customer(NEW.customer_id);
    WHEN 'orders' THEN
        this := NEW.seller_id;
        other := (SELECT p.seller_id FROM products p WHERE p.id = NEW.product_id);
    WHEN 'invoices' THEN
        this := NEW.seller_id;
        -- What somebody had before they went to another firm is corrected by whoever sold it.
        other := coalesce((SELECT i.seller_id FROM invoices i WHERE i.id = NEW.corrects_id), seller_of_customer(NEW.customer_id), this);
    WHEN 'ledger_entries' THEN
        this := (SELECT m.seller_id FROM ledger_movements m WHERE m.id = NEW.movement_id);
        other := coalesce((SELECT i.seller_id FROM invoices i WHERE i.id = NEW.invoice_id), this);
    WHEN 'payment_attempts' THEN
        this := (SELECT s.seller_id FROM payment_services s WHERE s.id = NEW.service_id);
        other := coalesce((SELECT i.seller_id FROM invoices i WHERE i.id = NEW.invoice_id), this);
    END CASE;
    IF this IS DISTINCT FROM other THEN
        RAISE EXCEPTION '% of one seller with something of another', TG_TABLE_NAME;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER subscriptions_of_one_seller BEFORE INSERT ON subscriptions FOR EACH ROW EXECUTE FUNCTION of_one_seller();
CREATE TRIGGER orders_of_one_seller BEFORE INSERT ON orders FOR EACH ROW EXECUTE FUNCTION of_one_seller();
CREATE TRIGGER invoices_of_one_seller BEFORE INSERT ON invoices FOR EACH ROW EXECUTE FUNCTION of_one_seller();
CREATE TRIGGER ledger_entries_of_one_seller BEFORE INSERT ON ledger_entries FOR EACH ROW EXECUTE FUNCTION of_one_seller();
CREATE TRIGGER payment_attempts_of_one_seller BEFORE INSERT ON payment_attempts FOR EACH ROW EXECUTE FUNCTION of_one_seller();

-- +goose Down
DROP TRIGGER payment_attempts_of_one_seller ON payment_attempts;
DROP TRIGGER ledger_entries_of_one_seller ON ledger_entries;
DROP TRIGGER invoices_of_one_seller ON invoices;
DROP TRIGGER orders_of_one_seller ON orders;
DROP TRIGGER subscriptions_of_one_seller ON subscriptions;
DROP FUNCTION of_one_seller;
DROP FUNCTION seller_of_customer;
ALTER TABLE new_sites DROP COLUMN seller_id, ADD COLUMN id boolean PRIMARY KEY DEFAULT true CHECK (id);
ALTER TABLE income_marks DROP CONSTRAINT income_marks_seller_id_month_fkey, DROP CONSTRAINT income_marks_pkey, DROP COLUMN seller_id, ADD PRIMARY KEY (month, subscription_id);
ALTER TABLE income_months DROP CONSTRAINT income_months_pkey, DROP COLUMN seller_id, ADD PRIMARY KEY (month);
ALTER TABLE income_marks ADD FOREIGN KEY (month) REFERENCES income_months ON DELETE CASCADE;
ALTER TABLE unwelcome DROP COLUMN seller_id, ADD UNIQUE (kind, value);
ALTER TABLE vouchers DROP COLUMN seller_id, ADD UNIQUE (code);
ALTER TABLE terms DROP COLUMN seller_id;
CREATE UNIQUE INDEX terms_name ON terms (lower(name)) WHERE retired_at IS NULL;
CREATE UNIQUE INDEX terms_role ON terms (role) WHERE retired_at IS NULL AND role <> 'other';
ALTER TABLE products DROP COLUMN seller_id;
CREATE UNIQUE INDEX products_name ON products (lower(name));
ALTER TABLE brands DROP COLUMN seller_id;
ALTER TABLE cancellations DROP COLUMN seller_id;
ALTER TABLE withdrawals DROP COLUMN seller_id;
ALTER TABLE billing_problems DROP COLUMN seller_id;
ALTER TABLE orders DROP COLUMN seller_id;
ALTER TABLE ledger_movements DROP COLUMN seller_id, ADD CONSTRAINT ledger_movements_key_key UNIQUE (key);
ALTER TABLE income_ends DROP COLUMN seller_id;
DELETE FROM sellers WHERE legal_name = '';
ALTER TABLE sellers DROP CONSTRAINT sellers_said, ADD CONSTRAINT sellers_country_check CHECK (country ~ '^[A-Z]{2}$'), ADD CONSTRAINT sellers_currency_check CHECK (currency ~ '^[A-Z]{3}$');
