#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Runs after the package is installed or upgraded (deb and rpm).
# Services are not enabled here: the setup wizard enables them.
set -e
if command -v systemd-sysusers >/dev/null 2>&1; then
  systemd-sysusers innkeeper.conf
fi
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  # Restart after an upgrade; does nothing if the service is not running.
  systemctl try-restart innkeeper-core.service >/dev/null 2>&1 || true
fi
