#!/usr/bin/env bash
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# ab-outcomes.sh FILE posts outcome reply for some of the calls in FILE, the output of ab-calls.sh, which has
# one line per call:
#
#   unit variant call_id started_at
#
# It posts one outcome for each default unit whose number divides by 5 and each concise unit whose number
# divides by 3: by call_id, one second after the call's start, with external id reply-<unit>. Running it again
# stores nothing. It posts 500 outcomes at a time and prints the sums of the answers:
#
#   {"inserted":N,"duplicates":M}
#
#   BOBR      bobr's URL, such as http://127.0.0.1:8080
#   CALL_KEY  a key with the role call
#
# It needs curl and jq.

set -euo pipefail

if [ $# -ne 1 ]; then
	echo "usage: ab-outcomes.sh FILE" >&2
	exit 2
fi
for tool in curl jq; do
	command -v "$tool" >/dev/null 2>&1 || { echo "ab-outcomes.sh: $tool is needed" >&2; exit 1; }
done
: "${BOBR:?set BOBR to the URL of bobr, such as http://127.0.0.1:8080}"
: "${CALL_KEY:?set CALL_KEY to a key with the role call}"

# One POST body per line, each with up to 500 outcomes. The fraction of started_at is dropped so
# fromdateiso8601 reads it; its floor plus one second is still after the call's start.
chunks=$(jq -R -s -c '
	[split("\n")[] | [splits("[ \t]+")] | map(select(length > 0)) | select(length == 4)
		| {unit: .[0], variant: .[1], call_id: .[2], started_at: .[3]}
		| (.unit | ltrimstr("u") | tonumber? // -1) as $n
		| select($n >= 0 and ((.variant == "default" and $n % 5 == 0) or (.variant == "concise" and $n % 3 == 0)))
		| {name: "reply", call_id, external_id: ("reply-" + .unit),
			at: (.started_at | sub("\\.[0-9]+"; "") | sub("\\+00:00$"; "Z") | fromdateiso8601 + 1 | todateiso8601)}]
	| . as $all | range(0; length; 500) | {outcomes: $all[.:. + 500]}
' "$1")

inserted=0
duplicates=0
while IFS= read -r chunk; do
	[ -n "$chunk" ] || continue
	answer=$(curl -fsS -X POST "$BOBR/v1/outcomes" -H "Authorization: Bearer $CALL_KEY" \
		-H 'Content-Type: application/json' --data-binary @- <<<"$chunk")
	inserted=$((inserted + $(jq -er .inserted <<<"$answer")))
	duplicates=$((duplicates + $(jq -er .duplicates <<<"$answer")))
done <<<"$chunks"

jq -n -c --argjson inserted "$inserted" --argjson duplicates "$duplicates" '{inserted: $inserted, duplicates: $duplicates}'
