-- SPDX-License-Identifier: AGPL-3.0-only

-- What those who look after a customer should know before they write or call (ADR-0083).

-- +goose Up

CREATE TABLE customer_notes (
    customer_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    -- Whose note it is: NULL for the host's staff, or the reseller whose people wrote it. Neither side
    -- reads that of the other.
    reseller_id uuid REFERENCES organizations ON DELETE CASCADE,
    body text NOT NULL CHECK (body <> ''),
    written_by uuid REFERENCES users ON DELETE SET NULL,
    written_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX customer_notes_side ON customer_notes (customer_id, reseller_id) NULLS NOT DISTINCT;
CREATE INDEX customer_notes_reseller ON customer_notes (reseller_id) WHERE reseller_id IS NOT NULL;
CREATE INDEX customer_notes_writer ON customer_notes (written_by) WHERE written_by IS NOT NULL;

-- +goose Down

DROP TABLE customer_notes;
