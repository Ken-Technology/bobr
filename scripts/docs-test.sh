#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# docs-test.sh runs every test: demo page of docs/, or only PAGE, each on a fresh
# demo stack: a bobr and a fake vendor of its own, on a fresh database of the test
# Postgres, with the demo data. With COMPOSE=1 it boots nothing: the page's setup
# blocks bring the compose stack up (scripts/demo.sh up) on two free ports of this
# machine, and scripts/demo.sh down takes it down after the page. make docs-test
# builds bin/ first and passes BOBR_TEST_DATABASE_URL. The pages run in the Go test
# TestDocPages (internal/doctest), because a throwaway test database needs a
# testing.TB.

set -eu

cd "$(dirname "$0")/.."

if [ -n "${PAGE:-}" ] && [ ! -f "$PAGE" ]; then
	echo "docs-test: $PAGE does not exist" >&2
	exit 1
fi

go=$(scripts/bootstrap-go.sh)
export GOTOOLCHAIN=local BOBR_DOCTEST=1 BOBR_DOCTEST_PAGE="${PAGE:-}" BOBR_DOCTEST_COMPOSE="${COMPOSE:-}"
exec "$go" test -count=1 -v -timeout 60m -run '^TestDocPages$' ./internal/doctest/
