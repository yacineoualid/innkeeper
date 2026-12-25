#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# The release before one (ADR-0015):
#
#   packaging/release/previous.sh TAG [REF]
#
# prints the tag from which the changes of TAG count, or nothing for the first
# release. It is the highest version below TAG's among the tags that REF (TAG
# by default) contains: of any kind for a pre-release, and stable for a stable
# release.

set -euo pipefail

if (($# < 1 || $# > 2)); then
	echo "usage: previous.sh TAG [REF]" >&2
	exit 2
fi
version=${1#v}
ref=${2:-$1}

# version_lt A B: whether version A comes before B. A pre-release comes
# before its release: sort -V puts "~" before everything.
version_lt() {
	local a=${1/-/\~} b=${2/-/\~}
	[[ $a != "$b" && $(printf '%s\n%s\n' "$a" "$b" | sort -V | head -n 1) == "$a" ]]
}

previous=""
while read -r other; do
	[[ $other =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || continue
	if [[ $version != *-* && $other == *-* ]]; then continue; fi
	version_lt "${other#v}" "$version" || continue
	if [[ -z $previous ]] || version_lt "${previous#v}" "${other#v}"; then previous=$other; fi
done < <(git tag --merged "$ref" --list 'v[0-9]*')
if [[ -n $previous ]]; then printf '%s\n' "$previous"; fi
