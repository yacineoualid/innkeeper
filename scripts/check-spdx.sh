#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks that every source file starts with the right SPDX licence header
# (LICENSING.md): Apache-2.0 for api/, gen/, catalog/, examples/, integrations/ and web/packages/,
# AGPL-3.0-only for everything else.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

status=0
while IFS= read -r -d '' file; do
  case "$file" in
    *.gen.ts | internal/store/db/*) continue ;; # written by tools that cannot add headers
  esac
  case "$file" in
    api/* | gen/* | catalog/* | examples/* | integrations/* | web/packages/*) want="Apache-2.0" ;;
    *) want="AGPL-3.0-only" ;;
  esac
  if ! head -n 5 "$file" | grep -q "SPDX-License-Identifier: $want\b"; then
    echo "$file: missing 'SPDX-License-Identifier: $want' in the first lines"
    status=1
  fi
done < <(git ls-files -z --cached --others --exclude-standard -- \
  '*.go' '*.proto' '*.php' '*.tpl' '*.ts' '*.tsx' '*.js' '*.css' '*.sh' '*.service' 'Makefile' '*.yml' '*.yaml' \
  ':!:web/pnpm-lock.yaml' ':!:web/pnpm-workspace.yaml')

exit $status
