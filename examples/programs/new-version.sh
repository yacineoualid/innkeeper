#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Puts a new version of an app online, as the last step of a build server: it runs the app's build
# command, such as "git pull && npm ci && npm run build", shows what that says, and fails if it
# fails. Innkeeper restarts the app only if all went well.
#
#   new-version.sh APP            its name
#
# INNKEEPER_URL  the panel's address, such as https://panel.example.com
# INNKEEPER_KEY  a key of a program for the one project, with Projects: See, and Apps: See and change
#
# It needs curl and jq. For container apps, POST /container-apps/{id}/update-images does the same.
set -euo pipefail
: "${INNKEEPER_URL:?}" "${INNKEEPER_KEY:?}"
app=${1:?new-version.sh APP}

answer=$(mktemp)
trap 'unlink "$answer"' EXIT

# call VERB PATH: if no answer comes, it asks again. The Idempotency-Key stays the same then, so that
# nothing is done twice.
call() {
	local status
	status=$(curl -sS --max-time 30 --retry 3 --retry-connrefused -o "$answer" -w '%{http_code}' -X "$1" "${INNKEEPER_URL%/}/api/v1$2" \
		-H @<(printf 'Authorization: Bearer %s\n' "$INNKEEPER_KEY") -H "Idempotency-Key: $RANDOM$RANDOM-$$-$SECONDS")
	if [[ $status != 200 ]]; then
		echo "$1 $2: $(jq -r '.message // "no answer that we know"' "$answer" 2>/dev/null || echo "$status")" >&2
		return 1
	fi
	cat "$answer"
}

project=$(call GET /projects | jq -r '.accounts[0].id // empty')
id=$(call GET "/projects/${project:?this program sees no project}/apps" | jq -r --arg app "$app" '.processes[] | select(.name == $app) | .id')
[[ -n $id ]] || {
	echo "there is no app $app" >&2
	exit 1
}
before=$(call GET "/apps/$id/build" | jq -r '.build.id // empty')
call POST "/apps/$id/build" >/dev/null
for _ in {1..600}; do
	sleep 2
	build=$(call GET "/apps/$id/build?lines=1000")
	state=$(jq -r '.build.state // empty' <<<"$build")
	if [[ $(jq -r '.build.id // empty' <<<"$build") == "$before" || -z $state || $state == PROCESS_RUN_STATE_RUNNING ]]; then continue; fi
	jq -r '.lines[].text' <<<"$build"
	if [[ $state == PROCESS_RUN_STATE_SUCCEEDED ]]; then
		echo "the new version is online"
		exit 0
	fi
	echo "the build failed: ${state#PROCESS_RUN_STATE_}" >&2
	exit 1
done
echo "the build takes longer than 20 minutes" >&2
exit 1
