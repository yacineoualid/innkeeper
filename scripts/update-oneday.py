#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Fetches the newest list of domains for email addresses that last a day (internal/oneday)."""

import hashlib
import io
import json
import pathlib
import re
import tarfile
import urllib.request

here = pathlib.Path(__file__).resolve().parent.parent / "internal" / "oneday"


def get(url):
    with urllib.request.urlopen(url, timeout=60) as answer:
        return answer.read()


about = json.loads(get("https://pypi.org/pypi/disposable-email-domains/json"))
version = about["info"]["version"]
source = next(u for u in about["urls"] if u["packagetype"] == "sdist")
archive = get(source["url"])
if hashlib.sha256(archive).hexdigest() != source["digests"]["sha256"]:
    raise SystemExit("the archive is not the one that was announced")
with tarfile.open(fileobj=io.BytesIO(archive)) as tar:
    name = next(n for n in tar.getnames() if n.endswith("/source_data/disposable_email_blocklist.conf"))
    text = tar.extractfile(name).read().decode()

new = {line.strip().lower() for line in text.splitlines() if line.strip()}
if len(new) < 10_000 or not all(re.fullmatch(r"[a-z0-9.-]+\.[a-z0-9-]+", d) for d in new):
    raise SystemExit("this does not look like a list of domains")
old = set((here / "domains.txt").read_text().split())
(here / "domains.txt").write_text("\n".join(sorted(new)) + "\n")
readme = here / "README.md"
readme.write_text(re.sub(r"\(version [0-9.]+\)", f"(version {version})", readme.read_text()))
print(f"version {version}: {len(new)} domains, {len(new - old)} new, {len(old - new)} gone")
