#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Has the papers of bills judged by programs that others wrote (ADR-0047, decision 10):
# Mustang knows the rules of EN 16931 and Factur-X, and has veraPDF inside, which knows
# those of PDF/A. Needs Java.
#
# usage: scripts/check-papers.sh [FOLDER]   (where the papers and the program go)
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

version=2.27.0
sum=b1e6b4acc5ff0ea9458d3c57f21291f2614560a10e9ac9bb47df826b5b7641b0
folder=${1:-$(mktemp -d)}
mkdir -p "$folder/papers"
jar=$folder/mustang-$version.jar

if [ ! -f "$jar" ]; then
  # Maven Central refuses machines that share an address with too many others, such as those of
  # GitHub. Its mirror has the same files, and the checksum says so.
  for from in https://repo1.maven.org/maven2 https://maven-central.storage-download.googleapis.com/maven2; do
    curl -fsSL --retry 2 -o "$jar.part" "$from/org/mustangproject/Mustang-CLI/$version/Mustang-CLI-$version.jar" && break
  done
  echo "$sum  $jar.part" | sha256sum --check --quiet
  mv "$jar.part" "$jar"
fi

INNKEEPER_TEST_PAPERS=$folder/papers go test -count=1 -run '^TestPapers$' ./internal/billing/paper/

# judge says on one line what the programs think of a file: of the PDF, of the data in it, and
# of both.
judge() {
  java -jar "$jar" --action validate --source "$1" 2>/dev/null >"$1.report" || true
  echo "$(basename "$1") $(grep -o '<summary status="[a-z]*"' "$1.report" | cut -d'"' -f2 | tr '\n' ' ')"
}
export -f judge
export jar
# shellcheck disable=SC2016 # the inner shell expands it
results=$(find "$folder/papers" -name '*.pdf' | sort | xargs -P 2 -I{} bash -c 'judge "$1"' _ {})
echo "$results"

papers=$(find "$folder/papers" -name '*.pdf' | wc -l)
good=$(grep -c ' valid valid valid $' <<<"$results" || true)
if [ "$papers" -eq 0 ] || [ "$good" -ne "$papers" ]; then
  grep -h '<error\|<exception' "$folder"/papers/*.report | sed 's/^ */  /' | cut -c1-500 >&2 || true
  echo "$good of $papers papers are good" >&2
  exit 1
fi

# And one that is wrong, as a judge who takes all is none.
sed 's/<ram:GrandTotalAmount>[0-9.]*/<ram:GrandTotalAmount>1.23/' "$folder/papers/home.xml" >"$folder/wrong.xml"
said=$(java -jar "$jar" --action validate --source "$folder/wrong.xml" 2>/dev/null || true)
if ! grep -q '\[BR-CO-15\]' <<<"$said"; then
  echo "a bill whose sum is wrong was taken for a good one" >&2
  exit 1
fi
echo "all $papers papers are good"
