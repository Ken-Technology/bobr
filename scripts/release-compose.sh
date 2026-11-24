#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# release-compose.sh prints compose.yaml for a release: each run of lines from
# a "# release:" marker to "# end release", which build the image from the
# checkout, becomes one line that names the published image (bobr's service
# and the fake vendor's both run it). Nothing else changes.
#
#   scripts/release-compose.sh ghcr.io/<owner>/bobr@sha256:<digest> > dist/compose.yaml

set -eu

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
	echo "usage: $0 <image-ref>" >&2
	exit 2
fi

cd "$(dirname "$0")/.."

awk -v image="$1" '
/^[[:space:]]*# release:/ { print "    image: " image; found = 1; skip = 1; next }
skip && /^[[:space:]]*# end release/ { skip = 0; next }
!skip { print }
END {
	if (!found || skip) {
		print "release-compose: compose.yaml lacks the \"# release:\" and \"# end release\" markers" > "/dev/stderr"
		exit 1
	}
}
' compose.yaml
