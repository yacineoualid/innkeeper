#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Release notes from Conventional Commits (ADR-0015):
#
#   packaging/release/notes.sh [--unsigned] TAG [REF]
#
# prints Markdown notes for the release TAG, built from the commit REF (TAG by
# default; a dry run passes HEAD for a tag that does not exist yet): how to
# install the release, the commits since the previous one, grouped by type, and
# how to check it. Until 1.0 they begin with what "alpha" means, or "beta" from
# 0.3.0 on (ADR-0058). A stable release counts from the previous stable tag, a
# pre-release from the previous tag of any kind. --unsigned says that the release
# has no signature, as while the repository is private.

set -euo pipefail

repo=${GITHUB_REPOSITORY:-yacineoualid/innkeeper}
signed=true
if [[ ${1:-} == --unsigned ]]; then
	signed=false
	shift
fi
if (($# < 1 || $# > 2)); then
	echo "usage: notes.sh [--unsigned] TAG [REF]" >&2
	exit 2
fi
tag=$1
ref=${2:-$1}
version=${tag#v}
git rev-parse --verify --quiet "$ref^{commit}" >/dev/null || {
	echo "notes.sh: $ref is not a commit" >&2
	exit 1
}

previous=$("$(dirname "${BASH_SOURCE[0]}")/previous.sh" "$tag" "$ref")
range=$ref
if [[ -n $previous ]]; then range="$previous..$ref"; fi

# Each commit as "hash US subject US body RS"; awk sorts them into sections.
changes=$(git log --no-merges --format='%h%x1f%s%x1f%b%x1e' "$range" | awk '
BEGIN {
	RS = "\036"; FS = "\037"
	split("security breaking feat fix perf docs other", order, " ")
	title["security"] = "Security fixes"
	title["breaking"] = "Breaking changes"
	title["feat"] = "Features"
	title["fix"] = "Fixes"
	title["perf"] = "Performance"
	title["docs"] = "Documentation"
	title["other"] = "Other changes"
}
{
	sub(/^\n+/, "", $1)
	if ($1 == "") next
	hash = $1; subject = $2; body = $3
	type = "other"; scope = ""; text = subject; breaking = 0
	if (match(subject, /^[a-z]+(\([^)]*\))?!?: /)) {
		head = substr(subject, 1, RLENGTH - 2)
		text = substr(subject, RLENGTH + 1)
		if (head ~ /!$/) { breaking = 1; head = substr(head, 1, length(head) - 1) }
		if (match(head, /\(.*\)$/)) {
			scope = substr(head, RSTART + 1, RLENGTH - 2)
			head = substr(head, 1, RSTART - 1)
		}
		if (head in title && head != "security" && head != "breaking" && head != "other") type = head
	}
	if (body ~ /(^|\n)BREAKING[ -]CHANGE: /) breaking = 1
	if (breaking) type = "breaking"
	line = "- "
	if (scope != "") line = line "**" scope "**: "
	line = line toupper(substr(text, 1, 1)) substr(text, 2) " (" hash ")"
	lines[type] = lines[type] line "\n"
	count++
	# A line for those who run a server (describe/main.go).
	n = split(body, text_lines, "\n")
	for (i = 1; i <= n; i++) {
		if (match(text_lines[i], /^Security: *[^ ]/)) {
			text = substr(text_lines[i], RLENGTH)
			# It goes on until an empty line, or another line of that kind.
			while (i < n && text_lines[i + 1] !~ /^[ \t]*$/ && text_lines[i + 1] !~ /^[A-Za-z][A-Za-z-]*: /) text = text " " text_lines[++i]
			lines["security"] = lines["security"] "- " toupper(substr(text, 1, 1)) substr(text, 2) " (" hash ")\n"
		}
	}
}
END {
	for (i = 1; i <= 7; i++) {
		t = order[i]
		if (t in lines) printf "### %s\n\n%s\n", title[t], lines[t]
	}
	if (count == 0) print "No changes.\n"
}')

commit=$(git rev-parse "$ref^{commit}")
identity="https://github.com/$repo/.github/workflows/release.yml@refs/tags/$tag"

docs=https://github.com/$repo/blob/$tag/docs
case $version in
0.[12].* | 0.*-alpha.*) what="an alpha**: for your own sites and apps" ;;
0.*) what="a beta**: for your own sites and apps, and those of your customers" ;;
*) what="" ;;
esac
if [[ -n $what ]]; then
	cat <<EOF
**Innkeeper is $what, on one server, with backups somewhere else. Read [what that means and what is missing]($docs/alpha.md).

EOF
fi
cat <<EOF
## Install

On a fresh Ubuntu 24.04 or AlmaLinux 9 server:

\`\`\`bash
curl -fsSLO https://github.com/$repo/releases/download/$tag/install.sh
sudo bash install.sh --version $tag
\`\`\`

[Your first server]($docs/admin/first-server.md) goes from there to your first apps. The [installation guide]($docs/admin/installation.md) explains the options.

To upgrade, run the same commands on the main server first, then on the other servers.

EOF
if [[ -n $previous ]]; then
	printf '## Changes since %s\n\n%s\n\n' "$previous" "$changes"
else
	# All there is so far: hundreds of commits, for those who want them.
	printf '## Changes\n\nThis is the first release.\n\n<details>\n<summary>All commits</summary>\n\n%s\n\n</details>\n\n' "$changes"
fi
cat <<EOF
## Check this release

Built from commit \`$commit\`. \`innkeeper-$version.spdx.json\` lists the dependencies.

EOF
if $signed; then
	cat <<EOF
\`SHA256SUMS\` is signed by this repository's release workflow. With cosign 3 or later, in a folder with the release files:

\`\`\`bash
cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \\
  --certificate-identity $identity \\
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c SHA256SUMS
\`\`\`
EOF
else
	cat <<EOF
This release is not signed: the repository was private when it was published (ADR-0015). Check the files against \`SHA256SUMS\`:

\`\`\`bash
sha256sum --ignore-missing -c SHA256SUMS
\`\`\`
EOF
fi
