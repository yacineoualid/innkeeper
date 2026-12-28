#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Proves to a certificate authority that a domain is yours, with a DNS record at your host's
# Innkeeper. certbot calls it, for a certificate on a machine of your own:
#
#   certbot certonly --manual --preferred-challenges dns -d '*.example.com' \
#     --manual-auth-hook './certificate.sh add' --manual-cleanup-hook './certificate.sh remove'
#
# INNKEEPER_URL  the panel's address, such as https://panel.example.com
# INNKEEPER_KEY  a key of a program with Projects: See, and DNS: See and change. Let it be for the
#                one project that has the domain. Then it can do nothing else if it gets lost
#
# It needs curl and jq.
set -euo pipefail
: "${INNKEEPER_URL:?}" "${INNKEEPER_KEY:?}" "${CERTBOT_DOMAIN:?certbot sets it}" "${CERTBOT_VALIDATION:?certbot sets it}"

answer=$(mktemp)
trap 'unlink "$answer"' EXIT

# call VERB PATH [JSON]: the key goes to curl in a file that is none, so nobody sees it in the list
# of processes.
call() {
	local status
	status=$(curl -sS --max-time 30 --retry 3 -o "$answer" -w '%{http_code}' -X "$1" "${INNKEEPER_URL%/}/api/v1$2" \
		-H @<(printf 'Authorization: Bearer %s\n' "$INNKEEPER_KEY") ${3:+-H 'Content-Type: application/json' --data-binary "$3"})
	if [[ $status != 200 ]]; then
		echo "$1 $2: $(jq -r '.message // "no answer that we know"' "$answer" 2>/dev/null || echo "$status")" >&2
		return 1
	fi
	cat "$answer"
}

# The zone that has the domain: of example.com and www.example.com, the longer one.
zone=
projects=$(call GET /projects | jq -r '.accounts[].id')
for project in $projects; do
	while read -r id name; do
		if [[ .$CERTBOT_DOMAIN == *".$name" && ${#name} -gt ${#zone} ]]; then zone=$name zone_id=$id; fi
	done < <(call GET "/projects/$project/zones" | jq -r '.zones[] | "\(.id) \(.name)"')
done
[[ -n $zone ]] || {
	echo "this program sees no domain that has $CERTBOT_DOMAIN" >&2
	exit 1
}

# A whole name ends with a dot.
name=_acme-challenge.$CERTBOT_DOMAIN.
case ${1:-} in
add)
	record=$(jq -n --arg name "$name" --arg data "$CERTBOT_VALIDATION" '{record: {name: $name, type: "TXT", ttl: 60, data: $data}}')
	call POST "/zones/$zone_id/records" "$record" >/dev/null
	# The name servers have it a moment later.
	for _ in {1..30}; do
		[[ $(call GET "/zones/$zone_id" | jq -r .zone.state) == ZONE_STATE_READY ]] && exit 0
		sleep 2
	done
	echo "the name servers do not have it yet" >&2
	exit 1
	;;
remove)
	query=$(jq -rn --arg name "$name" --arg data "$CERTBOT_VALIDATION" '"name=\($name | @uri)&type=TXT&data=\($data | @uri)"')
	call DELETE "/zones/$zone_id/records?$query" >/dev/null
	;;
*)
	echo "certificate.sh add|remove" >&2
	exit 2
	;;
esac
