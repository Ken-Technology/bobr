#!/usr/bin/env bash
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# ab-fakes.sh starts the A/B demo's fake vendors and defines helpers for the acceptance steps. Source it
# from the repo root after make build:
#
#   . scripts/acceptance/ab-fakes.sh
#
# It starts four bin/fakevendor processes in the background, with no key:
#
#   fake-big    on 127.0.0.1:${AB_PORT_BIG:-9911}    a slow, long answer
#   fake-small  on 127.0.0.1:${AB_PORT_SMALL:-9912}  a fast, short answer
#   fake-flaky  on 127.0.0.1:${AB_PORT_FLAKY:-9913}  fake-small's answer, and a 500 on every 4th request
#   hook        on 127.0.0.1:${AB_PORT_HOOK:-9903}   the change webhook and the alert receiver
#
# Their PIDs are in AB_FAKE_PIDS. It defines:
#
#   ab_fakes_stop     stops exactly the fakes it started and removes their logs
#   changes           prints each change webhook body the hook got, one per line, oldest first
#   alerts EXP TYPE   prints the alert of type TYPE in bobr ab report EXP --json
#   hooks TYPE PHASE  counts the A/B webhooks (/hook/ab) whose data.type is TYPE and data.phase is PHASE
#
# alerts runs the CLI named by BOBR_CLI: bobr when it is on PATH, else bin/bobr. It needs curl and jq.

# shellcheck disable=SC2317 # "return 1 2>/dev/null || exit 1" returns when sourced and exits when run
set -euo pipefail

# _ab_fail prints why the setup failed; the caller returns.
_ab_fail() {
	echo "ab-fakes.sh: $*" >&2
}

for _ab_tool in curl jq; do
	if ! command -v "$_ab_tool" >/dev/null 2>&1; then
		_ab_fail "$_ab_tool is needed: install it, then source this file again"
		return 1 2>/dev/null || exit 1
	fi
done
AB_FAKEVENDOR=${AB_FAKEVENDOR:-bin/fakevendor}
if [ ! -x "$AB_FAKEVENDOR" ]; then
	_ab_fail "$AB_FAKEVENDOR is missing: run make build from the repo root first"
	return 1 2>/dev/null || exit 1
fi
if [ -z "${BOBR_CLI:-}" ]; then
	if command -v bobr >/dev/null 2>&1; then BOBR_CLI=bobr; else BOBR_CLI=bin/bobr; fi
fi

AB_PORT_BIG=${AB_PORT_BIG:-9911}
AB_PORT_SMALL=${AB_PORT_SMALL:-9912}
AB_PORT_FLAKY=${AB_PORT_FLAKY:-9913}
AB_PORT_HOOK=${AB_PORT_HOOK:-9903}
AB_FAKE_LOGS=$(mktemp -d)
AB_FAKE_PIDS=()

# _ab_port_free PORT reports whether nothing accepts connections on 127.0.0.1:PORT (curl's exit code 7).
_ab_port_free() {
	local code=0
	curl -s -o /dev/null --max-time 2 "http://127.0.0.1:$1/" || code=$?
	[ "$code" = 7 ]
}

# _ab_fake NAME PORT starts one fake and waits until it answers. It refuses a port something already holds,
# and counts only its own fake as ready: still running, with the line it prints once it listens in its log.
_ab_fake() {
	local log="$AB_FAKE_LOGS/$1.log" pid i
	if ! _ab_port_free "$2"; then
		_ab_fail "port $2 on 127.0.0.1 is taken, so fake $1 cannot start there: free it or set its AB_PORT_* variable, then source this file again"
		return 1
	fi
	"$AB_FAKEVENDOR" -listen "127.0.0.1:$2" >"$log" 2>&1 &
	pid=$!
	AB_FAKE_PIDS+=("$pid")
	for i in $(seq 100); do
		if ! kill -0 "$pid" 2>/dev/null; then
			break
		fi
		if grep -q '^fake vendor at ' "$log" && curl -fsS -o /dev/null "http://127.0.0.1:$2/_fake/requests"; then
			return 0
		fi
		sleep 0.1
	done
	_ab_fail "fake $1 did not answer on 127.0.0.1:$2 after $i tries; its log:"
	cat "$log" >&2 || true
	return 1
}

# _ab_control PORT METHOD PATH BODY sends one control request to a fake.
_ab_control() {
	curl -fsS -o /dev/null -X "$2" "http://127.0.0.1:$1$3" -H 'Content-Type: application/json' -d "$4"
}

ab_fakes_stop() {
	local pid
	for pid in "${AB_FAKE_PIDS[@]}"; do
		kill "$pid" 2>/dev/null || true
	done
	for pid in "${AB_FAKE_PIDS[@]}"; do
		wait "$pid" 2>/dev/null || true
	done
	AB_FAKE_PIDS=()
	[ -z "${AB_FAKE_LOGS:-}" ] || rm -rf "$AB_FAKE_LOGS"
	AB_FAKE_LOGS=""
}

changes() {
	curl -fsS "http://127.0.0.1:$AB_PORT_HOOK/_fake/requests?path=/hook/changes" | jq -c '.requests[].body'
}

alerts() {
	"$BOBR_CLI" ab report "$1" --json | jq -c --arg type "$2" '.alerts[]? | select(.type == $type)'
}

hooks() {
	curl -fsS "http://127.0.0.1:$AB_PORT_HOOK/_fake/requests?path=/hook/ab" |
		jq --arg type "$1" --arg phase "$2" \
			'[.requests[] | select(.body.data.type == $type and ((.body.data.phase | tostring) == $phase))] | length'
}

_ab_big='{"text": "GOOD full draft", "usage": {"prompt": 400, "completion": 150, "completion_span": 100}, "delay": "300ms"}'
_ab_small_fields='"text": "short draft", "usage": {"prompt": 400, "completion": 60, "completion_span": 40}, "delay": "100ms"'

if ! {
	_ab_fake fake-big "$AB_PORT_BIG" &&
		_ab_fake fake-small "$AB_PORT_SMALL" &&
		_ab_fake fake-flaky "$AB_PORT_FLAKY" &&
		_ab_fake hook "$AB_PORT_HOOK" &&
		_ab_control "$AB_PORT_BIG" PUT /_fake/default "$_ab_big" &&
		_ab_control "$AB_PORT_SMALL" PUT /_fake/default "{$_ab_small_fields}" &&
		_ab_control "$AB_PORT_FLAKY" PUT /_fake/default "{$_ab_small_fields}"
}; then
	ab_fakes_stop
	return 1 2>/dev/null || exit 1
fi

# fake-flaky: three good answers, then a 500, for 250 rounds (1,000 requests).
_ab_script=""
for _ in $(seq 250); do
	_ab_script+="${_ab_script:+,}{\"count\": 3, $_ab_small_fields},{\"status\": 500}"
done
if ! _ab_control "$AB_PORT_FLAKY" POST /_fake/script "[$_ab_script]"; then
	ab_fakes_stop
	return 1 2>/dev/null || exit 1
fi
unset _ab_script _ab_big _ab_small_fields _ab_tool

echo "ab-fakes.sh: fakes on ports $AB_PORT_BIG, $AB_PORT_SMALL, $AB_PORT_FLAKY and $AB_PORT_HOOK (PIDs ${AB_FAKE_PIDS[*]}); stop them with ab_fakes_stop" >&2
