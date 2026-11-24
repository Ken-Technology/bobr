#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# release-binaries.sh builds bobr for Linux and macOS, on amd64 and arm64, with
# the Go from scripts/bootstrap-go.sh, and packs each build as
# bobr_<version>_<os>_<arch>.tar.gz in <out-dir>: bobr and fakevendor (the fake
# vendor, for a first call with no vendor account) at the top, with LICENSE,
# THIRD_PARTY_NOTICES, README.md and NOTICE when the repo has one. checksums.txt
# in <out-dir> lists the SHA-256 of every archive, as sha256sum writes it.
#
#   scripts/release-binaries.sh 1.2.3 dist
#
# The binaries embed whatever web/static holds, so build the web app first.

set -eu

if [ "$#" -ne 2 ]; then
	echo "usage: $0 <version> <out-dir>" >&2
	exit 2
fi
version=$1
case "$version" in
'' | *[!0-9A-Za-z.+_-]*)
	echo "release-binaries: version must be letters, digits, '.', '+', '_' or '-', not '$version'" >&2
	exit 2
	;;
esac
mkdir -p "$2"
out=$(cd "$2" && pwd)

cd "$(dirname "$0")/.."
go=$(./scripts/bootstrap-go.sh)

work=$(mktemp -d "${TMPDIR:-/tmp}/bobr-release.XXXXXX")
trap 'rm -rf "$work"' EXIT INT TERM

files="bobr fakevendor LICENSE THIRD_PARTY_NOTICES README.md"
if [ -f NOTICE ]; then
	files="$files NOTICE"
fi

archives=
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	os=${target%/*}
	arch=${target#*/}
	name=bobr_${version}_${os}_${arch}
	dir=$work/$name
	mkdir -p "$dir"
	echo "release-binaries: building $name.tar.gz" >&2
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOTOOLCHAIN=local \
		"$go" build -trimpath -ldflags "-s -w -X main.version=$version" -o "$dir/bobr" ./cmd/bobr
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOTOOLCHAIN=local \
		"$go" build -trimpath -ldflags "-s -w" -o "$dir/fakevendor" ./internal/fakevendor/cmd/fakevendor
	for f in $files; do
		case $f in
		bobr | fakevendor) ;;
		*) cp "$f" "$dir/" ;;
		esac
	done
	# $files holds no spaces: split it into the archive's entries.
	# shellcheck disable=SC2086
	tar -czf "$out/$name.tar.gz" -C "$dir" $files
	archives="$archives $name.tar.gz"
done

cd "$out"
# shellcheck disable=SC2086
if command -v sha256sum >/dev/null 2>&1; then
	sha256sum $archives >checksums.txt
else
	shasum -a 256 $archives >checksums.txt
fi
echo "release-binaries: wrote$archives and checksums.txt to $out" >&2
