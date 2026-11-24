#!/usr/bin/env bash
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# ab-calls.sh FROM TO [--only VARIANT] makes one call on operation support.draft for each unit u0001 style,
# from unit FROM to unit TO, 8 at a time, and prints one line per call:
#
#   unit variant call_id started_at
#
# started_at is this script's UTC clock right after the answer. A failed call prints "<unit> error - -";
# the script goes on and exits 1 at the end. With --only VARIANT it first asks bobr resolve which variant
# each unit draws, and calls only the units that draw VARIANT.
#
#   BOBR      bobr's URL, such as http://127.0.0.1:8080
#   CALL_KEY  a key with the role call
#   BOBR_CLI  the CLI --only runs: bobr when it is on PATH, else bin/bobr. It needs a key that can read.
#
# It needs curl and jq.

set -euo pipefail

usage() {
	echo "usage: ab-calls.sh FROM TO [--only VARIANT]" >&2
	exit 2
}

[ $# -eq 2 ] || [ $# -eq 4 ] || usage
case "$1$2" in *[!0-9]*) usage ;; esac
ONLY=""
if [ $# -eq 4 ]; then
	[ "$3" = "--only" ] || usage
	ONLY=$4
fi
for tool in curl jq; do
	command -v "$tool" >/dev/null 2>&1 || { echo "ab-calls.sh: $tool is needed" >&2; exit 1; }
done
: "${BOBR:?set BOBR to the URL of bobr, such as http://127.0.0.1:8080}"
: "${CALL_KEY:?set CALL_KEY to a key with the role call}"
if [ -z "${BOBR_CLI:-}" ]; then
	if command -v bobr >/dev/null 2>&1; then BOBR_CLI=bobr; else BOBR_CLI=bin/bobr; fi
fi
export BOBR CALL_KEY BOBR_CLI ONLY

# one N calls for unit N and prints its line. It returns 1 when the call failed.
# shellcheck disable=SC2317 # xargs runs it through bash -c
one() {
	local unit body out code variant call_id at
	unit=$(printf 'u%04d' "$((10#$1))")
	if [ -n "$ONLY" ]; then
		if ! variant=$("$BOBR_CLI" resolve --op support.draft --unit "$unit" --json | jq -er .variant); then
			echo "$unit error - -"
			return 1
		fi
		[ "$variant" = "$ONLY" ] || return 0
	fi
	body=$(printf '{"operation": "support.draft", "request": {"messages": [{"role": "user", "content": [{"type": "text", "text": "Draft for %s"}]}]}}' "$unit")
	if ! out=$(curl -sS -w '\n%{http_code}' -X POST "$BOBR/v1/calls" -H "Authorization: Bearer $CALL_KEY" \
		-H "X-Bobr-Unit: $unit" -H 'Content-Type: application/json' -d "$body"); then
		echo "$unit error - -"
		return 1
	fi
	at=$(date -u +%Y-%m-%dT%H:%M:%S.%3NZ)
	code=$(tail -n 1 <<<"$out")
	out=$(sed '$d' <<<"$out")
	if [ "$code" != 200 ] || ! variant=$(jq -er .variant <<<"$out") || ! call_id=$(jq -er .call_id <<<"$out"); then
		echo "$unit error - -"
		return 1
	fi
	echo "$unit $variant $call_id $at"
}
export -f one

if seq "$((10#$1))" "$((10#$2))" | xargs -P 8 -I{} bash -c 'one "$@"' _ {}; then
	exit 0
fi
exit 1
