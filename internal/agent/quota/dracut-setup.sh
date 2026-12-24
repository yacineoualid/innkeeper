#!/usr/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Written by innkeeper-agent (ADR-0031): its script in dracut's initramfs.
check() { return 0; }
depends() { echo fs-lib; }
installkernel() { hostonly='' instmods quota_v2; }
install() {
	inst_multiple tune2fs e2fsck grep modprobe
	# shellcheck disable=SC2154 # dracut sets it
	inst_hook pre-mount 50 "$moddir/innkeeper-quota.sh"
}
