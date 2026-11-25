#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# docs.sh writes docs/reference/, docs/llms.txt and docs/llms-full.txt (internal/docgen)
# from bin/bobr schema and the code. make docs runs make build first, for bin/bobr.
# It needs no database and no network.

set -eu

cd "$(dirname "$0")/.."

if [ ! -x bin/bobr ]; then
	echo "docs: no bin/bobr: run make docs, or make build first" >&2
	exit 1
fi

GO=$(./scripts/bootstrap-go.sh)
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
trap 'exit 130' INT TERM
bin/bobr schema >"$tmp"
GOTOOLCHAIN=local "$GO" run ./internal/docgen/cmd/docgen -root . -schema "$tmp"
