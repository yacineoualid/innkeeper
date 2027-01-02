# shellcheck shell=bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Says what was changed in the copy in WP_COPY since it was made from the
# WordPress in WP_ROOT, and what that has got meanwhile, as JSON after a line
# with WP_MARK (ADR-0087, decisions 11 to 13). The agent runs it as the project,
# in its cage, after wordpress-common.sh. It changes nothing.

compare() {
	[[ -f $(dirname -- "$WP_COPY")/.innkeeper-copy/made ]] || fail "The copy is not finished, or what was noted when it was made is gone."
	IK_OUT=$out changes compare "$WP_COPY"
}

out=$(mktemp)
# In a shell of its own, which may end anywhere. What it prints is for nobody, but
# for the last line of what went wrong.
if why=$( (compare) 2>&1 >/dev/null); then
	echo "$WP_MARK"
	cat -- "$out"
else
	why=${why##*$'\n'}
	echo "$WP_MARK"
	WHY=${why#Error: } php -r 'echo json_encode( array( "error" => (string) getenv( "WHY" ) ), JSON_INVALID_UTF8_SUBSTITUTE );'
fi
