#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# check-workflow-runners.sh lists every runs-on: line in .github/workflows/*.yml
# that lacks the fork guard, and exits 1 when there is one. A pull request from a
# fork must never reach a self-hosted runner, so each job picks its runner as:
#
#   runs-on: ${{ github.event.pull_request.head.repo.fork && 'ubuntu-latest' || fromJSON(vars.BOBR_CI_RUNNER || '"ubuntu-latest"') }}
#
# On a push, a tag or a manual run the first part is empty, so the repository
# variable still picks the runner.

set -eu

cd "$(dirname "$0")/.."

guard="github.event.pull_request.head.repo.fork && 'ubuntu-latest' ||"

out=$(grep -nE '^[[:space:]]*runs-on:' .github/workflows/*.yml | grep -vF "$guard" || true)
if [ -n "$out" ]; then
	echo "runs-on without the fork guard ($guard):"
	printf '%s\n' "$out" | sed 's/^/  /'
	exit 1
fi
