-- SPDX-License-Identifier: AGPL-3.0-only
-- A way back in by email, for people who are not on the staff (ADR-0034).

-- +goose Up

-- Whether a customer's people can have a link sent by themselves. Otherwise its
-- owners do it for them, and the staff for its owners.
ALTER TABLE organizations ADD COLUMN email_recovery boolean NOT NULL DEFAULT true;

-- One that was sent by email never lets staff in.
ALTER TABLE recovery_tokens ADD COLUMN emailed boolean NOT NULL DEFAULT false;

-- Who asked for a link. The link itself is made when the email is sent, and is
-- in no job, as administrators can read those.
CREATE TABLE recovery_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    -- Who had it sent to them; NULL if somebody entered their address.
    asked_by uuid REFERENCES users ON DELETE CASCADE,
    created_at timestamptz NOT NULL
);
CREATE INDEX recovery_requests_user ON recovery_requests (user_id, created_at);
CREATE INDEX recovery_requests_asked_by ON recovery_requests (asked_by);

-- +goose Down

DROP TABLE recovery_requests;
DELETE FROM recovery_tokens WHERE emailed;
ALTER TABLE recovery_tokens DROP COLUMN emailed;
ALTER TABLE organizations DROP COLUMN email_recovery;
