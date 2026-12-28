-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up

-- Where a site's files are, in the project's home, such as public_html (ADR-0060, decision 5).
-- Empty for sites/NAME/public.
ALTER TABLE sites ADD COLUMN folder text NOT NULL DEFAULT ''
    CHECK (folder ~ '^([A-Za-z0-9_][A-Za-z0-9._@+-]*(/[A-Za-z0-9_][A-Za-z0-9._@+-]*)*)?$' AND length(folder) <= 200);

-- Where the home was on the server that the project comes from, such as /home2/anna. Its
-- programs find the home there, too (decision 7). Empty for nowhere else.
ALTER TABLE hosting_accounts ADD COLUMN old_home text NOT NULL DEFAULT ''
    CHECK (old_home ~ '^(/home[0-9]{0,2}/[a-z][a-z0-9_-]{0,31})?$');

-- +goose Down
ALTER TABLE hosting_accounts DROP COLUMN old_home;
ALTER TABLE sites DROP COLUMN folder;
