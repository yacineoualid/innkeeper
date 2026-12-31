#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Gathers the files of a release (ADR-0015):
#
#   packaging/release/assemble.sh VERSION OUT_DIR IN_DIR...
#
# copies the twelve packages of VERSION and its SBOM from the IN_DIRs, and
# install.sh and setup.example.yaml from the source tree, into OUT_DIR, then
# writes SHA256SUMS there. It stops if a file is missing, is there twice or
# has another version. The release workflow signs SHA256SUMS afterwards.
#
# The files get the names that they have on GitHub: there, a "~" becomes a "."
# when a file is uploaded. SHA256SUMS has to say the same, as the installer and
# the updater fetch what it names.

set -euo pipefail
export LC_ALL=C

die() {
	printf 'assemble.sh: %s\n' "$*" >&2
	exit 1
}

if (($# < 3)); then
	echo "usage: assemble.sh VERSION OUT_DIR IN_DIR..." >&2
	exit 2
fi
version=$1
out=$2
shift 2
inputs=("$@")
install_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")/../install" && pwd)

# nFPM writes a pre-release version such as 0.2.0-rc.1 as 0.2.0~rc.1.
deb_version=${version/-/\~}

# find_one PATTERN prints the one file like PATTERN in the input folders.
find_one() {
	local matches=() dir file
	shopt -s nullglob
	for dir in "${inputs[@]}"; do
		for file in "$dir"/$1; do
			if [[ -e $file ]]; then matches+=("$file"); fi
		done
	done
	shopt -u nullglob
	case ${#matches[@]} in
	0) die "no file like $1 in ${inputs[*]}" ;;
	1) printf '%s\n' "${matches[0]}" ;;
	*) die "several files like $1: ${matches[*]##*/}; remove the old ones" ;;
	esac
}

mkdir -p -- "$out"
[[ -z $(ls -A -- "$out") ]] || die "$out is not empty"

files=()
for pkg in innkeeper innkeeper-agent innkeeper-edge; do
	for arch in amd64:x86_64 arm64:aarch64; do
		deb=$(find_one "${pkg}_*_${arch%:*}.deb")
		# The rpm comes from the same build; the deb's name shows its version.
		[[ ${deb##*/} == "${pkg}_${deb_version}_${arch%:*}.deb" ]] ||
			die "${deb##*/} is not version $version"
		rpm=$(find_one "${pkg}-[0-9]*.${arch#*:}.rpm")
		files+=("$deb" "$rpm")
	done
done
sbom=$(find_one "innkeeper-$version.spdx.json")
files+=("$sbom")
files+=("$install_dir/install.sh" "$install_dir/setup.example.yaml")

for file in "${files[@]}"; do
	name=${file##*/}
	name=${name//\~/.}
	# GitHub would change anything else, too.
	[[ $name =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || die "$name would have another name on GitHub"
	[[ ! -e $out/$name ]] || die "two files would be $name"
	cp -- "$file" "$out/$name"
done
cd -- "$out"
names=(*)
sha256sum -- "${names[@]}" >SHA256SUMS
printf 'Release %s in %s:\n' "$version" "$out"
printf '  %s\n' "${names[@]}" SHA256SUMS
