#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Runs after the package is installed or upgraded (deb and rpm).
# Services are not enabled here: the setup wizard enables them.
set -e
if command -v systemd-sysusers >/dev/null 2>&1; then
  systemd-sysusers innkeeper.conf
fi
# The settings file may hold a database password: root and the service only.
# `innkeeper-core setup-url` runs as the innkeeper user, so it needs the group.
if getent group innkeeper >/dev/null 2>&1; then
  chgrp innkeeper /etc/innkeeper/core.env
  chmod 0640 /etc/innkeeper/core.env
fi
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  # Restart after an upgrade; does nothing if the service is not running.
  systemctl try-restart innkeeper-core.service >/dev/null 2>&1 || true
fi
