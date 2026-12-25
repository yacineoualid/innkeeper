-- SPDX-License-Identifier: AGPL-3.0-only
-- What the edge answered to the visitors of each site (ADR-0029, decision 3), as
-- 00029 keeps what servers and projects do. A minute without visitors has no
-- row.

-- +goose Up

CREATE TABLE site_samples (
    site_id uuid NOT NULL REFERENCES sites ON DELETE CASCADE,
    minutes smallint NOT NULL,
    at timestamptz NOT NULL,
    seconds integer NOT NULL CHECK (seconds > 0),
    -- Answers by status: 2xx, 3xx, 4xx and 5xx.
    answered bigint NOT NULL,
    redirected bigint NOT NULL,
    refused bigint NOT NULL,
    failed bigint NOT NULL,
    -- Bytes.
    sent bigint NOT NULL,
    -- Answers that began within 50, 100, 250 and 500 ms, within 1, 2.5 and 5 s,
    -- and later.
    time1 bigint NOT NULL,
    time2 bigint NOT NULL,
    time3 bigint NOT NULL,
    time4 bigint NOT NULL,
    time5 bigint NOT NULL,
    time6 bigint NOT NULL,
    time7 bigint NOT NULL,
    time8 bigint NOT NULL,
    PRIMARY KEY (site_id, minutes, at)
);
CREATE INDEX site_samples_at ON site_samples USING brin (at);

-- +goose Down

DROP TABLE site_samples;
