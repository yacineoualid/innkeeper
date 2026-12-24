#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Written by innkeeper-agent (ADR-0031): what its script needs in the initramfs.
if [ "$1" = prereqs ]; then exit 0; fi
# shellcheck disable=SC1091 # it is there where this runs
. /usr/share/initramfs-tools/hook-functions
copy_exec /sbin/tune2fs /sbin
copy_exec /sbin/e2fsck /sbin
manual_add_modules quota_v2
