-- SPDX-License-Identifier: AGPL-3.0-only
-- What projects reached of their limits, and what they sent (ADR-0035,
-- decisions 16 and 19).

-- +goose Up
ALTER TABLE project_samples
    -- Milliseconds in which a project had used up its share of the processor.
    ADD COLUMN slowed bigint NOT NULL DEFAULT 0,
    -- Programs that were ended for want of memory, and that could not start.
    ADD COLUMN programs_ended integer NOT NULL DEFAULT 0,
    ADD COLUMN programs_refused integer NOT NULL DEFAULT 0,
    -- Visitors who read that a site is busy.
    ADD COLUMN visitors_refused bigint NOT NULL DEFAULT 0,
    -- Milliseconds in which all connections to a database server were in use.
    ADD COLUMN connections_full bigint NOT NULL DEFAULT 0,
    -- Connections that were refused or closed, as there were too many.
    ADD COLUMN connections_refused bigint NOT NULL DEFAULT 0,
    -- Bytes that its programs sent to other machines.
    ADD COLUMN network_sent bigint NOT NULL DEFAULT 0;
-- The minutes in which a limit did harm. Alerts look for them all the time.
CREATE INDEX project_samples_harm ON project_samples (at)
    WHERE minutes = 1 AND (programs_ended > 0 OR visitors_refused > 0 OR connections_refused > 0);

ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project', 'limit'));
ALTER TABLE notice_choices DROP CONSTRAINT notice_choices_kind_check;
ALTER TABLE notice_choices ADD CONSTRAINT notice_choices_kind_check CHECK (kind IN ('sites', 'space', 'limits', 'backups', 'servers', 'updates'));

-- +goose Down
ALTER TABLE project_samples DROP COLUMN slowed, DROP COLUMN programs_ended, DROP COLUMN programs_refused,
    DROP COLUMN visitors_refused, DROP COLUMN connections_full, DROP COLUMN connections_refused, DROP COLUMN network_sent;
DELETE FROM alerts WHERE kind = 'limit';
DELETE FROM notice_choices WHERE kind = 'limits';
ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project'));
ALTER TABLE notice_choices DROP CONSTRAINT notice_choices_kind_check;
ALTER TABLE notice_choices ADD CONSTRAINT notice_choices_kind_check CHECK (kind IN ('sites', 'space', 'backups', 'servers', 'updates'));
