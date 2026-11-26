#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# make-calls.sh N [OPERATION] makes N native calls on OPERATION (default support.reply), one after the
# other, and prints each call's id (its X-Bobr-Call-Id answer header) on its own line. Call i asks
# "Where is my order? [live-<i>-<run>]", where <run> is the script's start time in seconds, so two runs
# never send the same text. Any answer other than 200 prints the status and the body on stderr and
# exits 1.
#
#   BOBR_URL  bobr's URL; else BOBR; else http://127.0.0.1:8080
#   BOBR_KEY  a key that may make calls (required)
#
# It needs only sh, curl and sed.

set -eu

[ $# -eq 1 ] || [ $# -eq 2 ] || { echo "usage: make-calls.sh N [OPERATION]" >&2; exit 2; }
case $1 in
'' | *[!0-9]*) echo "usage: make-calls.sh N [OPERATION]" >&2; exit 2 ;;
esac
N=$1
OP=${2:-support.reply}
if [ -z "${BOBR_KEY:-}" ]; then
	echo "BOBR_KEY is not set" >&2
	exit 2
fi
URL=${BOBR_URL:-${BOBR:-http://127.0.0.1:8080}}
URL=${URL%/}
RUN=$(date +%s)
CR=$(printf '\r')
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

i=1
while [ "$i" -le "$N" ]; do
	BODY=$(printf '{"operation": "%s", "request": {"messages": [{"role": "user", "content": [{"type": "text", "text": "Where is my order? [live-%d-%s]"}]}]}}' \
		"$OP" "$i" "$RUN")
	STATUS=$(curl -sS -X POST -H "Authorization: Bearer $BOBR_KEY" -H 'Content-Type: application/json' --data "$BODY" \
		-D "$TMP/headers" -o "$TMP/body" -w '%{http_code}' "$URL/v1/calls") || {
		echo "make-calls.sh: POST /v1/calls failed" >&2
		exit 1
	}
	if [ "$STATUS" != 200 ]; then
		echo "make-calls.sh: call $i answered $STATUS: $(cat "$TMP/body")" >&2
		exit 1
	fi
	ID=$(sed -n "s/$CR\$//;s/^[Xx]-[Bb][Oo][Bb][Rr]-[Cc][Aa][Ll][Ll]-[Ii][Dd]:[[:space:]]*//p" "$TMP/headers")
	if [ -z "$ID" ]; then
		echo "make-calls.sh: call $i answered no X-Bobr-Call-Id" >&2
		exit 1
	fi
	echo "$ID"
	i=$((i + 1))
done
