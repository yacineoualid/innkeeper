-- SPDX-License-Identifier: AGPL-3.0-only
-- Who buys: what a customer's bills will say (ADR-0046, decisions 14 to 16).

-- +goose Up
CREATE TABLE buyers (
    customer_id uuid PRIMARY KEY REFERENCES organizations ON DELETE CASCADE,
    firm boolean NOT NULL,
    name text NOT NULL,
    address_lines text[] NOT NULL,
    postcode text NOT NULL,
    city text NOT NULL,
    region text NOT NULL,
    country text NOT NULL CHECK (country ~ '^[A-Z]{2}$'),
    -- Where bills go; empty for the customer's owners.
    email text NOT NULL,
    -- Of a firm; empty for none.
    tax_number text NOT NULL,
    -- What is known of the number. "asking" is as long as the tax office did not answer.
    -- "unasked" is one that Innkeeper has nobody to ask about.
    number_state text NOT NULL CHECK (number_state IN ('none', 'unasked', 'asking', 'good', 'bad', 'accepted')),
    -- When it was asked last, or accepted, and what the answer was.
    number_at timestamptz,
    number_name text NOT NULL DEFAULT '',
    number_address text NOT NULL DEFAULT '',
    number_proof text NOT NULL DEFAULT '',
    -- Who of the staff accepted it by hand, and why.
    accepted_by uuid REFERENCES users ON DELETE SET NULL,
    accepted_why text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CHECK ((number_state = 'none') = (tax_number = '')),
    CHECK (firm OR tax_number = '')
);

-- +goose Down
DROP TABLE buyers;
