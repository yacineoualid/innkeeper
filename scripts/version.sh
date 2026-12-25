#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Prints the version of what is built from this checkout, from its git tags:
#
#   on a release's commit          0.1.0, or 0.2.0-rc.1
#   5 commits after 0.1.0          0.1.1-dev.5
#   5 commits after 0.2.0-rc.1     0.2.0-rc.1.dev.5
#   without a release before it    0.0.0-dev
#
# So a later commit has a higher version, for Semantic Versioning, apt and dnf
# alike, and its packages can be installed over a release's. What git describe
# prints, 0.1.0-5-gabcdef0, counts as older than 0.1.0. Changes that are not
# committed add ".dirty".
set -euo pipefail

described=$(git describe --tags --long --match 'v[0-9]*' --dirty 2>/dev/null) || described=""
if [[ ! $described =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?-([0-9]+)-g[0-9a-f]+(-dirty)?$ ]]; then
	echo 0.0.0-dev
	exit
fi
major=${BASH_REMATCH[1]} minor=${BASH_REMATCH[2]} patch=${BASH_REMATCH[3]}
pre=${BASH_REMATCH[4]} since=${BASH_REMATCH[5]} dirty=${BASH_REMATCH[6]}
if ((since == 0)) && [[ -z $dirty ]]; then
	echo "$major.$minor.$patch$pre"
elif [[ -n $pre ]]; then
	echo "$major.$minor.$patch$pre.dev.$since${dirty:+.dirty}"
else
	echo "$major.$minor.$((patch + 1))-dev.$since${dirty:+.dirty}"
fi
