-- SPDX-License-Identifier: AGPL-3.0-only
-- Orders that somebody of the staff looks at first (ADR-0052, decisions 1 to 8).

-- +goose Up
ALTER TABLE shop_settings
    -- signs: orders with something strange about them wait. all: every first order does. none.
    ADD COLUMN looks text NOT NULL DEFAULT 'signs' CHECK (looks IN ('signs', 'all', 'none'));

ALTER TABLE orders
    DROP CONSTRAINT orders_state_check, DROP CONSTRAINT orders_check2,
    -- review: it is paid, or on its way, and somebody of the staff has to say yes. refused: they
    -- said no, or nobody said anything, and the money goes back.
    ADD CONSTRAINT orders_state_check CHECK (state IN ('open', 'moving', 'review', 'waiting', 'accepted', 'lapsed', 'dropped', 'odd', 'refused')),
    ADD CONSTRAINT orders_ended_check CHECK ((state IN ('lapsed', 'dropped', 'odd', 'refused')) = (ended_at IS NOT NULL)),
    -- The service's name for the money, by which it is found on the statement, and for the card.
    ADD COLUMN charge_id text,
    ADD COLUMN card_id text NOT NULL DEFAULT '',
    -- What is strange about it, for the staff, and since when it waits for them.
    ADD COLUMN signs text[] NOT NULL DEFAULT '{}',
    ADD COLUMN review_since timestamptz,
    ADD COLUMN reminded_at timestamptz,
    -- Who said yes or no. NULL also if nobody did.
    ADD COLUMN decided_by uuid REFERENCES users ON DELETE SET NULL,
    -- How many tries to pay were refused.
    ADD COLUMN refusals integer NOT NULL DEFAULT 0,
    -- due: the money of a refused order still has to go back. done: it is on its way. failed:
    -- the service did not do it, and somebody has to look.
    ADD COLUMN money_back text NOT NULL DEFAULT '' CHECK (money_back IN ('', 'due', 'done', 'failed')),
    ADD COLUMN money_problem text NOT NULL DEFAULT '',
    ADD CONSTRAINT orders_review_check CHECK (state <> 'review' OR review_since IS NOT NULL),
    ADD CONSTRAINT orders_refused_money_check CHECK (money_back = '' OR state = 'refused');
CREATE INDEX orders_review ON orders (review_since) WHERE state = 'review';
CREATE INDEX orders_charge ON orders (service_id, charge_id) WHERE charge_id IS NOT NULL;
CREATE INDEX orders_card ON orders (card_id) WHERE card_id <> '';

-- Those from whom the host takes nothing.
CREATE TABLE unwelcome (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- email: an address. domain: all addresses at it. network: those who order from there. card.
    kind text NOT NULL CHECK (kind IN ('email', 'domain', 'network', 'card')),
    value text NOT NULL CHECK (value <> ''),
    reason text NOT NULL,
    -- The number of the order that was refused, if there was one.
    order_number text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    -- NULL for good.
    ends_at timestamptz,
    UNIQUE (kind, value)
);

-- +goose Down
DROP TABLE unwelcome;
DELETE FROM orders WHERE state IN ('review', 'refused');
DROP INDEX orders_card;
DROP INDEX orders_charge;
DROP INDEX orders_review;
ALTER TABLE orders DROP CONSTRAINT orders_refused_money_check, DROP CONSTRAINT orders_review_check, DROP CONSTRAINT orders_ended_check, DROP CONSTRAINT orders_state_check,
    DROP COLUMN money_problem, DROP COLUMN money_back, DROP COLUMN refusals, DROP COLUMN decided_by, DROP COLUMN reminded_at, DROP COLUMN review_since, DROP COLUMN signs, DROP COLUMN card_id, DROP COLUMN charge_id,
    ADD CONSTRAINT orders_state_check CHECK (state IN ('open', 'moving', 'waiting', 'accepted', 'lapsed', 'dropped', 'odd')),
    ADD CONSTRAINT orders_check2 CHECK ((state IN ('lapsed', 'dropped', 'odd')) = (ended_at IS NOT NULL));
ALTER TABLE shop_settings DROP COLUMN looks;
