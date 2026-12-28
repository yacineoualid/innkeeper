#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""The few requests to a bucket that the server checks need (thief.sh, answers.sh).

    s3.py make             makes the bucket, which keeps old versions
    s3.py open             lets everybody read its files
    s3.py count            how many files it has
    s3.py files            what they are called
    s3.py empty            deletes all files, as somebody with the key can
    s3.py back-to SECONDS  deletes what was done since: versions of files, and
                           the marks that others were deleted

Its address and key are in S3_URL, S3_KEY_ID and S3_KEY.
"""

import datetime
import hashlib
import hmac
import json
import os
import ssl
import sys
import urllib.parse
import urllib.request
import xml.etree.ElementTree as xml

URL = urllib.parse.urlsplit(os.environ["S3_URL"])
KEY_ID, KEY = os.environ["S3_KEY_ID"], os.environ["S3_KEY"]
REGION = "us-east-1"
OPENER = urllib.request.build_opener(
    urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=ssl.create_default_context())
)


def ask(method, name="", query=None, body=b""):
    """Sends one request, signed with AWS's Signature Version 4."""
    path = URL.path + ("/" + urllib.parse.quote(name) if name else "")
    ask_for = "&".join(
        f"{urllib.parse.quote(k, safe='')}={urllib.parse.quote(v, safe='')}" for k, v in sorted((query or {}).items())
    )
    now = datetime.datetime.now(datetime.timezone.utc)
    stamp, day = now.strftime("%Y%m%dT%H%M%SZ"), now.strftime("%Y%m%d")
    digest = hashlib.sha256(body).hexdigest()
    signed = "host;x-amz-content-sha256;x-amz-date"
    canonical = "\n".join(
        [method, path, ask_for, "host:" + URL.netloc, "x-amz-content-sha256:" + digest, "x-amz-date:" + stamp, "", signed, digest]
    )
    scope = f"{day}/{REGION}/s3/aws4_request"
    key = ("AWS4" + KEY).encode()
    for part in (day, REGION, "s3", "aws4_request"):
        key = hmac.new(key, part.encode(), hashlib.sha256).digest()
    text = "\n".join(["AWS4-HMAC-SHA256", stamp, scope, hashlib.sha256(canonical.encode()).hexdigest()])
    signature = hmac.new(key, text.encode(), hashlib.sha256).hexdigest()
    request = urllib.request.Request(f"{URL.scheme}://{URL.netloc}{path}?{ask_for}", method=method, data=body or None)
    request.add_header("x-amz-content-sha256", digest)
    request.add_header("x-amz-date", stamp)
    request.add_header(
        "Authorization", f"AWS4-HMAC-SHA256 Credential={KEY_ID}/{scope}, SignedHeaders={signed}, Signature={signature}"
    )
    with OPENER.open(request, timeout=30) as answer:
        return answer.read()


def entries(query, tags):
    """All that a list has under some tags, each as a dictionary."""
    query = dict(query)
    while True:
        root = xml.fromstring(ask("GET", query=query))
        plain = lambda e: e.tag.rsplit("}", 1)[-1]  # noqa: E731
        fields = {plain(e): e.text or "" for e in root}
        for e in root:
            if plain(e) in tags:
                yield {"": plain(e), **{plain(c): c.text or "" for c in e}}
        if fields.get("IsTruncated") != "true":
            return
        if "versions" in query:
            query.update({"key-marker": fields["NextKeyMarker"], "version-id-marker": fields["NextVersionIdMarker"]})
        else:
            query["continuation-token"] = fields["NextContinuationToken"]


def files():
    return [e["Key"] for e in entries({"list-type": "2"}, {"Contents"})]


def main(args):
    if args == ["make"]:
        ask("PUT")
        ask("PUT", query={"versioning": ""}, body=b"<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>")
    elif args == ["open"]:
        rule = {"Effect": "Allow", "Principal": "*", "Action": "s3:GetObject", "Resource": f"arn:aws:s3:::{URL.path.strip('/')}/*"}
        ask("PUT", query={"policy": ""}, body=json.dumps({"Version": "2012-10-17", "Statement": [rule]}).encode())
    elif args == ["count"]:
        print(len(files()))
    elif args == ["files"]:
        print(*sorted(files()))
    elif args == ["empty"]:
        for name in files():
            ask("DELETE", name)
    elif len(args) == 2 and args[0] == "back-to":
        since = datetime.datetime.fromtimestamp(int(args[1]), datetime.timezone.utc)
        for e in list(entries({"versions": ""}, {"Version", "DeleteMarker"})):
            at = datetime.datetime.fromisoformat(e["LastModified"].replace("Z", "+00:00"))
            if at >= since:
                ask("DELETE", e["Key"], {"versionId": e["VersionId"]})
    else:
        sys.exit(__doc__)


main(sys.argv[1:])
