#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# label-session.sh CSV labels a rubric's queue from a CSV, as a person would in the app. It runs with
# an admin key: a server with no sign-in provider takes an admin key as a person. The CSV's header is
# "case" and then one column per criterion; each row is a case id and a choice key per criterion:
#
#   case,helpful
#   c01,yes
#
# It takes the next item until none is left, finds the row of the item's case and submits its choices.
# An item with no row is skipped. At the end it prints "labelled <n>, skipped <m>". Any answer other
# than 200 or 204 prints the status and the body on stderr and exits 1.
#
#   BOBR_URL      bobr's URL; else BOBR; else http://127.0.0.1:8080
#   BOBR_KEY      an admin key (required)
#   LABEL_RUBRIC  the rubric to label (default helpful)
#
# It needs only sh, curl and sed, so it runs where jq is missing.

set -eu

[ $# -eq 1 ] || { echo "usage: label-session.sh CSV" >&2; exit 2; }
CSV=$1
[ -r "$CSV" ] || { echo "label-session.sh: cannot read $CSV" >&2; exit 2; }
if [ -z "${BOBR_KEY:-}" ]; then
	echo "BOBR_KEY is not set" >&2
	exit 2
fi
URL=${BOBR_URL:-${BOBR:-http://127.0.0.1:8080}}
URL=${URL%/}
RUBRIC=${LABEL_RUBRIC:-helpful}
CR=$(printf '\r')

HEADER=$(sed -n "1{s/$CR\$//;p;}" "$CSV")
case $HEADER in
case,?*) ;;
*) echo "label-session.sh: the CSV's header must be case and then one column per criterion" >&2; exit 2 ;;
esac
CRITERIA=${HEADER#case,}

# post PATH BODY sends a POST and leaves the answer's body in BODY; any status but 200 and 204 exits 1.
post() {
	ANSWER=$(curl -sS -X POST -H "Authorization: Bearer $BOBR_KEY" -H 'Content-Type: application/json' \
		--data "$2" -w '\n%{http_code}' "$URL$1") || { echo "label-session.sh: POST $1 failed" >&2; exit 1; }
	STATUS=$(printf '%s\n' "$ANSWER" | sed -n '$p')
	BODY=$(printf '%s\n' "$ANSWER" | sed '$d')
	case $STATUS in
	200 | 204) ;;
	*)
		echo "label-session.sh: POST $1 answered $STATUS: $BODY" >&2
		exit 1
		;;
	esac
}

# choices ROW writes {"choices":{...}} from the header's criteria and the row's values.
choices() {
	crit=$CRITERIA
	vals=${1#*,}
	out=
	while [ -n "$crit" ]; do
		out="$out${out:+,}\"${crit%%,*}\":\"${vals%%,*}\""
		case $crit in
		*,*) crit=${crit#*,} vals=${vals#*,} ;;
		*) crit= ;;
		esac
	done
	printf '{"choices":{%s}}' "$out"
}

LABELLED=0
SKIPPED=0
while :; do
	post /admin/v1/eval/labels/next "{\"rubric\":\"$RUBRIC\"}"
	if [ -n "$(printf '%s\n' "$BODY" | sed -n '/^{"item":null}/p')" ]; then
		break
	fi
	# The item's id is the task's first field, and Go writes no spaces.
	ID=$(printf '%s\n' "$BODY" | sed -n 's/^{"item":{"id":"\([^"]*\)".*/\1/p')
	if [ -z "$ID" ]; then
		echo "label-session.sh: next answered no item id: $BODY" >&2
		exit 1
	fi
	# case_id comes after the input and the output, whose own quotes are escaped: the last one is the task's.
	CASE_ID=$(printf '%s\n' "$BODY" | sed -n 's/.*"case_id":"\([^"]*\)".*/\1/p')
	ROW=
	if [ -n "$CASE_ID" ]; then
		PATTERN=$(printf '%s\n' "$CASE_ID" | sed 's/[].[*^$\\/]/\\&/g')
		ROW=$(sed -n "s/$CR\$//;/^$PATTERN,/{p;q;}" "$CSV")
	fi
	if [ -z "$ROW" ]; then
		post "/admin/v1/eval/labels/$ID/skip" ''
		SKIPPED=$((SKIPPED + 1))
		continue
	fi
	post "/admin/v1/eval/labels/$ID/submit" "$(choices "$ROW")"
	LABELLED=$((LABELLED + 1))
done
echo "labelled $LABELLED, skipped $SKIPPED"
