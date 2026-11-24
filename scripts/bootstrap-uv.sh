#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# bootstrap-uv.sh installs the pinned uv release into your home folder and
# prints the path of its uv binary. It installs nothing system-wide and does
# nothing when the pinned version is already there. uv runs the Python SDK's
# tools (scripts/uv.sh) and fetches the Python they need.
#
# Install folder: ${BOBR_UV_HOME:-$HOME/.local/share/bobr/uv/<version>}
#
# To move to a new uv release, copy the version and the four archive hashes
# from the release's .sha256 files on GitHub:
# https://github.com/astral-sh/uv/releases/download/<version>/<archive>.sha256

set -eu

UV_VERSION=0.13.9

case "$(uname -s)" in
Linux) os=unknown-linux-gnu ;;
Darwin) os=apple-darwin ;;
*)
	echo "bootstrap-uv: unsupported OS $(uname -s)" >&2
	exit 1
	;;
esac

case "$(uname -m)" in
x86_64 | amd64) arch=x86_64 ;;
aarch64 | arm64) arch=aarch64 ;;
*)
	echo "bootstrap-uv: unsupported CPU $(uname -m)" >&2
	exit 1
	;;
esac

case "$arch-$os" in
x86_64-unknown-linux-gnu) sha256=a7fbaff2b9a271d85c1bdb540941090fd1ce011797b4abeb48e4dcd39c2471d5 ;;
aarch64-unknown-linux-gnu) sha256=0797542018e541a9288855df555c8077eed06f7a47d206362030480e8ecc9f3d ;;
x86_64-apple-darwin) sha256=617a3211261b0fc739562f0071aa34e9739797c510208ede8e2977c30903d041 ;;
aarch64-apple-darwin) sha256=5aeca67f2283f75235de40d0bd9c0a5bbc5fce23b6d48b3bf9fa1b2db08382ca ;;
esac

dest=${BOBR_UV_HOME:-$HOME/.local/share/bobr/uv/$UV_VERSION}
uvbin=$dest/uv

installed() {
	[ -x "$uvbin" ] && [ "$("$uvbin" --version 2>/dev/null | cut -d ' ' -f 2)" = "$UV_VERSION" ]
}

if installed; then
	echo "$uvbin"
	exit 0
fi

if [ -e "$dest" ]; then
	echo "bootstrap-uv: $dest exists but does not hold uv $UV_VERSION; remove it and run again" >&2
	exit 1
fi

name=uv-$arch-$os
archive=$name.tar.gz
parent=$(dirname "$dest")
mkdir -p "$parent"
tmp=$(mktemp -d "$parent/.bootstrap-uv.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM

url=https://github.com/astral-sh/uv/releases/download/$UV_VERSION/$archive
echo "bootstrap-uv: downloading $archive" >&2
if command -v curl >/dev/null 2>&1; then
	curl -fsSL --retry 3 -o "$tmp/$archive" "$url"
elif command -v wget >/dev/null 2>&1; then
	wget -q -O "$tmp/$archive" "$url"
else
	echo "bootstrap-uv: needs curl or wget" >&2
	exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
	got=$(sha256sum "$tmp/$archive" | cut -d ' ' -f 1)
else
	got=$(shasum -a 256 "$tmp/$archive" | cut -d ' ' -f 1)
fi
if [ "$got" != "$sha256" ]; then
	echo "bootstrap-uv: checksum mismatch for $archive: got $got, want $sha256" >&2
	exit 1
fi

tar -xzf "$tmp/$archive" -C "$tmp"

# Another run may have finished first; keep its copy.
if ! installed; then
	mv "$tmp/$name" "$dest"
fi
if ! installed; then
	echo "bootstrap-uv: install into $dest failed" >&2
	exit 1
fi

echo "bootstrap-uv: installed uv $UV_VERSION in $dest" >&2
echo "$uvbin"
