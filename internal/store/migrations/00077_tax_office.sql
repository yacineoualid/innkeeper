-- SPDX-License-Identifier: AGPL-3.0-only
-- What the tax office wants to know, and emails about bills and taxes (ADR-0047,
-- decisions 19 to 21).

-- +goose Up
-- The year for which the staff were told that the limit of sales to consumers in other
-- countries of the EU is near; 0 for none.
ALTER TABLE seller_taxes ADD COLUMN limit_told integer NOT NULL DEFAULT 0;

ALTER TABLE notice_choices DROP CONSTRAINT notice_choices_kind_check;
ALTER TABLE notice_choices ADD CONSTRAINT notice_choices_kind_check
    CHECK (kind IN ('sites', 'space', 'limits', 'mail', 'backups', 'servers', 'updates', 'billing'));

CREATE INDEX invoices_issued_on ON invoices (issued_on) WHERE issued_on IS NOT NULL;

-- +goose Down
DROP INDEX invoices_issued_on;
DELETE FROM notice_choices WHERE kind = 'billing';
ALTER TABLE notice_choices DROP CONSTRAINT notice_choices_kind_check;
ALTER TABLE notice_choices ADD CONSTRAINT notice_choices_kind_check
    CHECK (kind IN ('sites', 'space', 'limits', 'mail', 'backups', 'servers', 'updates'));
ALTER TABLE seller_taxes DROP COLUMN limit_told;
