#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Packs the module for WHMCS (ADR-0065, docs/admin/whmcs.md):
#
#   packaging/release/whmcs.sh VERSION OUT_DIR
#
# writes OUT_DIR/innkeeper-whmcs-VERSION.zip, to be unpacked in the folder of WHMCS. The same
# source gives the same file.

set -euo pipefail
if (($# != 2)) || [[ ! $1 =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]]; then
	echo "usage: whmcs.sh VERSION OUT_DIR" >&2
	exit 2
fi
source=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../integrations" && pwd)
mkdir -p -- "$2"
python3 -I - "$1" "$2/innkeeper-whmcs-$1.zip" "$source" <<'PYTHON'
import pathlib
import sys
import zipfile

version, out, source = sys.argv[1], sys.argv[2], pathlib.Path(sys.argv[3])
module = pathlib.PurePosixPath("modules/servers/innkeeper")
files = {str(module / "LICENSE"): (source / "LICENSE").read_bytes()}
for name in ("clientarea.tpl", "innkeeper.php", "whmcs.json"):
    files[str(module / name)] = (source / "whmcs" / module / name).read_bytes()
main = str(module / "innkeeper.php")
was, now = b"INNKEEPER_MODULE_VERSION = '0.0.0'", f"INNKEEPER_MODULE_VERSION = '{version}'".encode()
if files[main].count(was) != 1:
    sys.exit("whmcs.sh: innkeeper.php does not say its version once")
files[main] = files[main].replace(was, now)
with zipfile.ZipFile(out, "x", zipfile.ZIP_DEFLATED) as z:
    for name, content in sorted(files.items()):
        entry = zipfile.ZipInfo(name, (2020, 1, 1, 0, 0, 0))
        entry.external_attr = 0o100644 << 16
        entry.compress_type = zipfile.ZIP_DEFLATED
        z.writestr(entry, content)
PYTHON
