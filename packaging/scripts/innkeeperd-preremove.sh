#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Stops the service when the package is removed, but not during an upgrade.
# deb passes "remove"; rpm passes the number of versions left (0 on removal).
set -e
case "$1" in
  remove | 0)
    if [ -d /run/systemd/system ]; then
      systemctl disable --now innkeeperd.service innkeeper-mail.service innkeeper-filter.socket innkeeper-filter.service innkeeper-ftp.socket innkeeper-ftp.service >/dev/null 2>&1 || true
    fi
    if [ -f /etc/apparmor.d/innkeeper-cage ] && command -v apparmor_parser >/dev/null 2>&1; then
      apparmor_parser -R /etc/apparmor.d/innkeeper-cage >/dev/null 2>&1 || true
    fi
    # The limit on all projects together (ADR-0035).
    if [ -f /etc/systemd/system/user.slice.d/50-innkeeper.conf ]; then
      rm -f /etc/systemd/system/user.slice.d/50-innkeeper.conf
      rmdir /etc/systemd/system/user.slice.d 2>/dev/null || true
      if [ -d /run/systemd/system ]; then
        systemctl daemon-reload >/dev/null 2>&1 || true
      fi
    fi
    # Accounts' SSH (ADR-0024): their login shell goes with the package.
    if [ -f /etc/shells ]; then
      sed -i '\#^/usr/libexec/innkeeper/ik-cage$#d' /etc/shells
    fi
    if [ -f /etc/ssh/sshd_config.d/00-innkeeper.conf ]; then
      rm -f /etc/ssh/sshd_config.d/00-innkeeper.conf
      if [ -d /run/systemd/system ]; then
        systemctl try-reload-or-restart ssh.service sshd.service >/dev/null 2>&1 || true
      fi
    fi
    ;;
esac
