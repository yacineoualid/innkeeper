#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Runs after the package is installed or upgraded (deb and rpm).
# Services are not enabled here: the setup wizard enables them.
set -e
# The web servers' group, before the agent gives homes to it, the
# accounts' group and the database tools' user.
if command -v systemd-sysusers >/dev/null 2>&1; then
  systemd-sysusers innkeeper-agent.conf
fi
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  # Restart after an upgrade; does nothing if the service is not running.
  systemctl try-restart innkeeperd.service >/dev/null 2>&1 || true
  # Postfix waits for it.
  systemctl try-restart innkeeper-mail.service >/dev/null 2>&1 || true
  # Whoever is connected signs in again.
  systemctl try-restart innkeeper-ftp.service >/dev/null 2>&1 || true
  # The next question starts it again.
  systemctl stop innkeeper-filter.service >/dev/null 2>&1 || true
fi
# The cage's AppArmor profile (deb only), where AppArmor runs.
profile=/etc/apparmor.d/innkeeper-cage
if [ -f "$profile" ] && [ -d /sys/kernel/security/apparmor ] && command -v apparmor_parser >/dev/null 2>&1; then
  apparmor_parser -r -W "$profile" >/dev/null 2>&1 ||
    echo "innkeeper-agent: could not load $profile; shells and SFTP will not work until it loads" >&2
fi
# The cage is every account's login shell (ADR-0024).
if ! grep -qx /usr/libexec/innkeeper/ik-cage /etc/shells 2>/dev/null; then
  echo /usr/libexec/innkeeper/ik-cage >>/etc/shells
fi
