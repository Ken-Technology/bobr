#!/usr/bin/env bash
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# ab-scores.sh [--print] FILE posts the score thumbs on every call in FILE, the output of ab-calls.sh, which has
# one line per call:
#
#   unit variant call_id started_at
#
# It skips the line of a failed call, "<unit> error - -", which has no call id. The score's value is 1 for a
# call in default. For a call in any other variant it is 1 when the unit's number (the digits of uNNNN) is odd,
# else 0. Its external id is thumbs-<unit>, so running it again replaces the scores instead of adding to them.
# It posts 100 scores at a time to /v1/scores and prints the totals of the answers:
#
#   {"requests":N,"scores":M}
#
# An answer that is not 2xx is printed to stderr, and the script exits 1; so does a request with no answer
# within 60 seconds. With --print, it prints each request body, one per line, instead of posting it, and needs
# neither variable below.
#
#   BOBR      bobr's URL, such as http://127.0.0.1:8080
#   CALL_KEY  a key with the role call
#
# It needs curl and jq.

set -euo pipefail

print=false
if [ "${1:-}" = "--print" ]; then
	print=true
	shift
fi
if [ $# -ne 1 ]; then
	echo "usage: ab-scores.sh [--print] FILE" >&2
	exit 2
fi
for tool in curl jq; do
	command -v "$tool" >/dev/null 2>&1 || { echo "ab-scores.sh: $tool is needed" >&2; exit 1; }
done
if ! $print; then
	: "${BOBR:?set BOBR to the URL of bobr, such as http://127.0.0.1:8080}"
	: "${CALL_KEY:?set CALL_KEY to a key with the role call}"
fi

# One POST body per line, each with up to 100 scores.
bodies=$(jq -R -s -c '
	[split("\n")[] | [splits("[ \t]+")] | map(select(length > 0)) | select(length == 4 and .[1] != "error")
		| {unit: .[0], variant: .[1], call_id: .[2]}
		| (.unit | ltrimstr("u") | tonumber? // null) as $n
		| {call_id, name: "thumbs",
			value: (if .variant == "default" then 1
				elif $n == null then error("unit \(.unit) is not u followed by a number")
				else $n % 2 end),
			external_id: ("thumbs-" + .unit)}]
	| . as $all | range(0; length; 100) | {scores: $all[.:. + 100]}
' "$1")

if $print; then
	[ -z "$bodies" ] || printf '%s\n' "$bodies"
	exit 0
fi

requests=0
scores=0
while IFS= read -r body; do
	[ -n "$body" ] || continue
	if ! answer=$(curl -sS --max-time 60 -X POST "$BOBR/v1/scores" -H "Authorization: Bearer $CALL_KEY" \
		-H 'Content-Type: application/json' --data-binary @- -w '\n%{http_code}' <<<"$body"); then
		echo "ab-scores.sh: POST /v1/scores got no answer, above" >&2
		exit 1
	fi
	code=${answer##*$'\n'}
	answer=${answer%$'\n'*}
	case $code in
	2??) ;;
	*)
		echo "ab-scores.sh: POST /v1/scores answered $code:" >&2
		printf '%s\n' "$answer" >&2
		exit 1
		;;
	esac
	requests=$((requests + 1))
	scores=$((scores + $(jq -er '.scores | length' <<<"$answer")))
done <<<"$bodies"

jq -n -c --argjson requests "$requests" --argjson scores "$scores" '{requests: $requests, scores: $scores}'
