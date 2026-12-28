-- SPDX-License-Identifier: AGPL-3.0-only
-- A language model at the support desk (ADR-0056): what it is for, and what is kept of it.

-- +goose Up
ALTER TABLE ai_settings
    -- What it may do besides answering whoever runs the servers: help at the support desk, read each new
    -- ticket by itself, and find names for a domain in the shop.
    ADD COLUMN at_desk boolean NOT NULL DEFAULT false,
    ADD COLUMN first_look boolean NOT NULL DEFAULT false,
    ADD COLUMN shop_names boolean NOT NULL DEFAULT false,
    -- What of the month's budget is for what runs without a click of the staff.
    ADD COLUMN own_share bigint NOT NULL DEFAULT 3000000 CHECK (own_share >= 0),
    -- Who said that there is a contract with this provider, and that the privacy notice names it. With
    -- another provider, nothing of customers goes out until somebody says so again.
    ADD COLUMN allowed_provider integer NOT NULL DEFAULT 0,
    ADD COLUMN allowed_base_url text NOT NULL DEFAULT '',
    ADD COLUMN allowed_at timestamptz,
    ADD COLUMN allowed_by text NOT NULL DEFAULT '';

ALTER TABLE ai_questions DROP CONSTRAINT ai_questions_kind_check;
ALTER TABLE ai_questions
    ADD CONSTRAINT ai_questions_kind_check CHECK (kind IN ('try', 'question', 'advice', 'draft', 'first_look', 'summary', 'help_page', 'names')),
    ADD COLUMN ticket_id uuid REFERENCES tickets ON DELETE SET NULL,
    -- Nobody of the staff clicked.
    ADD COLUMN by_itself boolean NOT NULL DEFAULT false,
    -- Its ticket was deleted, and with it all words.
    ADD COLUMN forgotten boolean NOT NULL DEFAULT false;
CREATE INDEX ai_questions_ticket ON ai_questions (ticket_id) WHERE ticket_id IS NOT NULL;

-- What was sent about a ticket goes with it, whichever way that goes. What it cost stays.
-- +goose StatementBegin
CREATE FUNCTION ai_forgets_ticket() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE ai_questions SET ticket_id = NULL, about = '', exchange = '[]', forgotten = true WHERE ticket_id = OLD.id;
    RETURN OLD;
END $$;
-- +goose StatementEnd
CREATE TRIGGER ai_forgets_ticket BEFORE DELETE ON tickets FOR EACH ROW EXECUTE FUNCTION ai_forgets_ticket();

-- A look at one project only. It stays when the project is gone, so that it never becomes a look at all.
ALTER TABLE customer_looks ADD COLUMN project_id uuid;

-- +goose Down
ALTER TABLE customer_looks DROP COLUMN project_id;
DROP TRIGGER ai_forgets_ticket ON tickets;
DROP FUNCTION ai_forgets_ticket();
DELETE FROM ai_questions WHERE kind NOT IN ('try', 'question', 'advice');
ALTER TABLE ai_questions DROP CONSTRAINT ai_questions_kind_check, DROP COLUMN ticket_id, DROP COLUMN by_itself, DROP COLUMN forgotten;
ALTER TABLE ai_questions ADD CONSTRAINT ai_questions_kind_check CHECK (kind IN ('try', 'question', 'advice'));
ALTER TABLE ai_settings DROP COLUMN at_desk, DROP COLUMN first_look, DROP COLUMN shop_names, DROP COLUMN own_share,
    DROP COLUMN allowed_provider, DROP COLUMN allowed_base_url, DROP COLUMN allowed_at, DROP COLUMN allowed_by;
