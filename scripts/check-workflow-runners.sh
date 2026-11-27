#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# check-workflow-runners.sh lists every runs-on: line in .github/workflows/*.yml
# that lacks the fork guard, and exits 1 when there is one. A pull request from a
# fork must never reach a self-hosted runner, so each job picks its runner as:
#
#   runs-on: ${{ github.event.pull_request && github.event.pull_request.head.repo.full_name != github.repository && 'ubuntu-latest' || fromJSON(vars.BOBR_CI_RUNNER || '"ubuntu-latest"') }}
#
# A pull request from another repository gets ubuntu-latest, a fork that was
# deleted too: its head repo is null, which is not this repository's name. On a
# push, a tag or a manual run there is no pull request, so the repository
# variable picks the runner. A job may also name the hosted runner alone:
#
#   runs-on: ubuntu-latest

set -eu

cd "$(dirname "$0")/.."

guard="github.event.pull_request && github.event.pull_request.head.repo.full_name != github.repository && 'ubuntu-latest' ||"

out=$(grep -nHE '^[[:space:]]*runs-on:' .github/workflows/*.yml | grep -vF "$guard" |
	grep -vE '^[^:]*:[0-9]+:[[:space:]]*runs-on:[[:space:]]*ubuntu-latest[[:space:]]*(#.*)?$' || true)
if [ -n "$out" ]; then
	echo "runs-on without the fork guard ($guard):"
	printf '%s\n' "$out" | sed 's/^/  /'
	exit 1
fi
