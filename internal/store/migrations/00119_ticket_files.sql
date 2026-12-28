-- SPDX-License-Identifier: AGPL-3.0-only
-- Files in tickets, and something secret (ADR-0054, decisions 5 and 19 to 22).

-- +goose Up
CREATE TABLE ticket_files (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    position bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    -- NULL until it is sent.
    message_id uuid REFERENCES ticket_messages ON DELETE CASCADE,
    -- Who sent it. NULL for one that came by email, and once the account is deleted.
    user_id uuid REFERENCES users ON DELETE SET NULL,
    name text NOT NULL,
    size bigint NOT NULL CHECK (size BETWEEN 0 AND 10485760),
    -- coming: a part of it is missing, or nobody has looked at it yet. waits: nobody has looked at it for viruses yet. clean: somebody has.
    -- unseen: there is nobody who looks. harmful and gone have no content any more.
    state text NOT NULL CHECK (state IN ('coming', 'waits', 'clean', 'unseen', 'harmful', 'gone')),
    virus text NOT NULL DEFAULT '',
    content bytea NOT NULL,
    -- Drawn anew, if it is a picture.
    picture bytea,
    picture_type text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);
-- Most files are small already in their own way.
ALTER TABLE ticket_files ALTER COLUMN content SET STORAGE EXTERNAL, ALTER COLUMN picture SET STORAGE EXTERNAL;
CREATE INDEX ticket_files_message ON ticket_files (message_id) WHERE message_id IS NOT NULL;
CREATE INDEX ticket_files_user ON ticket_files (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX ticket_files_waits ON ticket_files (position) WHERE state IN ('coming', 'waits');

ALTER TABLE ticket_messages
    -- Something secret that came with it, sealed. It is erased when the ticket is closed.
    ADD COLUMN secret_sealed bytea,
    ADD COLUMN had_secret boolean NOT NULL DEFAULT false;

-- However a ticket is closed, nothing secret stays.
-- +goose StatementBegin
CREATE FUNCTION tickets_forget_secrets() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE ticket_messages SET secret_sealed = NULL WHERE ticket_id = NEW.id AND secret_sealed IS NOT NULL;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER tickets_forget_secrets AFTER UPDATE OF state ON tickets FOR EACH ROW WHEN (NEW.state = 'closed') EXECUTE FUNCTION tickets_forget_secrets();

-- +goose Down
DROP TRIGGER tickets_forget_secrets ON tickets;
DROP FUNCTION tickets_forget_secrets;
ALTER TABLE ticket_messages DROP COLUMN secret_sealed, DROP COLUMN had_secret;
DROP TABLE ticket_files;
