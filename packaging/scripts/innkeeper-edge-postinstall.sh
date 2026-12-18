#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Runs after the package is installed or upgraded (deb and rpm). The
# installer enables the service on servers with the edge role.
set -e
if command -v systemd-sysusers >/dev/null 2>&1; then
  systemd-sysusers innkeeper-edge.conf
fi
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  # Restart after an upgrade; does nothing if the service is not running.
  systemctl try-restart innkeeper-edge.service >/dev/null 2>&1 || true
fi
