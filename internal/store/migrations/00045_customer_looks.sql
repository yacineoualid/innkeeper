-- SPDX-License-Identifier: AGPL-3.0-only
-- Staff who look at the panel as a customer sees it (ADR-0034, decision 17).

-- +goose Up

CREATE TABLE customer_looks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    user_id uuid REFERENCES users ON DELETE SET NULL,
    -- Their name then, which the customer reads.
    user_name text NOT NULL,
    -- The browser that looks.
    session_id uuid NOT NULL,
    reason text NOT NULL,
    began_at timestamptz NOT NULL,
    -- When it ends by itself, and when somebody ended it.
    ends_at timestamptz NOT NULL,
    ended_at timestamptz
);
CREATE INDEX customer_looks_customer ON customer_looks (customer_id, began_at DESC);
CREATE INDEX customer_looks_user ON customer_looks (user_id);

-- +goose Down

DROP TABLE customer_looks;
