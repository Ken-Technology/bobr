#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# register.sh fills a new project of the trace export demo (deploy/compose.otel.yaml):
# vendors fake-a (OpenAI format) and fake-b (Anthropic format), model small-1
# priced and routed fake-a then fake-b, group support and operation
# support.reply. Then it makes a call, a read and a change key, prints them as
# export lines, and restarts the collector with the call key as
# BOBR_INGEST_KEY, so it can forward apps' spans to bobr's ingest.
#
# It reaches bobr at BOBR_URL (default http://127.0.0.1:8080) with the admin
# key in BOBR_KEY, through the bobr command (BOBR names another, like bin/bobr).
# Run it once, from anywhere in the repo, on a project bobr init just made:
#
#   eval "$(BOBR_KEY=<admin key> examples/otel/register.sh)"

set -eu

cd "$(dirname "$0")/../.."
bobr=${BOBR:-bobr}
export BOBR_URL="${BOBR_URL:-http://127.0.0.1:8080}"
export BOBR_KEY="${BOBR_KEY:?set BOBR_KEY to the admin key bobr init printed}"

# Progress goes to stderr, so stdout holds only the export lines.
run() { "$bobr" "$@" >&2; }

run vendor add fake-a --adapter openai --base-url http://fake-a:9901/v1
printf '%s' sk-fake-a | run vendor key set fake-a --value -
run vendor add fake-b --adapter anthropic --base-url http://fake-b:9902
printf '%s' sk-fake-b | run vendor key set fake-b --value -
run model add small-1 --tier fake-a --tier fake-b --price-input 1 --price-output 2 --thinking-levels low,medium,high
run group add support
run op add support.reply --group support --model small-1 --thinking low --max-tokens 512

# key prints the key of a new key with role $1: the "key" field of the answer.
key() {
	"$bobr" key create "demo-$1" --role "$1" --json | sed -n 's/^ *"key": *"\([^"]*\)".*/\1/p'
}
call_key=$(key call)
read_key=$(key read)
change_key=$(key change)
if [ -z "$call_key" ] || [ -z "$read_key" ] || [ -z "$change_key" ]; then
	echo "register.sh: bobr key create printed no key" >&2
	exit 1
fi

echo "restarting the collector with BOBR_INGEST_KEY set to the call key" >&2
BOBR_INGEST_KEY=$call_key docker compose -f deploy/compose.yaml -f deploy/compose.otel.yaml up -d collector >&2

echo "export CALL_KEY=$call_key"
echo "export READ_KEY=$read_key"
echo "export CHANGE_KEY=$change_key"
