# shellcheck shell=bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# For process.sh and container.sh, which source it: another account takes an
# app's port as the app crashes, again and again (ADR-0025, decision 3). It
# uses their ok, fail, expect, get and $here.

# squat_port UNIT PORT URL PAGE OTHER OTHER_UID: twelve processes of OTHER
# take PORT whenever it is free, after UNIT is killed. URL, through the
# edge, must never lead to them, and answer PAGE again. The agent looks
# every 30 seconds.
squat_port() {
	local unit=$1 port=$2 url=$3 page=$4 other=$5 ouid=$6
	local squat=ik-check-squat-$other.service state=/run/ik-server-checks took='' answer code codes='' start back=''
	mkdir -p "$state"
	# shellcheck disable=SC2154 # the script that sources this sets it
	install -m 0755 "$here/squat.py" "$state/squat.py"
	systemctl stop "$squat" 2>/dev/null || true
	systemctl reset-failed "$squat" 2>/dev/null || true
	systemd-run --quiet --unit="$squat" --slice="user-$ouid.slice" --uid="$ouid" --gid="$ouid" \
		/usr/bin/python3 -I "$state/squat.py" "$port" 150
	sleep 1
	# It may complain that the other processes went with the first one.
	systemctl kill --signal=KILL "$unit" 2>/dev/null || true
	start=$SECONDS
	while ((SECONDS - start < 100)); do
		if [[ -z $took ]] && [[ $(curl -s --noproxy '*' --max-time 2 "http://127.0.0.1:$port/" || true) == SQUATTER ]]; then
			took=$((SECONDS - start))
		fi
		answer=$(get "$url")
		code=${answer##*$'\n'}
		[[ " $codes " == *" $code "* ]] || codes+=" $code"
		if [[ $answer == *SQUATTER* ]]; then
			fail "the edge sent a visitor to $other's process"
			break
		fi
		if [[ $answer == "$page"* ]]; then
			back=$((SECONDS - start))
			if [[ -n $took ]]; then break; fi
		fi
		sleep 0.5
	done
	if [[ -n $took ]]; then
		ok "control: $other's process took port $port"
	else
		fail "control: $other never took port $port, so the attack proves nothing"
	fi
	if [[ -n $back ]]; then
		ok "the app has its port back after $back s; the edge answered$codes meanwhile, never as $other"
	else
		fail "the app did not get its port back within 100 s (the edge answered$codes): $(systemctl show -P ActiveState "$unit")"
	fi
	sleep 3
	expect "$other's service goes on" "$(systemctl is-active "$squat" || true)" active
	expect "$other is not paused" "$(cat "/sys/fs/cgroup/user.slice/user-$ouid.slice/cgroup.freeze" 2>&1)" 0
	expect "timers left to let it go on" "$(systemctl list-timers --all --no-legend 'innkeeper-thaw-*' | wc -l)" 0
	expect "the app keeps its port" "$(get "$url" | head -n 1)" "$page"
	systemctl stop "$squat" 2>/dev/null || true
	systemctl reset-failed "$squat" 2>/dev/null || true
}
