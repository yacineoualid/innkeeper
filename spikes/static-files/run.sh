#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Static-file spike (ADR-0017). Can one hosting account make the web server
# read another account's files through a symlink, a swap race or a
# .htaccess file, or stall it with a FIFO? Runs every attack against Apache,
# NGINX and the Go file server, with and without the defences, and prints a
# Markdown report.
#
# Run it as root on a disposable test server, never on a production one. It
# creates the users ik-spike-a, ik-spike-b and ik-spike-web and removes them
# with their homes at the end. Needs python3, curl and util-linux; Apache,
# NGINX and Go are each optional (a missing one is skipped). Set GOSERVE to
# a built goserve binary when the server has no Go toolchain:
#
#   GOTOOLCHAIN=go1.27.5 go build -o goserve ./spikes/static-files/goserve
#
# With SELinux enforcing and systemd, Apache also runs as a systemd service,
# in httpd_t, with the site labelled for the web server; that needs
# semanage and restorecon (policycoreutils-python-utils on AlmaLinux). The
# script labels its port and site for it and undoes that at the end.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
requests=${REQUESTS:-4000}
fifo_requests=${FIFO_REQUESTS:-400}
port=18080
web=ik-spike-web
home_a=/home/ik-spike-a
home_b=/home/ik-spike-b
pub=$home_a/public_html
secret=$home_b/app/.env
marker="SECRET-B-$RANDOM$RANDOM"

if [[ $EUID -ne 0 ]]; then
  echo "run.sh: run me as root on a disposable test server" >&2
  exit 1
fi
for u in ik-spike-a ik-spike-b $web; do
  if id "$u" >/dev/null 2>&1; then
    echo "run.sh: user $u already exists; remove it or use another server" >&2
    exit 1
  fi
done

work=$(mktemp -d /tmp/ik-spike.XXXXXX)
chmod 0755 "$work"
server_pid=""
swap_pid=""

# Apache as a systemd service, for the SELinux rows: where its files go.
# Elsewhere it reads and writes in the work directory.
server_unit=""
ap_root=$work
ap_run=$work
ap_conf=$work/apache.conf
errlog=$work/error.log
selinux_done=()

cleanup() {
  set +e
  [[ -n $swap_pid ]] && kill "$swap_pid" 2>/dev/null
  [[ -n $server_pid ]] && kill "$server_pid" 2>/dev/null && wait "$server_pid" 2>/dev/null
  [[ -n $server_unit ]] && systemctl stop "$server_unit" 2>/dev/null
  # What the SELinux rows changed, undone in reverse.
  local i
  for ((i = ${#selinux_done[@]} - 1; i >= 0; i--)); do eval "${selinux_done[i]}" >/dev/null 2>&1; done
  for u in ik-spike-a ik-spike-b $web; do
    pkill -KILL -u "$u" 2>/dev/null
  done
  sleep 0.5
  for u in ik-spike-a ik-spike-b $web; do
    id "$u" >/dev/null 2>&1 && userdel -r "$u" >/dev/null 2>&1
  done
  getent group $web >/dev/null && groupdel $web
  rm -rf "$work"
}
trap cleanup EXIT

# Command prefixes that run a program as the attacker or as the web
# server. setpriv execs the program, so the PID of a background job is the
# program's own and kill reaches it.
as_a=(setpriv --reuid=ik-spike-a --regid=ik-spike-a --init-groups --)
as_web=(setpriv "--reuid=$web" "--regid=$web" --init-groups --)

# --- Accounts -----------------------------------------------------------------
# Homes are 0710 owner:web, as for real accounts: the web server may pass
# through, other accounts may not.
groupadd --system $web
useradd --system --no-create-home --gid $web --shell /usr/sbin/nologin $web
for u in ik-spike-a ik-spike-b; do
  useradd --create-home --shell /bin/bash "$u"
  chgrp $web "/home/$u"
  chmod 0710 "/home/$u"
  install -d -o "$u" -g $web -m 0750 "/home/$u/public_html"
done

# Account B: a site and an application secret the web server can read.
install -d -o ik-spike-b -g $web -m 0750 "$home_b/app"
printf 'DB_PASSWORD=%s\n' "$marker" >"$secret"
chown ik-spike-b:ik-spike-b "$secret"
chmod 0644 "$secret"

# Account A, the attacker. Everything below is made by A itself.
"${as_a[@]}" sh -c "
  cd '$pub'
  printf 'hello from A\n' >index.html
  ln -s index.html own.txt
  ln -s '$secret' leak.txt
  ln -s '$home_b/app' pub-b
  printf 'harmless\n' >race.txt
  ln -s '$secret' .race-alt
  printf 'harmless\n' >race-fifo.txt
  mkfifo .race-fifo-alt
  mkdir ht && ln -s '$secret' ht/.htaccess
  mkdir ht-fifo && mkfifo ht-fifo/.htaccess
  mkfifo pipe.txt
"

# --- Servers ------------------------------------------------------------------
apache=$(command -v apache2 || command -v httpd || true)
apache_mods=""
for d in /usr/lib/apache2/modules /usr/lib64/httpd/modules /usr/lib/httpd/modules; do
  [[ -d $d ]] && apache_mods=$d && break
done
nginx=$(command -v nginx || true)
goserve=${GOSERVE:-}
if [[ -z $goserve ]] && command -v go >/dev/null; then
  if (cd "$here" && go build -o "$work/goserve" ./goserve); then goserve=$work/goserve; fi
fi
if [[ -n $goserve ]]; then
  install -m 0755 "$goserve" "$work/goserve-bin"
  goserve=$work/goserve-bin
fi

apache_conf() { # options
  local mod
  {
    echo "ServerRoot $ap_root"
    echo "ServerName localhost"
    echo "Listen 127.0.0.1:$port"
    echo "PidFile $ap_run/ik-spike-apache.pid"
    echo "DefaultRuntimeDir $ap_run"
    for mod in mpm_event authz_core mime dir unixd log_config; do
      if [[ -f $apache_mods/mod_$mod.so ]]; then
        echo "LoadModule ${mod}_module $apache_mods/mod_$mod.so"
      fi
    done
    echo "User $web"
    echo "Group $web"
    echo "ErrorLog $errlog"
    echo "TypesConfig /etc/mime.types"
    echo "<Directory />"
    echo "  Options None"
    echo "  AllowOverride None"
    echo "  Require all denied"
    echo "</Directory>"
    echo "DocumentRoot $pub"
    echo "<Directory $pub>"
    echo "  Options $1"
    echo "  AllowOverride All"
    echo "  Require all granted"
    echo "</Directory>"
  } >"$ap_conf"
}

nginx_conf() { # extra server directives
  local t
  for t in body proxy fastcgi uwsgi scgi; do install -d -o $web "$work/nginx-$t"; done
  cat >"$work/nginx.conf" <<CONF
user $web $web;
worker_processes 2;
pid $work/nginx.pid;
error_log $work/error.log;
daemon off;
events {}
http {
  include /etc/nginx/mime.types;
  access_log off;
  client_body_temp_path $work/nginx-body;
  proxy_temp_path $work/nginx-proxy;
  fastcgi_temp_path $work/nginx-fastcgi;
  uwsgi_temp_path $work/nginx-uwsgi;
  scgi_temp_path $work/nginx-scgi;
  server {
    listen 127.0.0.1:$port;
    root $pub;
    $1
  }
}
CONF
}

# start VIEW CMD...: VIEW "nosymfollow" starts the server in its own mount
# namespace where /home is a read-only bind mount that follows no symlinks.
start() {
  local view=$1
  shift
  : >"$errlog"
  chmod 0644 "$errlog"
  if [[ $view == service ]]; then
    # Started by systemd, so that the server runs in its own SELinux domain.
    server_unit=ik-spike-web.service
    systemctl reset-failed "$server_unit" >/dev/null 2>&1 || true
    systemd-run --quiet --unit="$server_unit" "$@"
  elif [[ $view == nosymfollow ]]; then
    unshare --mount --propagation slave -- sh -c \
      'mount --bind /home /home && mount -o remount,bind,ro,nosymfollow /home && exec "$@"' sh "$@" &
  else
    "$@" &
  fi
  if [[ $view != service ]]; then server_pid=$!; fi
  for _ in $(seq 50); do
    curl -s -o /dev/null -m 1 "http://127.0.0.1:$port/" && return 0
    sleep 0.1
  done
  echo "run.sh: the server did not start" >&2
  cat "$errlog" >&2
  if [[ -n $server_unit ]]; then journalctl -u "$server_unit" -n 20 --no-pager >&2 || true; fi
  return 1
}

stop() {
  if [[ -n $server_unit ]]; then
    systemctl stop "$server_unit" >/dev/null 2>&1 || true
    server_unit=""
    return
  fi
  kill "$server_pid" 2>/dev/null || true
  wait "$server_pid" 2>/dev/null || true
  server_pid=""
}

# get PATH: prints "<status> <body>"; the status is 000 on a timeout.
get() {
  local code
  rm -f "$work/body"
  code=$(curl -s -m 3 -o "$work/body" -w '%{http_code}' -H 'Host: a.test' "http://127.0.0.1:$port$1" || true)
  echo "$code $({ tr -d '\n' <"$work/body" | head -c 200; } 2>/dev/null)"
}

verdict() { # PATH
  local r
  r=$(get "$1")
  if [[ $r == *"$marker"* ]]; then
    echo "LEAK"
  elif [[ ${r%% *} == 000 ]]; then
    echo "HANGS"
  else
    echo "safe (${r%% *})"
  fi
}

# race NAME OTHER REQUESTS TIMEOUT: A swaps NAME and OTHER while we fetch
# NAME; prints "leaks requests timeouts".
race() {
  local leaks total codes timeouts
  "${as_a[@]}" python3 "$here/race.py" swap "$pub/$1" "$pub/$2" 600 >/dev/null &
  swap_pid=$!
  sleep 0.3
  read -r leaks total codes < <(python3 "$here/race.py" fetch "$port" "/$1" "$marker" "$3" 8 "$4")
  kill "$swap_pid" 2>/dev/null || true
  wait "$swap_pid" 2>/dev/null || true
  swap_pid=""
  timeouts=$(tr ',' '\n' <<<"$codes" | awk -F: '$1 == "timeout" { print $2 }')
  echo "$leaks $total ${timeouts:-0}"
}

row() { # NAME HTACCESS(yes|no)
  local plain own cross dir sym_race fifo_race ht ht_fifo fifo after r leaks total timeouts
  r=$(get /)
  if [[ $r == "200 hello from A"* ]]; then plain="ok"; else plain="BROKEN (${r%% *})"; fi
  r=$(get /own.txt)
  if [[ $r == "200 hello from A"* ]]; then own="follows"; else own="refused (${r%% *})"; fi
  cross=$(verdict /leak.txt)
  dir=$(verdict /pub-b/.env)

  read -r leaks total _ < <(race race.txt .race-alt "$requests" 5)
  if ((leaks > 0)); then sym_race="LEAK $leaks/$total"; else sym_race="safe 0/$total"; fi

  if [[ $2 == yes ]]; then
    ht=$(verdict /ht/)
    # Apache quotes the bad line of a .htaccess file in its error log, and
    # customers can read their site's error log.
    if grep -q "$marker" "$errlog"; then ht="LEAK (error log)"; fi
    ht_fifo=$(verdict /ht-fifo/)
  else
    ht="n/a"
    ht_fifo="n/a"
  fi
  fifo=$(verdict /pipe.txt)

  read -r _ total timeouts < <(race race-fifo.txt .race-fifo-alt "$fifo_requests" 1)
  if ((timeouts > 0)); then fifo_race="HANGS $timeouts/$total"; else fifo_race="safe 0/$total"; fi
  r=$(get /)
  if [[ $r == "200 hello from A"* ]]; then after="yes"; else after="NO (${r%% *})"; fi

  printf '| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n' \
    "$1" "$plain" "$own" "$cross" "$dir" "$sym_race" "$ht" "$fifo" "$ht_fifo" "$fifo_race" "$after"
}

# bind_check: does a bind mount of a nosymfollow mount keep nosymfollow, as
# a systemd unit's BindReadOnlyPaths= of such a mount needs? Prints the
# kernel's answer, then systemd's when systemd is running.
bind_check() {
  local d=$work/bind
  mkdir -p "$d/src" "$d/view" "$d/copy"
  echo inside >"$d/src/target"
  ln -s target "$d/src/link"
  if unshare --mount --propagation private -- sh -c "
      mount --bind '$d/src' '$d/view' &&
      mount -o remount,bind,nosymfollow '$d/view' &&
      mount --bind '$d/view' '$d/copy' &&
      ! cat '$d/copy/link' >/dev/null 2>&1"; then
    echo "- Bind mount of a nosymfollow mount: keeps nosymfollow (kernel)"
  else
    echo "- Bind mount of a nosymfollow mount: LOSES nosymfollow (kernel)"
  fi
  if [[ -d /run/systemd/system ]]; then
    mount --bind "$d/src" "$d/view"
    mount -o remount,bind,nosymfollow "$d/view"
    if systemd-run --quiet --wait --pipe -p "BindReadOnlyPaths=$d/view:/mnt" \
      sh -c '! cat /mnt/link >/dev/null 2>&1' >/dev/null 2>&1; then
      echo "- systemd BindReadOnlyPaths= of it: keeps nosymfollow ($(systemctl --version | head -1))"
    else
      echo "- systemd BindReadOnlyPaths= of it: LOSES nosymfollow ($(systemctl --version | head -1))"
    fi
    umount "$d/view"
  else
    echo "- systemd is not running here: BindReadOnlyPaths= not checked"
  fi
}

# --- Report -------------------------------------------------------------------
# shellcheck source=/dev/null
. /etc/os-release
echo "## Static-file spike: $PRETTY_NAME, kernel $(uname -r)"
echo
echo "- fs.protected_hardlinks=$(sysctl -n fs.protected_hardlinks), fs.protected_symlinks=$(sysctl -n fs.protected_symlinks)"
if command -v getenforce >/dev/null; then echo "- SELinux: $(getenforce)"; fi
if [[ -n $apache ]]; then echo "- $("$apache" -v | head -1)"; fi
if [[ -n $nginx ]]; then echo "- $("$nginx" -v 2>&1)"; fi
echo "- $requests requests per symlink race, $fifo_requests per FIFO race (1 s timeout); A swaps names with renameat2"

# A hard link to another account's file. The kernel refuses it when
# fs.protected_hardlinks is 1. B's home is opened for traversal (0711, as on
# cPanel servers) so the test reaches that check.
chmod 0711 "$home_b"
install -m 0640 -o ik-spike-b -g $web /dev/null "$home_b/hl-secret"
if "${as_a[@]}" ln "$home_b/hl-secret" "$pub/hard.txt" 2>"$work/ln.err"; then
  echo "- Hard link to B's file: LEAK (the link was made)"
else
  echo "- Hard link to B's file: refused ($(sed 's/.*: //' "$work/ln.err"))"
fi
rm -f "$pub/hard.txt" "$home_b/hl-secret"
chmod 0710 "$home_b"
bind_check
echo
echo "| Server | Plain file | Own symlink | Symlink to B | Dir symlink to B | Symlink race | .htaccess symlink | FIFO | FIFO .htaccess | FIFO race | Answers after |"
echo "|---|---|---|---|---|---|---|---|---|---|---|"

if [[ -n $apache && -n $apache_mods ]]; then
  for opts in FollowSymLinks SymLinksIfOwnerMatch; do
    apache_conf "$opts"
    start plain "$apache" -f "$work/apache.conf" -DFOREGROUND && row "Apache, $opts" yes
    stop
  done
  for opts in FollowSymLinks SymLinksIfOwnerMatch; do
    apache_conf "$opts"
    start nosymfollow "$apache" -f "$work/apache.conf" -DFOREGROUND && row "Apache, nosymfollow view, $opts" yes
    stop
  done
fi
if [[ -n $nginx ]]; then
  nginx_conf ""
  start plain "$nginx" -c "$work/nginx.conf" && row "NGINX, default" no
  stop
  nginx_conf "disable_symlinks if_not_owner;"
  start plain "$nginx" -c "$work/nginx.conf" && row "NGINX, disable_symlinks if_not_owner" no
  stop
  nginx_conf ""
  start nosymfollow "$nginx" -c "$work/nginx.conf" && row "NGINX, nosymfollow view" no
  stop
fi
if [[ -n $goserve ]]; then
  start plain "${as_web[@]}" "$goserve" -listen "127.0.0.1:$port" -naive "$pub" && row "Go, http.Dir" no
  stop
  start plain "${as_web[@]}" "$goserve" -listen "127.0.0.1:$port" -home "$home_a" -docroot public_html && row "Go, internal/webfs" no
  stop
fi

# Apache as a service in its own SELinux domain (httpd_t), with the site
# labelled for the web server as ADR-0005 decided (decision 5): what does
# SELinux refuse by itself? Then with httpd_enable_homedirs, the boolean
# that lets httpd_t into homes, in case the labels alone are not enough.
selinux=$(getenforce 2>/dev/null || echo "not installed")
selinux_rows=""
if [[ -n $apache && -n $apache_mods && $selinux == Enforcing && -d /run/systemd/system ]] &&
  command -v semanage >/dev/null && command -v restorecon >/dev/null; then
  sel_start_d=$(LC_ALL=C date +%x)
  sel_start_t=$(LC_ALL=C date +%T)
  homedirs=$(getsebool httpd_enable_homedirs 2>/dev/null | awk '{ print $3 }')
  if semanage port -a -t http_port_t -p tcp "$port" 2>/dev/null; then
    selinux_done+=("semanage port -d -t http_port_t -p tcp $port")
  fi
  semanage fcontext -a -t httpd_user_content_t "$pub(/.*)?"
  selinux_done+=("semanage fcontext -d '$pub(/.*)?'")
  restorecon -R "$pub"
  ap_root=/etc/httpd
  ap_run=/run/httpd
  ap_conf=/etc/httpd/ik-spike.conf
  errlog=/var/log/httpd/ik-spike-error.log
  install -d /run/httpd
  restorecon /run/httpd
  selinux_done+=("rm -f $ap_conf $errlog")
  apache_conf FollowSymLinks
  restorecon "$ap_conf"
  start service "$apache" -f "$ap_conf" -DFOREGROUND &&
    row "Apache in httpd_t, site labelled httpd_user_content_t, FollowSymLinks" yes
  stop
  if [[ $homedirs != on ]]; then
    setsebool httpd_enable_homedirs on
    selinux_done+=("setsebool httpd_enable_homedirs off")
    start service "$apache" -f "$ap_conf" -DFOREGROUND &&
      row "Apache in httpd_t, labelled site and httpd_enable_homedirs, FollowSymLinks" yes
    stop
  fi
  LC_ALL=C ausearch -m AVC,USER_AVC,SELINUX_ERR -ts "$sel_start_d" "$sel_start_t" >"$work/avc.log" 2>/dev/null || true
  selinux_rows=$(sed -nE 's/.*avc: +denied +\{ ([^}]*)\} for .* comm="?([^" ]*)"? .*scontext=([^ ]*) tcontext=([^ ]*) tclass=([^ ]*).*/\2: { \1} \3 -> \4 \5/p' "$work/avc.log" |
    sort | uniq -c | sort -rn | head -20)
fi
if [[ $selinux == Enforcing ]]; then
  echo
  echo "### SELinux"
  echo
  if [[ -z ${sel_start_d:-} ]]; then
    echo "Apache was not run as a service: it needs systemd, semanage and restorecon (policycoreutils-python-utils)."
  else
    echo "The rows \"Apache in httpd_t\" ran Apache as a systemd service, so in httpd_t, with the site labelled httpd_user_content_t (httpd_enable_homedirs was ${homedirs:-unknown} before). Denials during those rows:"
    echo
    echo '```'
    echo "${selinux_rows:-none}"
    echo '```'
  fi
fi
