#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# skill-trial.sh runs AGENT on skills/trials/$SKILL.md against the demo: a fresh
# bobr and fake vendor on a new database of the test Postgres, with the demo data,
# then the agent on the trial's task with a change key, then the checks on the
# server (internal/skilltrial). make skill-trial builds bin/ first, and SKILL and
# AGENT reach this script through the environment:
#
#   make skill-trial SKILL=bobr AGENT="claude -p"
#
# AGENT runs on the subscription it is signed in to: the trial removes every
# *_API_KEY and *_AUTH_TOKEN variable from its environment. It exits 0 when every
# check passed, 1 when one failed, and 2 when the trial could not run.
#
# Codex reads the project's .codex/config.toml only in a folder the person
# trusts, so before a release give it the same settings as flags:
#
#   make skill-trial SKILL=bobr AGENT="codex exec -s workspace-write -c sandbox_workspace_write.network_access=true"

set -eu

cd "$(dirname "$0")/.."

if [ -z "${SKILL:-}" ] || [ -z "${AGENT:-}" ]; then
	echo 'usage: make skill-trial SKILL=<name> AGENT="<agent command, like claude -p, codex exec or opencode run>"' >&2
	exit 2
fi

# The test Postgres, found the way the Makefile's test targets find it.
if [ -z "${BOBR_TEST_DATABASE_URL:-}" ]; then
	make -s test-db >&2
	name=${BOBR_TEST_PG_NAME:-bobr-test-pg}
	if [ "${BOBR_TEST_PG_SOCKET:-}" = 1 ]; then
		dir=$(docker container inspect -f '{{range .Mounts}}{{if eq .Destination "/var/run/postgresql"}}{{.Source}}{{end}}{{end}}' "$name" 2>/dev/null || true)
		dir=${dir:-${BOBR_TEST_PG_SOCKET_DIR:-/tmp/$name-$(id -u)}}
		BOBR_TEST_DATABASE_URL="postgres://postgres:bobr@/postgres?host=$dir&sslmode=disable"
	else
		port=$(docker port "$name" 5432/tcp 2>/dev/null | sed -n '1s/.*://p' || true)
		BOBR_TEST_DATABASE_URL="postgres://postgres:bobr@127.0.0.1:${port:-${BOBR_TEST_PG_PORT:-54329}}/postgres?sslmode=disable"
	fi
fi
export BOBR_TEST_DATABASE_URL

GO=$(scripts/bootstrap-go.sh)
export GOTOOLCHAIN=local
# Built, not go run, so the trial's exit code and a signal sent to this script reach the trial itself.
"$GO" build -o bin/skilltrial ./internal/skilltrial/cmd/skilltrial
exec bin/skilltrial -skill "$SKILL" -agent "$AGENT"
