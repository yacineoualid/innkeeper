-- SPDX-License-Identifier: AGPL-3.0-only
-- What goes out (ADR-0038, decisions 10 to 13).

-- +goose Up
-- As many as each sender had so far.
INSERT INTO plan_limits (plan_id, kind, most) SELECT id, 'mail_recipients', 500 FROM plans;

ALTER TABLE project_samples ADD COLUMN recipients_refused bigint NOT NULL DEFAULT 0;
DROP INDEX project_samples_harm;
CREATE INDEX project_samples_harm ON project_samples (at)
    WHERE minutes = 1 AND (programs_ended > 0 OR visitors_refused > 0 OR connections_refused > 0 OR recipients_refused > 0);

-- Stops of senders that somebody ended. The stops themselves are the servers', which
-- report them.
CREATE TABLE mail_let_go (
    stop_id uuid PRIMARY KEY,
    node_id uuid NOT NULL REFERENCES nodes ON DELETE CASCADE,
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    -- The mailbox's address, or the project's name.
    sender text NOT NULL,
    send_held boolean NOT NULL,
    by_staff boolean NOT NULL,
    let_go_by uuid REFERENCES users ON DELETE SET NULL,
    at timestamptz NOT NULL
);
CREATE INDEX mail_let_go_node ON mail_let_go (node_id, at);

ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check
    CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project', 'limit', 'dnssec', 'mail'));
ALTER TABLE notice_choices DROP CONSTRAINT notice_choices_kind_check;
ALTER TABLE notice_choices ADD CONSTRAINT notice_choices_kind_check
    CHECK (kind IN ('sites', 'space', 'limits', 'backups', 'servers', 'updates', 'mail'));

-- +goose Down
DELETE FROM notice_choices WHERE kind = 'mail';
ALTER TABLE notice_choices DROP CONSTRAINT notice_choices_kind_check;
ALTER TABLE notice_choices ADD CONSTRAINT notice_choices_kind_check CHECK (kind IN ('sites', 'space', 'limits', 'backups', 'servers', 'updates'));
DELETE FROM alerts WHERE kind = 'mail';
ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check
    CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project', 'limit', 'dnssec'));
DROP TABLE mail_let_go;
DROP INDEX project_samples_harm;
ALTER TABLE project_samples DROP COLUMN recipients_refused;
CREATE INDEX project_samples_harm ON project_samples (at)
    WHERE minutes = 1 AND (programs_ended > 0 OR visitors_refused > 0 OR connections_refused > 0);
DELETE FROM plan_limits WHERE kind = 'mail_recipients';
DELETE FROM project_limits WHERE kind = 'mail_recipients';
