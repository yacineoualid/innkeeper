#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Makes releases for the check of updates (ADR-0033, updates.sh), from this
# checkout, whose packages `make package` has built in DIST:
#
#   releases.sh DIST       DIST/releases gets a folder for each of
#
#     this commit's version   the way back
#     99.0.1                  a good one, which changes the database
#     99.0.2                  the packages of 99.0.1, and a signature that was made for
#                             99.0.1: a forged one
#     99.0.3                  its second change of the database fails, so its
#                             control plane never starts
#
# They are signed by an authority of their own (releases/main.go). A server
# trusts it only if root writes so into /etc/innkeeper/update.json.
set -euo pipefail

(($# == 1)) || {
	sed -n '5,17p' "$0" >&2
	exit 2
}
cd "$(dirname "$0")/../.."
dist=$1 arch=amd64
module=$(go list -m)
out=$dist/releases
version=$(make -s version)
mkdir -p "$out"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# describe FOLDER VERSION adds what every release has besides its packages.
describe() {
	cp packaging/install/install.sh "$1/"
	cat >"$1/release.json" <<EOF
{"version": "$2", "date": "2026-12-25", "from": "0.0.0-dev",
 "changes": [{"kind": "feature", "text": "A release for the server checks"}],
 "security": [{"version": "$2", "text": "It is only a check"}]}
EOF
}

# The migrations go into the build beside those of the checkout, which stays as
# it is.
last=$(find internal/store/migrations -name '[0-9]*.sql' -printf '%f\n' | sort | tail -n 1)
number=$((10#${last%%_*}))
migration() {
	printf -- '-- +goose Up\n%s;\n-- +goose Down\nSELECT 1;\n' "$2" >"$work/$1.sql"
}
migration first 'CREATE TABLE server_check (x int)'
migration second 'CREATE TABLE server_check_fails (x int REFERENCES nothing_like_that (x))'
path() { printf '%s/internal/store/migrations/%05d_server_check_%s.sql' "$PWD" "$1" "$2"; }

# build VERSION OVERLAY builds all packages of a version.
build() {
	local folder=$out/v$1 bin=$work/$1 pkg fmt
	mkdir -p "$folder" "$bin"
	printf '%s' "$2" >"$work/overlay.json"
	CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -tags webui -trimpath -overlay "$work/overlay.json" \
		-ldflags "-s -w -X $module/internal/version.Version=$1" -o "$bin/" ./cmd/...
	for pkg in innkeeper-agent innkeeper-edge innkeeper; do
		sed "s|\${BIN_DIR}|$bin|g" "packaging/nfpm/$pkg.yaml" >"$work/$pkg.yaml"
		for fmt in deb rpm; do
			VERSION=$1 ARCH=$arch .bin/nfpm package --config "$work/$pkg.yaml" --packager "$fmt" --target "$folder/" >/dev/null
		done
	done
	describe "$folder" "$1"
}

mkdir -p "$out/v$version"
cp "$dist"/innkeeper*.deb "$dist"/innkeeper*.rpm "$out/v$version/"
describe "$out/v$version" "$version"
build 99.0.1 "{\"Replace\": {\"$(path $((number + 1)) first)\": \"$work/first.sql\"}}"
build 99.0.3 "{\"Replace\": {\"$(path $((number + 1)) first)\": \"$work/first.sql\", \"$(path $((number + 2)) second)\": \"$work/second.sql\"}}"
cp -r "$out/v99.0.1" "$out/v99.0.2=v99.0.1"
describe "$out/v99.0.2=v99.0.1" 99.0.2
go run ./test/server/releases "$out"
echo "$version" >"$out/version"
ls "$out"
