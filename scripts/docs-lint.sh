#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# docs-lint.sh lints every docs page and skill against bin/bobr schema and the
# X-Bobr-* headers of internal/core/headers.go and internal/adapter/wire/types.go
# (internal/doclint). make docs-lint runs make docs and make build first. It
# exits 1 when the lint finds a problem.

set -eu

cd "$(dirname "$0")/.."

GO=$(./scripts/bootstrap-go.sh)
GOTOOLCHAIN=local exec "$GO" run ./internal/doclint/cmd/doclint -root .
