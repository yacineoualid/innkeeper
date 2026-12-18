#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Stops the service when the package is removed, but not during an upgrade.
# deb passes "remove"; rpm passes the number of versions left (0 on removal).
set -e
case "$1" in
  remove | 0)
    if [ -d /run/systemd/system ]; then
      systemctl disable --now innkeeperd.service >/dev/null 2>&1 || true
    fi
    if [ -f /etc/apparmor.d/innkeeper-cage ] && command -v apparmor_parser >/dev/null 2>&1; then
      apparmor_parser -R /etc/apparmor.d/innkeeper-cage >/dev/null 2>&1 || true
    fi
    ;;
esac
