-- SPDX-License-Identifier: AGPL-3.0-only
-- Failed sign-ins to mailboxes count for Guard (ADR-0037, decision 21).

-- +goose Up
ALTER TABLE sign_in_failures DROP CONSTRAINT sign_in_failures_service_check;
ALTER TABLE sign_in_failures ADD CONSTRAINT sign_in_failures_service_check CHECK (service IN ('ssh', 'panel', 'servers', 'mail'));

-- +goose Down
DELETE FROM sign_in_failures WHERE service = 'mail';
ALTER TABLE sign_in_failures DROP CONSTRAINT sign_in_failures_service_check;
ALTER TABLE sign_in_failures ADD CONSTRAINT sign_in_failures_service_check CHECK (service IN ('ssh', 'panel', 'servers'));
