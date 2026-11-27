#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# check-openapi-enums.sh lists every line of api/openapi.yaml that writes an enum
# in flow style (enum: [a, b, c], enum:[a], or a [ on the line after enum:), and
# exits 1 when there is one. Each enum lists one value per line, so two branches
# that each add a value to the same enum merge cleanly:
#
#   enum:
#     - vendor
#     - model
#
# It exits 2 when it cannot read api/openapi.yaml.

set -eu

cd "$(dirname "$0")/.."

out=$(awk '
	/enum:[ \t]*\[/ || (bare && /^[ \t]*\[/) { print FNR ":" $0 }
	{ bare = ($0 ~ /enum:[ \t]*$/) }
' api/openapi.yaml)
if [ -n "$out" ]; then
	echo "api/openapi.yaml: write each enum value on its own line:"
	printf '%s\n' "$out" | sed 's/^/  /'
	exit 1
fi
