#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# On a new server as root: from where Podman takes the catalogue's images.
set -u
. /etc/os-release; echo "$PRETTY_NAME"
cat /etc/containers/registries.conf.d/ik.conf
if command -v dnf >/dev/null; then dnf install -yq podman >/dev/null; else apt-get update -q >/dev/null; DEBIAN_FRONTEND=noninteractive apt-get install -yq podman >/dev/null; fi
podman --version; ls /etc/containers/registries.conf.d
for image in public.ecr.aws/docker/library/postgres:17-alpine public.ecr.aws/docker/library/mysql:8.4; do
	echo "== $image"; s=$SECONDS
	timeout 200 podman --log-level=debug pull "$image" >/tmp/out 2>/tmp/err; echo "exit $? after $((SECONDS - s)) s: $(tail -n 1 /tmp/out)"
	grep -oE 'Trying to access \\?"[^"\\]*|toomanyrequests[^"]*' /tmp/err | sort | uniq -c
done
podman images --digests
echo "== without the mirror"
mv /etc/containers/registries.conf.d/ik.conf /root/
s=$SECONDS; timeout 200 podman pull public.ecr.aws/docker/library/nginx:1.29-alpine 2>&1 | tail -n 2 | cut -c1-300; echo "after $((SECONDS - s)) s"
