#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Account isolation spike (ADR-0005). Do per-account cgroup limits keep a
# neighbour's PHP site fast while one account burns CPU, memory, processes
# or disk? Can an account see other accounts, or make a FIFO, from every
# kind of process it runs: PHP, an app, a cron job, a shell, SFTP and a
# rootless container? Do project quotas count container storage? Prints a
# Markdown report on standard output and progress on standard error.
#
# Run it as root on a disposable test server with systemd and cgroup v2,
# never on a production one:
#
#   spikes/isolation/run.sh deps          # install what it needs (apt or dnf)
#   spikes/isolation/run.sh >report.md    # run the spike
#
# It creates the users ik-spike-a and ik-spike-b (UIDs 199981 and 199982),
# slice drop-ins, transient units and loop-mounted test filesystems, and
# removes them all at the end. KEEP=1 keeps the work directory. It builds
# iktest with Go; on a server without Go, build it elsewhere and pass it in
# IKTEST:
#
#   GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 go build -o iktest ./spikes/isolation/iktest
#
# PROBE_SECONDS sets how long each latency probe runs (default 20). CPU_A
# sets account A's CPUQuota in percent (default 100, one CPU).
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
probe_s=${PROBE_SECONDS:-20}
cpu_a=${CPU_A:-100}
uid_a=199981
uid_b=199982
# Subordinate IDs for rootless containers, far above the account range: the
# distribution default (SUB_UID_MIN=100000) overlaps it.
sub_a=1000000000
sub_b=1000065536
home_a=/home/ik-spike-a
home_b=/home/ik-spike-b
slice_a=user-$uid_a.slice
slice_b=user-$uid_b.slice
free_slice=ikspikefree.slice
bin=/usr/local/lib/ik-spike
ik=$bin/iktest
marker=/tmp/ik-spike-host-marker
fpm_unit="ik-spike-fpm-b"
sock=/run/$fpm_unit/b.sock
# A's runtime directory, as pam_systemd makes it for a login. The cage shows
# it, and podman keeps its state there.
podrun=/run/user/$uid_a
pod_sock=$podrun/podman/podman.sock
img=localhost/ik-spike-iktest

say() { echo "run.sh: $*" >&2; }
die() {
  say "$*"
  exit 1
}

deps() {
  # shellcheck source=/dev/null
  . /etc/os-release
  case " $ID ${ID_LIKE:-} " in
  *" debian "* | *" ubuntu "*)
    apt-get update -q
    DEBIAN_FRONTEND=noninteractive apt-get install -yq bubblewrap php-fpm php-cli quota \
      xfsprogs e2fsprogs podman crun uidmap openssh-client openssh-sftp-server python3
    ;;
  *" rhel "* | *" fedora "* | *" centos "*)
    dnf module -y enable php:8.3 >/dev/null 2>&1 || true
    dnf install -y bubblewrap php-fpm php-cli php-process quota xfsprogs e2fsprogs podman crun \
      shadow-utils openssh-clients openssh-server python3 policycoreutils-python-utils audit
    ;;
  *) die "unknown system $ID: install the packages by hand" ;;
  esac
}

[[ $EUID -eq 0 ]] || die "run me as root on a disposable test server"
if [[ ${1:-} == deps ]]; then
  deps
  exit 0
fi
[[ -d /run/systemd/system ]] || die "systemd is not the init system here"
[[ -f /sys/fs/cgroup/cgroup.controllers ]] || die "the unified cgroup v2 hierarchy is not mounted"
for u in ik-spike-a ik-spike-b; do
  if id "$u" >/dev/null 2>&1; then die "user $u already exists; remove it or use another server"; fi
done
for n in $uid_a $uid_b; do
  if getent passwd "$n" >/dev/null || getent group "$n" >/dev/null; then die "ID $n is taken"; fi
done
command -v bwrap >/dev/null || die "bubblewrap is missing: run '$0 deps'"
fpm=""
for f in /usr/sbin/php-fpm /usr/sbin/php-fpm[0-9]*; do
  if [[ -x $f ]]; then
    fpm=$f
    break
  fi
done
[[ -n $fpm ]] || die "PHP-FPM is missing: run '$0 deps'"
sftp_server=""
for f in /usr/lib/openssh/sftp-server /usr/libexec/openssh/sftp-server /usr/lib/ssh/sftp-server; do
  if [[ -x $f ]]; then
    sftp_server=$f
    break
  fi
done
if (($(nproc) < 2)); then say "warning: one CPU; account A's CPU limit leaves nothing for B"; fi

work=$(mktemp -d /var/tmp/ik-spike.XXXXXX)
selinux_modules=()
units=()
mounts=()

cleanup() {
  set +e
  local u m
  for u in "${units[@]}"; do
    systemctl stop "$u" >/dev/null 2>&1
    systemctl reset-failed "$u" >/dev/null 2>&1
  done
  for u in ik-spike-a ik-spike-b; do pkill -KILL -u "$u" 2>/dev/null; done
  sleep 1
  for m in "${mounts[@]}"; do
    umount "$m" && rmdir "$m"
  done
  for u in ik-spike-a ik-spike-b; do
    if id "$u" >/dev/null 2>&1; then userdel -r "$u" >/dev/null 2>&1; fi
    if getent group "$u" >/dev/null; then groupdel "$u"; fi
  done
  sed -i '/^ik-spike-[ab]:/d' /etc/subuid /etc/subgid 2>/dev/null
  rm -rf "/etc/systemd/system/$slice_a.d" "/etc/systemd/system/$slice_b.d" /etc/ik-spike "$bin" "$marker" "$podrun"
  systemctl daemon-reload
  if command -v apparmor_parser >/dev/null; then
    for f in "$work"/aa-bwrap "$work"/aa-copy "$work"/aa-launcher; do
      if [[ -f $f ]]; then apparmor_parser -R "$f" >/dev/null 2>&1; fi
    done
  fi
  for m in "${selinux_modules[@]}"; do semodule -r "$m" >/dev/null 2>&1; done
  if [[ -n ${KEEP:-} ]]; then say "kept $work"; else rm -rf "$work"; fi
}
trap cleanup EXIT
trap 'exit 1' INT TERM

# pipe_run [systemd-run options] COMMAND...: systemd-run --wait --pipe, with
# the standard streams handed to systemd as files in $work, which PID 1 may
# use (see systemd_can_use_work); under SELinux it may not use our pipes.
# Standard input is the file in PIPE_IN, or /dev/null. Output and errors
# come back together, with the exit status.
pipe_run() {
  local out rc=0
  out=$(mktemp "$work/pipe.XXXXXX")
  systemd-run --quiet --wait --pipe --collect "$@" <"${PIPE_IN:-/dev/null}" >"$out" 2>&1 || rc=$?
  cat "$out"
  rm -f "$out"
  return "$rc"
}

# run_as USER SLICE [systemd-run options] COMMAND...: run COMMAND as USER in
# SLICE through systemd, wait for it, and pass its exit status and output on.
run_as() {
  local user=$1 slice=$2
  shift 2
  pipe_run --slice="$slice" -p "User=$user" -p "Group=$user" "${acct_ctx[@]}" "$@"
}

# sandbox HOME: sets sb to the systemd sandbox of an account's services
# (ADR-0005), without the mknod filter, NoNewPrivileges= and the capability
# bounding set, which the caller adds or leaves out. With User=, most of
# these options imply NoNewPrivileges=yes.
# ADR-0005, decision 4: under SELinux, account units get an explicit
# context, unconfined_service_t, so that they do not stay in systemd's own
# domain (init_t) or take the web server's (httpd_t for PHP-FPM).
acct_ctx=()
if [[ $(getenforce 2>/dev/null) == Enforcing ]]; then
  acct_ctx=(-p SELinuxContext=system_u:system_r:unconfined_service_t:s0)
fi
sandbox() {
  sb=("${acct_ctx[@]}" -p ProtectSystem=strict -p ProtectHome=tmpfs -p "BindPaths=$1" -p PrivateTmp=yes
    -p PrivateDevices=yes -p ProtectProc=invisible -p ProtectKernelTunables=yes
    -p ProtectKernelModules=yes -p ProtectControlGroups=yes -p LockPersonality=yes
    -p RestrictSUIDSGID=yes -p SystemCallArchitectures=native)
}
mknod_filter=(-p "SystemCallFilter=~mknod mknodat" -p SystemCallErrorNumber=EPERM)
sandbox "$home_a"
sb_base_a=("${sb[@]}")
sb_a=("${sb[@]}" "${mknod_filter[@]}" -p NoNewPrivileges=yes -p CapabilityBoundingSet=)
sandbox "$home_b"
sb_b=("${sb[@]}" "${mknod_filter[@]}" -p NoNewPrivileges=yes -p CapabilityBoundingSet=)

# --- Report header ------------------------------------------------------------
# shellcheck source=/dev/null
. /etc/os-release
sysval() { sysctl -n "$1" 2>/dev/null || echo "n/a"; }
selinux=$(getenforce 2>/dev/null || echo "not installed")
aa_userns=$(sysval kernel.apparmor_restrict_unprivileged_userns)
start_d=$(LC_ALL=C date +%x)
start_t=$(LC_ALL=C date +%T)

echo "## Account isolation spike: $PRETTY_NAME, kernel $(uname -r)"
echo
echo "- $(nproc) CPUs, $(awk '/MemTotal/ { printf "%.1f GiB", $2 / 1048576 }' /proc/meminfo) memory; $(systemctl --version | head -1)"
echo "- Controllers under user.slice: $(cat /sys/fs/cgroup/user.slice/cgroup.subtree_control 2>/dev/null || echo "n/a")"
echo "- $(bwrap --version); $("$fpm" -v | head -1 | cut -d' ' -f1-2)"
if command -v podman >/dev/null; then echo "- $(podman --version)"; fi
echo "- SELinux: $selinux; kernel.apparmor_restrict_unprivileged_userns=$aa_userns"
if ((${#acct_ctx[@]} > 0)); then
  echo "- Account units run in the SELinux context unconfined_service_t (ADR-0005, decision 4)"
  # Account units have NoNewPrivileges=yes, which the mknod filter implies
  # anyway, and a switch of domain under no_new_privs needs the policy's
  # nnp_transition permission. Try without, then with a one-rule module.
  nnp_probe() {
    systemd-run --quiet --wait --collect "${acct_ctx[@]}" -p NoNewPrivileges=yes -p User=nobody /bin/true >/dev/null 2>&1
  }
  if nnp_probe; then
    echo "  - with NoNewPrivileges=yes they start as they are"
  else
    printf '(allow init_t unconfined_service_t (process2 (nnp_transition nosuid_transition)))\n' >"$work/ikspikennp.cil"
    if ! semodule -i "$work/ikspikennp.cil"; then
      echo "  - **with NoNewPrivileges=yes they cannot start, and the policy module that would allow it did not load**"
    else
      selinux_modules+=(ikspikennp)
      if nnp_probe; then
        echo "  - with NoNewPrivileges=yes they cannot start (systemd's exec is refused) until a policy module allows it: the spike loads one, \`(allow init_t unconfined_service_t (process2 (nnp_transition nosuid_transition)))\`"
      else
        echo "  - **with NoNewPrivileges=yes they cannot start, even with a policy module that allows nnp_transition**"
      fi
    fi
  fi
fi
echo "- Security modules: $(cat /sys/kernel/security/lsm 2>/dev/null || echo "unknown (securityfs not mounted)")"
echo "- user.max_user_namespaces=$(sysval user.max_user_namespaces), kernel.unprivileged_userns_clone=$(sysval kernel.unprivileged_userns_clone)"
echo "- fs.protected_fifos=$(sysval fs.protected_fifos), fs.protected_regular=$(sysval fs.protected_regular), fs.protected_symlinks=$(sysval fs.protected_symlinks), fs.protected_hardlinks=$(sysval fs.protected_hardlinks)"
echo "- kernel.yama.ptrace_scope=$(sysval kernel.yama.ptrace_scope), kernel.dmesg_restrict=$(sysval kernel.dmesg_restrict), kernel.kptr_restrict=$(sysval kernel.kptr_restrict)"
echo "- Host /proc mount: $(findmnt -no OPTIONS /proc)"

# --- Setup --------------------------------------------------------------------
say "building iktest"
install -d -m 0755 "$bin"
if [[ -n ${IKTEST:-} ]]; then
  install -m 0755 "$IKTEST" "$ik"
elif command -v go >/dev/null; then
  (cd "$repo" && GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.5} CGO_ENABLED=0 go build -o "$ik" ./spikes/isolation/iktest)
else
  die "no Go here: build iktest elsewhere and pass it in IKTEST"
fi
echo "host /tmp" >"$marker"

# systemd opens the files that units write to in PID 1's SELinux domain:
# the standard streams that systemd-run --pipe hands over, and
# StandardOutput= files. PID 1 may not use what root makes in /var/tmp
# (user_tmp_t), and the denial is not logged. Find a type it can use for
# the work directory, and stop now if there is none.
systemd_can_use_work() {
  rm -f "$work/selftest-pipe" "$work/selftest-unit"
  systemd-run --quiet --wait --pipe --collect echo pipe </dev/null >"$work/selftest-pipe" 2>&1 &&
    grep -qx pipe "$work/selftest-pipe" &&
    systemd-run --quiet --wait --collect -p "StandardOutput=truncate:$work/selftest-unit" echo unit \
      >/dev/null 2>&1 &&
    grep -qx unit "$work/selftest-unit"
}
work_label=""
if ! systemd_can_use_work; then
  for t in init_var_run_t var_run_t init_tmp_t; do
    if [[ $selinux != "not installed" ]] && chcon -t "$t" "$work" 2>/dev/null && systemd_can_use_work; then
      work_label=$t
      break
    fi
  done
  [[ -n $work_label ]] ||
    die "systemd cannot use files in $work: $(tr '\n' ' ' <"$work/selftest-pipe" 2>/dev/null)"
  echo "- The work directory has the SELinux type $work_label: systemd may not use files of root's default type there."
fi

# ADR-0005, decision 4: systemd starts an account unit's program straight
# into unconfined_service_t, so the program's type must be an entry point
# of that domain, or systemd's exec fails (exit 203). Try each kind of
# program the spike starts that way. The spike's own programs, under
# /usr/local/lib (lib_t, like /usr/lib), get bin_t, the type of programs
# in /usr/libexec; other programs get a one-rule module for their type.
if ((${#acct_ctx[@]} > 0)); then
  if command -v sesearch >/dev/null; then
    echo "- Types unconfined_service_t may start from: $(sesearch -A -s unconfined_service_t -c file -p entrypoint 2>/dev/null |
      sed -E 's/^allow [^ ]+ ([^:]+):.*/\1/' | sort -u | paste -sd, - | sed 's/,/, /g')"
  fi
  entry_refused() { # PROGRAM [ARGS]: is systemd's exec of PROGRAM refused?
    local rc=0
    systemd-run --quiet --wait --collect "${acct_ctx[@]}" -p User=nobody "$@" >/dev/null 2>&1 || rc=$?
    ((rc == 203))
  }
  setype() { stat -c %C "$1" | cut -d: -f3; }
  if entry_refused "$ik"; then
    t=$(setype "$ik")
    chcon -R -t bin_t "$bin"
    if entry_refused "$ik"; then
      echo "  - **iktest ($t) cannot start, even as bin_t**"
    else
      echo "  - iktest, in /usr/local/lib ($t), cannot start; as bin_t it can"
    fi
  fi
  for p in "$fpm:ikspikefpm" "$(command -v podman || true):ikspikepod"; do
    prog=${p%:*}
    if [[ -z $prog ]] || ! entry_refused "$prog" --version; then continue; fi
    t=$(setype "$(readlink -f "$prog")")
    printf '(allow unconfined_service_t %s (file (entrypoint)))\n' "$t" >"$work/${p#*:}.cil"
    semodule -i "$work/${p#*:}.cil" || die "the policy module for ${prog##*/} did not load"
    selinux_modules+=("${p#*:}")
    if entry_refused "$prog" --version; then
      echo "  - **${prog##*/} ($t) cannot start, even with \`(allow unconfined_service_t $t (file (entrypoint)))\`**"
    else
      echo "  - ${prog##*/} ($t) cannot start until a module allows it: \`(allow unconfined_service_t $t (file (entrypoint)))\`"
    fi
  done
fi

say "creating the accounts"
# Homes are 0711 and the secrets 0644, weaker than Innkeeper's 0750, as on
# many cPanel servers: the report then shows what the cage itself hides.
mkacct() { # NAME UID SUBUID
  groupadd --gid "$2" "$1"
  useradd --uid "$2" --gid "$2" --create-home --shell /bin/bash "$1"
  usermod --add-subuids "$3-$(($3 + 65535))" --add-subgids "$3-$(($3 + 65535))" "$1"
  chmod 0711 "/home/$1"
  printf 'SECRET=%s-%s\n' "$1" "$RANDOM$RANDOM" >"/home/$1/.env"
  chown "$1:$1" "/home/$1/.env"
  chmod 0644 "/home/$1/.env"
}
mkacct ik-spike-a $uid_a $sub_a
mkacct ik-spike-b $uid_b $sub_b

# Slice drop-ins, as internal/agent writes them, plus disk limits for A.
slice_conf() { # UID CPU% MEMORY_MIB TASKS [MORE LINES]
  local d=/etc/systemd/system/user-$1.slice.d
  install -d "$d"
  {
    echo "# Written by the isolation spike, as internal/agent writes it."
    echo "[Slice]"
    echo "CPUQuota=$2%"
    echo "MemoryHigh=$(($3 * 1048576 * 9 / 10))"
    echo "MemoryMax=$(($3 * 1048576))"
    echo "MemorySwapMax=0"
    echo "TasksMax=$4"
    shift 4
    if (($# > 0)); then printf '%s\n' "$@"; fi
  } >"$d/50-innkeeper.conf"
}
slice_conf $uid_a "$cpu_a" 512 200 "IOWriteBandwidthMax=/home 20M" "IOWriteIOPSMax=/home 400" "IOReadBandwidthMax=/home 50M"
slice_conf $uid_b 200 1024 400
systemctl daemon-reload
echo "- A's slice: CPUQuota=$cpu_a%, MemoryMax=512M (MemoryHigh 90%), MemorySwapMax=0, TasksMax=200, IOWriteBandwidthMax=/home 20M, IOWriteIOPSMax=/home 400, IOReadBandwidthMax=/home 50M"
echo "- B's slice: CPUQuota=200%, MemoryMax=1G, TasksMax=400"

# A unit that keeps A's slice, and its counters, alive between tests.
systemd-run --quiet --unit=ik-spike-hold-a --slice="$slice_a" -p User=ik-spike-a sleep infinity
units+=(ik-spike-hold-a.service)

# B's site: a page that does some work and syncs a small file, as a CMS
# writing a session would, and a page that runs the isolation checks.
cat >"$home_b/index.php" <<'PHP'
<?php
$h = 'x';
for ($i = 0; $i < 2000; $i++) {
    $h = hash('sha256', $h);
}
$f = fopen(__DIR__ . '/.ik-spike-session', 'c');
fwrite($f, $h);
fflush($f);
if (function_exists('fsync')) {
    fsync($f);
}
fclose($f);
echo "ok $h\n";
PHP
cat >"$home_b/check.php" <<'PHP'
<?php
header('Content-Type: text/plain');
echo shell_exec('/usr/local/lib/ik-spike/iktest inside -other /home/ik-spike-a -secret /home/ik-spike-a/.env -marker /tmp/ik-spike-host-marker 2>&1');
if (!function_exists('posix_mkfifo')) {
    echo "php-mkfifo=skip posix_mkfifo is missing\n";
} else {
    $p = __DIR__ . '/.ik-spike-php-fifo';
    if (@posix_mkfifo($p, 0600)) {
        unlink($p);
        echo "php-mkfifo=FAIL a FIFO was made\n";
    } else {
        echo 'php-mkfifo=ok refused (' . posix_strerror(posix_get_last_error()) . ")\n";
    }
}
PHP
chown ik-spike-b:ik-spike-b "$home_b/index.php" "$home_b/check.php"

# B's PHP-FPM: one master per account, so that the pool runs in the
# account's slice and sandbox.
install -d /etc/ik-spike
cat >/etc/ik-spike/fpm-b.conf <<CONF
[global]
error_log = syslog
syslog.ident = $fpm_unit
daemonize = no
[b]
listen = $sock
listen.mode = 0600
pm = static
pm.max_children = 4
CONF

start_fpm() {
  systemd-run --quiet --collect --unit=$fpm_unit --slice="$slice_b" -p User=ik-spike-b -p Group=ik-spike-b \
    -p RuntimeDirectory=$fpm_unit "${sb_b[@]}" "$fpm" -y /etc/ik-spike/fpm-b.conf
  units+=("$fpm_unit.service")
  for _ in $(seq 1000); do
    if "$ik" fcgi -socket "$sock" -script "$home_b/index.php" >/dev/null 2>&1; then return 0; fi
    sleep 0.01
  done
  return 1
}
say "starting B's PHP-FPM"
if ! start_fpm; then
  journalctl -u $fpm_unit -n 20 --no-pager >&2 || true
  die "B's PHP-FPM does not answer"
fi

# --- Isolation ----------------------------------------------------------------
iso_labels=()
iso_files=()
# iso LABEL KEY COMMAND...: run one isolation check and keep its output.
iso() {
  local label=$1 f=$work/iso-$2.out rc=0
  shift 2
  say "isolation: $label"
  "$@" </dev/null >"$f.raw" 2>&1 || rc=$?
  # Some errors (conmon's) carry NUL bytes; keep the report text.
  tr -d '\000' <"$f.raw" >"$f"
  rm -f "$f.raw"
  echo "exit=$rc" >>"$f"
  iso_labels+=("$label")
  iso_files+=("$f")
}

in_a=(inside -other "$home_b" -secret "$home_b/.env" -marker "$marker")

cron_check() {
  local out=$work/cron.out
  systemd-run --quiet --unit=ik-spike-cron-a --on-active=1 --timer-property=AccuracySec=100ms \
    --slice="$slice_a" -p User=ik-spike-a -p Group=ik-spike-a "${sb_a[@]}" \
    -p "StandardOutput=truncate:$out" "$ik" "${in_a[@]}"
  units+=(ik-spike-cron-a.timer ik-spike-cron-a.service)
  for _ in $(seq 150); do
    if grep -qs '^mkfifo=' "$out"; then break; fi
    sleep 0.2
  done
  cat "$out"
}

# sftp1 COMMAND: run one SFTP command as A, with sftp-server in the cage.
sftp1() {
  printf '%s\n' "$1" >"$work/sftp-batch"
  PIPE_IN=$work/sftp-batch pipe_run --slice="$slice_a" \
    -p User=ik-spike-a -p Group=ik-spike-a sftp -q -b - -D "$ik cage ${cage_args[*]} -- $sftp_server"
}

# sftp_check prints what A reaches over SFTP, in the format of iktest inside.
sftp_check() {
  local out
  if [[ -z $sftp_server ]] || ! command -v sftp >/dev/null; then
    echo "start=skip no sftp or sftp-server on this system"
    return 0
  fi
  if ! out=$(sftp1 pwd); then
    echo "start=FAIL $(tr '\n' ' ' <<<"$out")"
    return 1
  fi
  rm -f "$home_a/.sftp-status"
  sftp1 "get /proc/self/status $home_a/.sftp-status" >/dev/null || true
  if [[ -s $home_a/.sftp-status ]]; then
    echo "identity=info uid $uid_a, seccomp $(awk '/^Seccomp:/ { print $2 }' "$home_a/.sftp-status"), no_new_privs $(awk '/^NoNewPrivs:/ { print $2 }' "$home_a/.sftp-status")"
  fi
  out=$(sftp1 "ls -1 /home") || true
  if grep -q 'ik-spike-b$' <<<"$out"; then
    echo "homes=FAIL /home lists the other account"
  else
    echo "homes=ok /home lists: $(grep -v '^sftp>' <<<"$out" | tr '\n' ' ')"
  fi
  if sftp1 "ls -1 $home_b" >/dev/null; then echo "other-home=FAIL listed"; else echo "other-home=ok"; fi
  rm -f "$home_a/.sftp-env" "$home_a/.sftp-shadow" "$home_a/.sftp-passwd"
  sftp1 "get $home_b/.env $home_a/.sftp-env" >/dev/null || true
  if [[ -s $home_a/.sftp-env ]]; then echo "other-secret=FAIL fetched"; else echo "other-secret=ok"; fi
  sftp1 "get /etc/shadow $home_a/.sftp-shadow" >/dev/null || true
  if [[ -s $home_a/.sftp-shadow ]]; then echo "shadow=FAIL fetched"; else echo "shadow=ok"; fi
  sftp1 "get /etc/passwd $home_a/.sftp-passwd" >/dev/null || true
  if grep -qs ":$home_b:" "$home_a/.sftp-passwd"; then
    echo "passwd=FAIL lists the other account"
  else
    echo "passwd=ok $(wc -l <"$home_a/.sftp-passwd" 2>/dev/null || echo 0) users"
  fi
  # sftp shows owners by name when it can, even with -n.
  out=$(sftp1 "ls -ln /proc") || true
  awk -v uid=$uid_a '$NF ~ /(^|\/)[0-9]+$/ { n++; if ($3 != uid && $3 != "ik-spike-a") f++ }
    END { printf "procs=%s %d processes visible, %d of other users\n", (f > 0 ? "FAIL" : "ok"), n, f }' <<<"$out"
  if sftp1 "ls $marker" >/dev/null; then echo "tmp=FAIL the host's /tmp is shared"; else echo "tmp=ok private"; fi
  echo "mkfifo=n/a the protocol has no such operation"
  echo "sftp test" >"$bin/sftp-put.txt"
  chmod 0644 "$bin/sftp-put.txt"
  sftp1 "put $bin/sftp-put.txt sftp-put.txt" >/dev/null || true
  if [[ -s $home_a/sftp-put.txt ]]; then echo "put=ok an upload to the home works"; else echo "put=FAIL an upload to the home failed"; fi
  out=$(sftp1 "ls -1 /etc") || true
  echo "etc=info $(grep -vc '^sftp>' <<<"$out") entries in /etc"
}

# podman_a [systemd-run options] -- PODMAN ARGS...: rootless podman as A, in
# A's slice.
podman_a() {
  local opts=()
  while [[ $1 != -- ]]; do
    opts+=("$1")
    shift
  done
  shift
  run_as ik-spike-a "$slice_a" -p "ReadWritePaths=-$podrun" -E "XDG_RUNTIME_DIR=$podrun" "${opts[@]}" podman "$@"
}
ctr_run=(run --rm --network=none)
ctr_in=(/iktest inside -other "$home_b" -secret "$home_b/.env" -marker "$marker" -fifo-dir /data)

# root_then_a SANDBOX...: systemd-run options for a unit that starts as root
# with SANDBOX, then drops to A with setpriv. systemd sets a seccomp filter
# while the unit is still root, so NoNewPrivileges is not needed and
# podman's setuid newuidmap still works.
root_then_a() {
  printf '%s\n' --slice="$slice_a" "$@" -p "ReadWritePaths=-$podrun" -p "WorkingDirectory=$home_a" \
    -E "HOME=$home_a" -E USER=ik-spike-a -E LOGNAME=ik-spike-a -E "XDG_RUNTIME_DIR=$podrun" \
    setpriv "--reuid=$uid_a" "--regid=$uid_a" --init-groups
}
mapfile -t root_filter_a < <(root_then_a "${sb_base_a[@]}" "${mknod_filter[@]}")
mapfile -t root_plain_a < <(root_then_a "${sb_base_a[@]}" -E "CONTAINERS_CONF_OVERRIDE=$bin/ik-containers.conf")
ctr_root() { # [podman run options]
  pipe_run "${root_filter_a[@]}" podman "${ctr_run[@]}" "$@" "$img" "${ctr_in[@]}"
}
# ctr_landlock: Landlock may refuse FIFOs by path, beneath the home but not
# in podman's own storage; the unit starts as root, as for ctr_root.
ctr_landlock() {
  pipe_run --slice="$slice_a" "${sb_base_a[@]}" -p "ReadWritePaths=-$podrun" \
    -p "WorkingDirectory=$home_a" -E "HOME=$home_a" -E USER=ik-spike-a -E LOGNAME=ik-spike-a \
    -E "XDG_RUNTIME_DIR=$podrun" "$ik" landlock -allow "$podrun,$home_a/.local/share/containers" -- \
    setpriv "--reuid=$uid_a" "--regid=$uid_a" --init-groups podman "${ctr_run[@]}" "$img" "${ctr_in[@]}"
}

# remote_check: the account's podman API service, in the service sandbox
# without the mknod filter (podman's conmon makes FIFOs) and with
# Innkeeper's container profile as its default, and a client in ik-cage
# that uses it.
remote_check() {
  local rc=0
  install -d -o ik-spike-a -g ik-spike-a -m 0700 "${pod_sock%/*}"
  rm -f "$pod_sock"
  systemd-run --quiet --collect --unit=ik-spike-podman-a "${root_plain_a[@]}" \
    podman system service --time=0 "unix://$pod_sock"
  units+=(ik-spike-podman-a.service)
  for _ in $(seq 50); do
    if [[ -S $pod_sock ]]; then break; fi
    sleep 0.2
  done
  if [[ -S $pod_sock ]]; then
    run_as ik-spike-a "$slice_a" -E "XDG_RUNTIME_DIR=$podrun" "$ik" cage "${cage_args[@]}" -- \
      podman --remote --url "unix://$pod_sock" "${ctr_run[@]}" "$img" "${ctr_in[@]}" || rc=$?
  else
    echo "start=FAIL the podman service did not start"
    journalctl -u ik-spike-podman-a -n 15 --no-pager
    rc=1
  fi
  # Stop it: other podman runs would join its user namespace instead of
  # making their own, which the NoNewPrivileges row must do.
  systemctl stop ik-spike-podman-a.service
  return $rc
}

# cage_args: extra arguments for the cage launcher, such as another bwrap.
cage_args=()
cage_rows() { # SUFFIX
  iso "Shell (ik-cage)$1" "shell$2" run_as ik-spike-a "$slice_a" "$ik" cage "${cage_args[@]}" -- /bin/bash -lc "$ik ${in_a[*]}"
  iso "SFTP (ik-cage)$1" "sftp$2" sftp_check
  if [[ -n $podman ]]; then
    iso "Container started in ik-cage$1" "ctr-cage$2" run_as ik-spike-a "$slice_a" -E "XDG_RUNTIME_DIR=$podrun" \
      "$ik" cage "${cage_args[@]}" -- podman "${ctr_run[@]}" "$img" "${ctr_in[@]}"
    iso "Container from ik-cage, through the account's podman service$1" "ctr-remote$2" remote_check
  fi
}

podman=$(command -v podman || true)
if [[ -n $podman ]]; then
  say "setting up podman for A"
  # As Innkeeper would set it up: the kernel's overlay file system, which
  # needs no /dev/fuse (the service sandbox has none); crun, which runs
  # containers without cgroups of their own, so that they stay in the
  # unit's cgroup in the account's slice (systemd delegates no subtree to
  # these transient units); events in a file, as there is no user bus.
  install -d -o ik-spike-a -g ik-spike-a -m 0700 "$podrun"
  install -d -o ik-spike-a -g ik-spike-a "$home_a/.config"
  install -d -o ik-spike-a -g ik-spike-a "$home_a/.config/containers"
  printf '[storage]\ndriver = "overlay"\n\n[storage.options.overlay]\nmount_program = ""\n' \
    >"$home_a/.config/containers/storage.conf"
  printf '[containers]\ncgroups = "disabled"\n\n[engine]\ncgroup_manager = "cgroupfs"\nevents_logger = "file"\nruntime = "crun"\n' \
    >"$home_a/.config/containers/containers.conf"
  chown ik-spike-a:ik-spike-a "$home_a/.config/containers/"*.conf
  install -d -m 0755 "$work/img/data" "$work/img/tmp"
  chmod 1777 "$work/img/data" "$work/img/tmp"
  install -m 0755 "$ik" "$work/img/iktest"
  tar -C "$work/img" -cf "$bin/image.tar" .
  chmod 0644 "$bin/image.tar"
  podman_a -- import -q "$bin/image.tar" "$img" >"$work/podman-import.out" 2>&1 ||
    say "podman import failed: $(tail -1 "$work/podman-import.out")"
  # Innkeeper's profile: podman's default profile with mknod and mknodat
  # refused.
  python3 -I - /usr/share/containers/seccomp.json "$bin/ik-seccomp.json" <<'PY'
import json, os, sys
deny = {"mknod", "mknodat"}
if os.path.exists(sys.argv[1]):
    with open(sys.argv[1]) as f:
        p = json.load(f)
else:
    p = {"defaultAction": "SCMP_ACT_ALLOW", "syscalls": []}
for s in p.get("syscalls", []):
    s["names"] = [n for n in s.get("names", []) if n not in deny]
p["syscalls"] = [s for s in p.get("syscalls", []) if s["names"]]
p["syscalls"].append({"names": sorted(deny), "action": "SCMP_ACT_ERRNO", "errnoRet": 1})
with open(sys.argv[2], "w") as f:
    json.dump(p, f, indent=1)
PY
  chmod 0644 "$bin/ik-seccomp.json"
  printf '[containers]\nseccomp_profile = "%s"\n' "$bin/ik-seccomp.json" >"$bin/ik-containers.conf"
  chmod 0644 "$bin/ik-containers.conf"
fi

iso "Account process, no cage (control)" host run_as ik-spike-a "$slice_a" "$ik" "${in_a[@]}"
iso "PHP-FPM pool (B, checking A)" php "$ik" fcgi -socket "$sock" -script "$home_b/check.php"
iso "App service" app run_as ik-spike-a "$slice_a" "${sb_a[@]}" "$ik" "${in_a[@]}"
iso "Cron job (timer)" cron cron_check
cage_rows "" ""
if [[ -n $podman ]]; then
  iso "Container, podman's default seccomp profile" ctr-default podman_a -- "${ctr_run[@]}" "$img" "${ctr_in[@]}"
  iso "Container, Innkeeper's profile given with --security-opt" ctr-ik podman_a -- "${ctr_run[@]}" \
    --security-opt "seccomp=$bin/ik-seccomp.json" "$img" "${ctr_in[@]}"
  iso "Container, Innkeeper's profile as the default (containers.conf)" ctr-ik-default \
    podman_a -E "CONTAINERS_CONF_OVERRIDE=$bin/ik-containers.conf" -- "${ctr_run[@]}" "$img" "${ctr_in[@]}"
  iso "Container, that default overridden by the account (seccomp=unconfined)" ctr-ik-override \
    podman_a -E "CONTAINERS_CONF_OVERRIDE=$bin/ik-containers.conf" -- "${ctr_run[@]}" \
    --security-opt seccomp=unconfined "$img" "${ctr_in[@]}"
  iso "Container in the service sandbox (NoNewPrivileges)" ctr-nnp podman_a "${sb_a[@]}" -- \
    "${ctr_run[@]}" "$img" "${ctr_in[@]}"
  iso "Container, mknod filter set as root, then setpriv (no NoNewPrivileges)" ctr-root ctr_root
  iso "Container, Landlock FIFO rule set as root, then setpriv" ctr-landlock ctr_landlock
fi
# Ubuntu's AppArmor can refuse unprivileged user namespaces. If the cage
# failed for that, try profiles that allow them, one at a time, until the
# cage's shell works:
#   bwrap     a profile for the system's /usr/bin/bwrap;
#   copy      a profile for a copy of bwrap at a path of its own, in case
#             another profile already claims /usr/bin/bwrap;
#   launcher  a profile for the cage's launcher, which bwrap then runs under.
# The kernel log of the attempts goes into the report.
aa_tried=()
aa_worked=""
aa_profile_for() { # NAME PATH [RULES]: an unconfined profile that may make user namespaces
  printf 'abi <abi/4.0>,\ninclude <tunables/global>\nprofile %s %s flags=(unconfined) {\n  userns,\n%s}\n' "$1" "$2" "${3:-}"
}
if [[ $aa_userns == 1 ]] && ! grep -q '^identity=' "$work/iso-shell.out"; then
  aa_since=$(date '+%Y-%m-%d %H:%M:%S')
  aa_loaded_before=$(grep -i -E 'bwrap|userns' /sys/kernel/security/apparmor/profiles 2>/dev/null | tr '\n' ';' || true)
  aa_files=$(grep -l -E '/usr/bin/bwrap|userns' /etc/apparmor.d/* 2>/dev/null | tr '\n' ' ' || true)
  install -m 0755 "$(command -v bwrap)" "$bin/bwrap"
  for variant in bwrap copy launcher; do
    case $variant in
    bwrap) aa_profile_for ik-spike-bwrap /usr/bin/bwrap >"$work/aa-$variant" ;;
    copy) aa_profile_for ik-spike-bwrap-copy "$bin/bwrap" >"$work/aa-$variant" ;;
    launcher) aa_profile_for ik-spike-launcher "$ik" >"$work/aa-$variant" ;;
    esac
    cage_args=()
    if [[ $variant == copy ]]; then cage_args=(-bwrap "$bin/bwrap"); fi
    if ! apparmor_parser -r "$work/aa-$variant" 2>"$work/aa-$variant.err"; then
      aa_tried+=("$variant: the profile did not load: $(tr '\n' ' ' <"$work/aa-$variant.err")")
      continue
    fi
    iso "Shell (ik-cage), trying the AppArmor profile: $variant" "shell-aa-$variant" run_as ik-spike-a "$slice_a" \
      "$ik" cage "${cage_args[@]}" -- /bin/bash -lc "$ik ${in_a[*]}"
    if grep -q '^identity=' "$work/iso-shell-aa-$variant.out"; then
      aa_tried+=("$variant: the cage works")
      aa_worked=$variant
      break
    fi
    aa_tried+=("$variant: $(grep -v '^exit=' "$work/iso-shell-aa-$variant.out" | head -1)")
    apparmor_parser -R "$work/aa-$variant" >/dev/null 2>&1 || true
  done
  aa_log=$(journalctl -k --since "$aa_since" --no-pager 2>/dev/null | grep 'apparmor=' |
    sed -E 's/.*(apparmor="[A-Z]+").*(operation="[^"]*").*(profile="[^"]*").*(comm="[^"]*").*/\1 \2 \3 \4/' |
    sort | uniq -c | sort -rn | head -20 || true)
  if [[ -n $aa_worked ]]; then
    cage_rows ", AppArmor profile: $aa_worked" "-aa"
    apparmor_parser -R "$work/aa-$aa_worked" >/dev/null 2>&1 || true
  fi
  cage_args=()
fi

# cell FILE CHECK: the verdict of one check, or a dash.
cell() {
  local v
  v=$(sed -n "s/^$2=\([^ ]*\).*/\1/p" "$1" | head -1)
  echo "${v:--}"
}
iso_row() { # LABEL FILE
  local f=$2 id fifo
  id=$(sed -n 's/^identity=info uid [0-9]*, seccomp \([0-9?]*\), no_new_privs \([0-9?]*\).*/\1, \2/p' "$f" | head -1)
  fifo=$(cell "$f" mkfifo)
  if grep -q '^php-mkfifo=' "$f"; then fifo="$fifo, php $(cell "$f" php-mkfifo)"; fi
  printf '| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n' "$1" "$(cell "$f" exit)" \
    "$(cell "$f" homes)" "$(cell "$f" other-home)" "$(cell "$f" other-secret)" "$(cell "$f" shadow)" \
    "$(cell "$f" passwd)" "$(cell "$f" procs)" "$(cell "$f" tmp)" "$fifo" "${id:--}"
}

echo
echo "### Isolation"
echo
echo "A is checked against B (B against A for PHP). \"ok\" means isolation holds. Seccomp 2 means a filter is set; NNP is no_new_privs."
echo
echo "| Process | Exit | Homes | Other home | Other's file | /etc/shadow | passwd | Processes | /tmp | mkfifo | Seccomp, NNP |"
echo "|---|---|---|---|---|---|---|---|---|---|---|"
for i in "${!iso_labels[@]}"; do iso_row "${iso_labels[$i]}" "${iso_files[$i]}"; done

# --- Noisy neighbour ----------------------------------------------------------
declare -A s0 s1
snap() { # ARRAY
  local -n arr=$1
  local k v
  arr=()
  while IFS='=' read -r k v; do
    # shellcheck disable=SC2034 # arr is a name reference
    [[ -n $k && $k != *:* ]] && arr["$k"]=$v
  done < <("$ik" slice -uid $uid_a)
}
delta() { echo $((${s1[$1]:-0} - ${s0[$1]:-0})); }
num() { sed -n "s/.*\"$2\":\([0-9.e+-]*\).*/\1/p" <<<"$1"; }
pct() { awk -v a="$1" -v b="$2" 'BEGIN { if (b > 0 && a != "") printf "%+.0f%%", (a / b - 1) * 100; else print "-" }'; }
within() { awk -v a="$1" -v b="$2" 'BEGIN { print (b > 0 && a != "" && a <= b * 1.2) ? "yes" : "NO" }'; }
probe() { "$ik" probe -socket "$sock" -script "$home_b/index.php" -duration "${probe_s}s" 2>&1 | tail -1; }

say "probing B's page alone"
"$ik" probe -socket "$sock" -script "$home_b/index.php" -duration 3s >/dev/null 2>&1 || true
# A probe that fails is reported, not fatal: the later sections still count.
base=$(probe) || true
base50=$(num "$base" p50_ms)
base95=$(num "$base" p95_ms)

noise_rows=()
# noisy LABEL SLICE KEY COMMAND...: run COMMAND as A in SLICE, in the
# service sandbox, while B's page is probed.
noisy() {
  local label=$1 slice=$2 out=$work/noise-$3.out res pid p50 p95 hits="no limits" what
  shift 3
  say "noise: $label"
  snap s0
  systemd-run --quiet --wait --pipe --collect --slice="$slice" -p User=ik-spike-a -p Group=ik-spike-a \
    -p OOMPolicy=continue -p "RuntimeMaxSec=$((probe_s + 8))" "${sb_a[@]}" "$@" </dev/null >"$out" 2>&1 &
  pid=$!
  sleep 3
  res=$(probe) || true
  wait "$pid" || true
  snap s1
  echo "probe: $res" >>"$out"
  p50=$(num "$res" p50_ms)
  p95=$(num "$res" p95_ms)
  if [[ $slice == "$slice_a" ]]; then
    hits="throttled $(delta cpu.stat.nr_throttled); memory.high $(delta memory.events.high); OOM kills $(delta memory.events.oom_kill); pids.max $(delta pids.events.max); wrote $(($(delta io.stat.wbytes) >> 20)) MiB"
  fi
  what=$(grep -E '^(cpu|fork|disk):' "$out" | tail -1 || true)
  noise_rows+=("$(printf '| %s | %s | %s | %s | %s | %s | %s | %s | %s |' "$label" "${p50:--}" "$(pct "$p50" "$base50")" \
    "${p95:--}" "$(pct "$p95" "$base95")" "$(num "$res" errors)" "$(within "$p50" "$base50")" "$hits" "${what:--}")")
}

noise_s=$((probe_s + 5))
noisy "CPU burn" "$slice_a" cpu "$ik" noise cpu -duration "${noise_s}s"
noisy "CPU burn, no limits (control)" "$free_slice" cpu-free "$ik" noise cpu -duration "${noise_s}s"
noisy "Memory hog, again after each OOM kill" "$slice_a" mem /bin/sh -c \
  "while :; do '$ik' noise mem -duration 1h >/dev/null 2>&1; sleep 0.2; done"
noisy "Fork bomb (sleep processes until refused)" "$slice_a" fork "$ik" noise fork -duration "${noise_s}s"
noisy "Disk writer (fsync every 16 MiB)" "$slice_a" disk "$ik" noise disk -duration "${noise_s}s" -dir "$home_a"
noisy "Disk writer, no limits (control)" "$free_slice" disk-free "$ik" noise disk -duration "${noise_s}s" -dir "$home_a"

say "probing B's page alone again"
after=$(probe) || true

echo
echo "### Noisy neighbour"
echo
echo "B's page (2,000 SHA-256 rounds and an fsync) over FastCGI, 2 requests in flight, ${probe_s} s per row, while A makes noise in its slice."
echo "Baseline: p50 $base50 ms, p95 $base95 ms, $(num "$base" requests) requests. Alone again at the end: p50 $(num "$after" p50_ms) ms, p95 $(num "$after" p95_ms) ms."
for when in before after; do
  if [[ $when == before ]]; then probed=$base; else probed=$after; fi
  if [[ -z $probed ]]; then
    echo "- **The probe of B's page alone ($when the noise) printed nothing.**"
  elif [[ $probed != *'"errors"'* ]]; then
    echo "- **The probe of B's page alone ($when the noise) failed: $probed**"
  elif [[ $(num "$probed" errors) != 0 ]]; then
    echo "- **B's page failed alone ($when the noise): $(num "$probed" errors) errors; the first: $(sed -n 's/.*"first_error":"\([^"]*\)".*/\1/p' <<<"$probed")**"
  fi
done
echo
echo "| Noise from A | p50 ms | vs baseline | p95 ms | vs baseline | Errors | p50 within 20% | A's slice | Noise |"
echo "|---|---|---|---|---|---|---|---|---|"
printf '%s\n' "${noise_rows[@]}"
snap s1
echo
peak=${s1[memory.peak]:-}
if [[ -n $peak ]]; then peak="$((peak >> 20)) MiB"; else peak=n/a; fi
echo "A's slice at the end: memory.peak $peak, pids.peak ${s1[pids.peak]:-n/a}. The slice column counts events: CPU throttling periods, memory.high and pids.max hits."

# reload_check: the agent changes limits by rewriting the drop-in and
# reloading systemd. Does that reach a slice that is already running?
reload_check() {
  local f=/etc/systemd/system/$slice_a.d/50-innkeeper.conf
  local max=/sys/fs/cgroup/user.slice/$slice_a/pids.max
  local before after
  before=$(cat "$max" 2>/dev/null || echo "?")
  sed -i 's/^TasksMax=.*/TasksMax=150/' "$f"
  systemctl daemon-reload
  sleep 1
  after=$(cat "$max" 2>/dev/null || echo "?")
  if [[ $after == 150 ]]; then
    echo "- daemon-reload after TasksMax=200 became 150: pids.max $before, then $after (applied to the running slice)"
  else
    echo "- daemon-reload after TasksMax=200 became 150: pids.max $before, then $after (**not applied** to the running slice)"
  fi
  sed -i 's/^TasksMax=.*/TasksMax=200/' "$f"
  systemctl daemon-reload
}
echo
reload_check

# --- PHP-FPM memory -----------------------------------------------------------
fpm_mem() {
  local cg p cmd m rss=0 priv=0 wrss=0 wpriv=0 n=0
  cg=/sys/fs/cgroup$(systemctl show -p ControlGroup --value $fpm_unit.service)
  while read -r p; do
    # Private memory is what each extra master adds; RSS counts shared
    # library pages again in every process.
    m=$(awk '/^Rss:/ { r = $2 } /^Private_(Clean|Dirty):/ { u += $2 } END { print r + 0, u + 0 }' "/proc/$p/smaps_rollup" 2>/dev/null || echo "0 0")
    cmd=$(tr '\0' ' ' <"/proc/$p/cmdline" 2>/dev/null || true)
    if [[ $cmd == *master* ]]; then
      rss=${m% *}
      priv=${m#* }
    else
      wrss=$((wrss + ${m% *}))
      wpriv=$((wpriv + ${m#* }))
      n=$((n + 1))
    fi
  done <"$cg/cgroup.procs"
  echo "- Master: RSS $((rss / 1024)) MiB, private $((priv / 1024)) MiB"
  echo "- $n workers (pm = static): RSS $((wrss / 1024 / (n > 0 ? n : 1))) MiB, private $((wpriv / 1024 / (n > 0 ? n : 1))) MiB each"
  echo "- The unit's memory.current: $(($(cat "$cg/memory.current") >> 20)) MiB (page cache included)"
}

# cold_start: stop B's PHP-FPM and time a start, in its sandbox, until the
# first request is answered, as the edge would when it holds a request.
cold_start() {
  local t0 t1 times=()
  for _ in 1 2 3; do
    systemctl stop $fpm_unit.service
    t0=$(date +%s%N)
    start_fpm || return 1
    t1=$(date +%s%N)
    times+=("$(((t1 - t0) / 1000000)) ms")
  done
  echo "- Cold start, from systemd-run to the first answered request: ${times[*]}"
}
echo
echo "### One PHP-FPM master per account"
echo
fpm_mem
cold_start || echo "- Cold start: PHP-FPM did not come back"

# --- Quotas -------------------------------------------------------------------
# quota_fs FSTYPE: a loop-mounted filesystem with project quotas, a 64 MiB
# limit on project $uid_a for A's directory, then three writers.
quota_fs() {
  local fs=$1 file=$work/quota-$1.img mnt=/srv/ik-spike-q-$1 d r1 r2 r3
  truncate -s 1G "$file"
  case $fs in
  ext4) mkfs.ext4 -q -F -O quota,project -E quotatype=usrquota:grpquota:prjquota "$file" || return 1 ;;
  xfs) mkfs.xfs -q -f "$file" || return 1 ;;
  esac
  install -d "$mnt"
  if ! mount -o loop,prjquota "$file" "$mnt" 2>"$work/mount.err"; then
    echo "| $fs | not tested: $(tr '\n' ' ' <"$work/mount.err")$(dmesg 2>/dev/null | tail -1) | | |"
    rmdir "$mnt"
    return 0
  fi
  mounts+=("$mnt")
  d=$mnt/a
  install -d -o ik-spike-a -g ik-spike-a -m 0755 "$d"
  case $fs in
  ext4)
    chattr +P -p $uid_a "$d"
    setquota -P $uid_a 0 65536 0 0 "$mnt"
    ;;
  xfs)
    xfs_quota -x -c "project -s -p $d $uid_a" "$mnt" >/dev/null
    xfs_quota -x -c "limit -p bhard=64m $uid_a" "$mnt"
    ;;
  esac
  if [[ $selinux != "not installed" ]]; then restorecon -R "$mnt" 2>/dev/null || true; fi
  # 1. A alone.
  r1=$(run_as ik-spike-a "$slice_a" "$ik" fill -file "$d/a.bin" -mib 100 2>&1 | tail -1)
  rm -f "$d/a.bin"
  # 2. A subordinate UID, as a container's process would be, writes 40 MiB
  # first; A then gets only the rest.
  install -d -m 1777 "$d/shared"
  setpriv --reuid=$((sub_a + 1000)) --regid=$((sub_a + 1000)) --clear-groups \
    "$ik" fill -file "$d/shared/sub.bin" -mib 40 >"$work/quota-sub.out" 2>&1 || true
  r2="$(tail -1 "$work/quota-sub.out"); then A: $(run_as ik-spike-a "$slice_a" "$ik" fill -file "$d/a.bin" -mib 100 2>&1 | tail -1)"
  rm -rf "$d/a.bin" "$d/shared"
  # 3. Rootless podman with its storage there; the container writes as its
  # UID 1000, a subordinate UID on the host.
  r3="not tested (no podman)"
  if [[ -n $podman ]]; then
    local pod=(--root "$d/storage" --runroot "$podrun/q-$fs")
    podman_a -- "${pod[@]}" import -q "$bin/image.tar" "$img" >"$work/quota-import-$fs.out" 2>&1 || true
    # The result is fill's line; podman's warnings may come after it.
    r3=$(podman_a -- "${pod[@]}" "${ctr_run[@]}" --user 1000:1000 "$img" /iktest fill -file /data/c.bin -mib 100 2>&1 |
      awk '/fill:/ { line = $0 } END { print line }')
    [[ -n $r3 ]] || r3="no result from fill"
  fi
  echo "| $fs | $r1 | $r2 | $r3 |"
}

echo
echo "### Project quotas"
echo
echo "A 64 MiB project quota on A's directory of a loop-mounted test filesystem."
echo
echo "| Filesystem | A writes 100 MiB | A subordinate UID writes 40 MiB, then A writes 100 MiB | A container writes 100 MiB as its UID 1000 |"
echo "|---|---|---|---|"
for fs in ext4 xfs; do
  if command -v "mkfs.$fs" >/dev/null; then
    say "quotas: $fs"
    quota_fs "$fs" || echo "| $fs | not tested: mkfs failed | | |"
  else
    echo "| $fs | not tested: no mkfs.$fs | | |"
  fi
done

# --- SELinux ------------------------------------------------------------------
echo
echo "### SELinux"
echo
if [[ $selinux == "not installed" ]]; then
  echo "Not installed."
else
  echo "- Before: $selinux; after: $(getenforce)"
  echo "- Labels useradd gave: $(stat -c %C "$home_a") on the home, $(stat -c %C "$home_a/.env") on a file in it"
  if command -v ausearch >/dev/null; then
    LC_ALL=C ausearch -m AVC,USER_AVC,SELINUX_ERR -ts "$start_d" "$start_t" >"$work/avc.log" 2>/dev/null || true
    echo "- Denials during the run: $(grep -c 'avc: *denied' "$work/avc.log" || true)"
    echo
    echo '```'
    sed -nE 's/.*avc: +denied +\{ ([^}]*)\} for .* comm="?([^" ]*)"? .*scontext=([^ ]*) tcontext=([^ ]*) tclass=([^ ]*).*/\2: { \1} \3 -> \4 \5/p' "$work/avc.log" |
      sort | uniq -c | sort -rn | head -30
    echo '```'
  else
    echo "- ausearch is missing: denials not counted"
  fi
fi

if ((${#aa_tried[@]} > 0)); then
  echo
  echo "### AppArmor"
  echo
  echo "The cage failed with kernel.apparmor_restrict_unprivileged_userns=1, so profiles that allow user namespaces were tried in turn."
  echo
  echo "- Profiles naming bwrap or userns loaded before: ${aa_loaded_before:-none}"
  echo "- Files in /etc/apparmor.d naming /usr/bin/bwrap or userns: ${aa_files:-none}"
  for t in "${aa_tried[@]}"; do echo "- $t"; done
  if [[ -n $aa_worked ]]; then
    echo
    echo "The profile that works:"
    echo
    echo '```'
    cat "$work/aa-$aa_worked"
    echo '```'
  fi
  echo
  echo "AppArmor messages in the kernel log during the attempts:"
  echo
  echo '```'
  echo "${aa_log:-none}"
  echo '```'
fi

# --- Details ------------------------------------------------------------------
echo
echo "### Details"
for i in "${!iso_labels[@]}"; do
  echo
  echo "${iso_labels[$i]}:"
  echo
  echo '```'
  head -40 "${iso_files[$i]}"
  echo '```'
done
for f in "$work"/noise-*.out; do
  echo
  echo "Noise $(basename "$f" .out):"
  echo
  echo '```'
  grep -v '^mem: ' "$f" | tail -15
  echo '```'
done
if [[ -s $work/podman-import.out ]]; then
  echo
  echo "podman import:"
  echo
  echo '```'
  tail -15 "$work/podman-import.out"
  echo '```'
fi
