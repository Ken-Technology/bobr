#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# bootstrap-go.sh installs the pinned Go toolchain into your home folder and
# prints the path of its go binary. It installs nothing system-wide and does
# nothing when the pinned version is already there.
#
# Install folder: ${BOBR_GO_HOME:-$HOME/.local/share/bobr/go/<version>}
#
# To move to a new Go release, copy the version and the archive hashes from
# https://go.dev/dl/?mode=json, and set the same version in the go line of
# go.mod (it has no toolchain line: go mod tidy drops one equal to the go line).

set -eu

GO_VERSION=1.27.4

case "$(uname -s)" in
Linux) os=linux ;;
Darwin) os=darwin ;;
*)
	echo "bootstrap-go: unsupported OS $(uname -s)" >&2
	exit 1
	;;
esac

case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*)
	echo "bootstrap-go: unsupported CPU $(uname -m)" >&2
	exit 1
	;;
esac

case "$os-$arch" in
linux-amd64) sha256=7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840 ;;
linux-arm64) sha256=3392582988a273a87ab5043ee1b2c9c17a2c3c00580bf9326c47a2e0aaaeac92 ;;
darwin-amd64) sha256=2b799377704ef12db39bd254995d5c348c9cc8d86562ca817724390e56c38f43 ;;
darwin-arm64) sha256=91a44a2b8a716600ad94a4f143e156116620db8828086a6e3602291be9bd0bb4 ;;
esac

dest=${BOBR_GO_HOME:-$HOME/.local/share/bobr/go/$GO_VERSION}
gobin=$dest/bin/go

installed() {
	[ -x "$gobin" ] && [ -f "$dest/VERSION" ] && [ "$(head -n 1 "$dest/VERSION")" = "go$GO_VERSION" ]
}

if installed; then
	echo "$gobin"
	exit 0
fi

if [ -e "$dest" ]; then
	echo "bootstrap-go: $dest exists but does not hold go$GO_VERSION; remove it and run again" >&2
	exit 1
fi

archive=go$GO_VERSION.$os-$arch.tar.gz
parent=$(dirname "$dest")
mkdir -p "$parent"
tmp=$(mktemp -d "$parent/.bootstrap-go.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM

echo "bootstrap-go: downloading $archive" >&2
if command -v curl >/dev/null 2>&1; then
	curl -fsSL --retry 3 -o "$tmp/$archive" "https://go.dev/dl/$archive"
elif command -v wget >/dev/null 2>&1; then
	wget -q -O "$tmp/$archive" "https://go.dev/dl/$archive"
else
	echo "bootstrap-go: needs curl or wget" >&2
	exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
	got=$(sha256sum "$tmp/$archive" | cut -d ' ' -f 1)
else
	got=$(shasum -a 256 "$tmp/$archive" | cut -d ' ' -f 1)
fi
if [ "$got" != "$sha256" ]; then
	echo "bootstrap-go: checksum mismatch for $archive: got $got, want $sha256" >&2
	exit 1
fi

tar -xzf "$tmp/$archive" -C "$tmp"

# Another run may have finished first; keep its copy.
if ! installed; then
	mv "$tmp/go" "$dest"
fi
if ! installed; then
	echo "bootstrap-go: install into $dest failed" >&2
	exit 1
fi

echo "bootstrap-go: installed go$GO_VERSION in $dest" >&2
echo "$gobin"
