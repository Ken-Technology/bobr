#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# demo-check.sh makes and checks the demo's fake vendor rules,
# examples/demo/fake-rules.json, which give every ticket of
# examples/demo/triage.jsonl an answer from each demo model.
#
#   scripts/demo-check.sh --write   writes the rules from triage.jsonl
#   scripts/demo-check.sh           checks them (make demo-check)
#
# Ticket i (0 to 59, in file order) has k = (i * 17) mod 60. small-1 at low
# answers it wrong when k < 17, small-1 at high when k < 7, small-2 when k < 1,
# and tiny-1 always answers other. A wrong answer is the label's usual
# confusion. Every triage rule flips to another wrong label 3% of the time.
# The judge, judge-1, gives a REASON correct line, then says GRADE correct: yes
# exactly when small-1 at low is planned to be right.
#
# The check starts bin/fakevendor on the rules (DEMO_RULES, default
# examples/demo/fake-rules.json), sends it every ticket and checks the data,
# the accuracies, the reasoning tokens, the cost ratio of high to low and the
# judge's kappa. It prints one line per check, then demo-check: ok, or
# demo-check: <n> failed and exits 1.

set -eu

# Only DEMO_RULES picks the rules: a rules variable from the caller's shell would skip the check
# that they match --write.
rules=
if [ -n "${DEMO_RULES:-}" ]; then
	case $DEMO_RULES in
	/*) rules=$DEMO_RULES ;;
	*) rules=$PWD/$DEMO_RULES ;;
	esac
fi

cd "$(dirname "$0")/.."

tickets=examples/demo/triage.jsonl
default_rules=examples/demo/fake-rules.json

pid=
tmp=$(mktemp -d "${TMPDIR:-/tmp}/demo-check.XXXXXX")
# shellcheck disable=SC2317 # the EXIT trap runs it
cleanup() {
	status=$?
	if [ -n "$pid" ]; then
		kill "$pid" 2>/dev/null || :
		wait "$pid" 2>/dev/null || :
	fi
	rm -rf "$tmp"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

# text and answer read a ticket's text and a chat completion's answer.
defs='
def text: try .input.messages[0].content[0].text catch null;
def answer: .choices[0].message.content // "";
'

# gen makes the rules from the tickets, slurped: one compact object per rule.
# shellcheck disable=SC2016 # a jq program, not shell
gen=$defs'
def confused: {billing: "account", account: "billing", bug: "other", other: "bug"}[.];
def topic: {
  billing: "a charge, a price or an invoice",
  bug: "a part of the app that does not work as it should",
  account: "signing in, or managing an account or a workspace",
  other: "a question that is not about billing, a bug or an account"
}[.];
def planned($wrong): if $wrong then .label | confused else .label end;
# the rule fields of a ticket whose planned answer is $answer
def answering($answer; $usage):
  .label as $right
  | {contains: .text, text: $answer, usage: $usage, flip: {share: 0.03, text: (
      if $answer == $right then $right | confused
      else first(("billing", "bug", "account", "other") | select(. != $right and . != $answer)) end)}};
def plain: {prompt: .p, completion: 2};

[range(0; length) as $i | .[$i] | {text: text, label: .expected, k: (($i * 17) % 60)}
  | . + {p: (40 + (.text | split(" ") | length))}]
| (.[] | {model: "judge-1", contains: .text,
    text: (if .k < 17
      then "REASON correct: The ticket is about \(.label | topic), so the label should be \(.label).\nGRADE correct: no"
      else "REASON correct: The ticket is about \(.label | topic), which the label \(.label) covers.\nGRADE correct: yes" end),
    usage: {prompt: (2 * .p + 80), completion: 12}}),
  (.[] | {model: "tiny-1"} + answering("other"; plain)),
  {model: "tiny-1", text: "other", usage: {prompt: 50, completion: 2}, flip: {share: 0.03, text: "bug"}},
  (.[] | (((.p + 4) / 4) | round) as $r
    | {model: "small-1", fields: {reasoning_effort: "high"}}
      + answering(planned(.k < 7); {prompt: .p, completion: (2 + $r), reasoning: $r})),
  (.[] | {model: "small-1"} + answering(planned(.k < 17); plain)),
  (.[] | {model: "small-2"} + answering(planned(.k < 1); plain))
'

# generate writes the rules to $1: one rule per line inside [ and ].
generate() {
	jq -cs "$gen" "$tickets" >"$tmp/rules.lines"
	{
		echo '['
		sed '$!s/$/,/' "$tmp/rules.lines"
		echo ']'
	} >"$1"
}

case "${1:-}" in
--write)
	generate "$tmp/rules.json"
	cp "$tmp/rules.json" "$default_rules"
	echo "wrote $default_rules"
	exit 0
	;;
'') ;;
*)
	echo "usage: scripts/demo-check.sh [--write]" >&2
	exit 2
	;;
esac

failed=0
pass() { echo "ok   $*"; }
fail() {
	echo "FAIL $*"
	failed=$((failed + 1))
}
finish() {
	if [ "$failed" -eq 0 ]; then
		echo "demo-check: ok"
		exit 0
	fi
	echo "demo-check: $failed failed"
	exit 1
}

# 1. The data.
if ! bad=$(jq -rs "$defs"'
	[range(0; length) as $i | .[$i]
	  | select((text | type == "string" and length > 0) and (.expected | IN("billing", "bug", "account", "other")) | not)
	  | $i + 1 | tostring] | join(" ")' "$tickets" 2>&1); then
	fail "$tickets is not JSON lines: $bad"
	finish
elif [ -n "$bad" ]; then
	fail "$tickets lines without a text, or with a label other than billing, bug, account or other: $bad"
	finish
fi
n=$(jq -s length "$tickets")
if [ "$n" -eq 0 ]; then
	fail "$tickets holds no ticket"
	finish
fi
pass "$tickets: $n tickets, each with a text and a label"

inside=$(jq -rs "$defs"'
	[.[] | text] as $t
	| [range(0; $t | length) as $i | range(0; $t | length) as $j
	   | select($i != $j and ($t[$i] | contains($t[$j]))) | "line \($j + 1) is inside line \($i + 1)"]
	| join(", ")' "$tickets")
if [ -z "$inside" ]; then
	pass "no ticket's text is inside another's"
else
	fail "a ticket's text is inside another's, so a contains rule could catch the wrong ticket: $inside"
fi

if [ -z "${rules:-}" ]; then
	rules=$PWD/$default_rules
	generate "$tmp/expected.json"
	if cmp -s "$tmp/expected.json" "$rules"; then
		pass "$default_rules is what scripts/demo-check.sh --write writes"
	else
		fail "$default_rules is not what scripts/demo-check.sh --write writes: run it and commit the file"
	fi
fi

# 2. The answers. make demo-check builds bin/fakevendor first; a direct run uses the one already
# there, so build it again after a change to internal/fakevendor/.
if [ ! -x bin/fakevendor ]; then
	go=$(scripts/bootstrap-go.sh)
	GOTOOLCHAIN=local "$go" build -trimpath -o bin/fakevendor ./internal/fakevendor/cmd/fakevendor
fi
bin/fakevendor -listen 127.0.0.1:0 -key sk-demo -rules "$rules" >"$tmp/fakevendor.out" 2>&1 &
pid=$!
url=
tries=0
while [ "$tries" -lt 50 ]; do
	url=$(sed -n 's/^fake vendor at //p' "$tmp/fakevendor.out")
	if [ -n "$url" ] || ! kill -0 "$pid" 2>/dev/null; then
		break
	fi
	sleep 0.2
	tries=$((tries + 1))
done
if [ -z "$url" ]; then
	fail "the fake vendor did not start on $rules within 10 seconds: $(cat "$tmp/fakevendor.out")"
	finish
fi

# ask sends one chat completion: model $1, reasoning_effort $2 unless empty,
# content $3 (a JSON string). It prints the answer as one line, {} on a failure.
ask() {
	body=$(jq -nc --arg model "$1" --arg effort "$2" --argjson content "$3" \
		'{model: $model, messages: [{role: "user", content: $content}]}
		+ (if $effort == "" then {} else {reasoning_effort: $effort} end)')
	if ! curl -sS --max-time 10 -o "$tmp/answer" -H 'Authorization: Bearer sk-demo' \
		-H 'Content-Type: application/json' --data-binary "$body" "$url/v1/chat/completions" </dev/null 2>/dev/null; then
		: >"$tmp/answer"
	fi
	jq -cs 'if (.[0] | type) == "object" then .[0] else {} end' "$tmp/answer" 2>/dev/null || echo '{}'
}

# run asks model $1 at effort $2 each content of file $3, one a line, into file $4.
run() {
	while IFS= read -r content; do
		ask "$1" "$2" "$content"
	done <"$3" >"$4"
}

jq -c "$defs"'text' "$tickets" >"$tmp/texts"
run tiny-1 '' "$tmp/texts" "$tmp/tiny"
run small-1 low "$tmp/texts" "$tmp/low"
run small-1 high "$tmp/texts" "$tmp/high"
run small-2 '' "$tmp/texts" "$tmp/small2"

missing=$(cat "$tmp/tiny" "$tmp/low" "$tmp/high" "$tmp/small2" | jq -s '[.[] | select(.choices[0].message.content | type != "string")] | length')
if [ "$missing" -eq 0 ]; then
	pass "$((4 * n)) triage requests to the fake vendor each got a chat completion"
else
	fail "$missing of $((4 * n)) triage requests to the fake vendor got no chat completion"
fi

# 3. Accuracy: the share of answers equal to the ticket's label, within 0.05 of the target.
accuracy() { # model setting answers target
	right=$(jq -n --slurpfile t "$tickets" --slurpfile a "$3" "$defs"'
		[range(0; $t | length) | select(($a[.] | answer) == $t[.].expected)] | length')
	if line=$(awk -v m="$1" -v s="$2" -v t="$4" -v r="$right" -v n="$n" 'BEGIN {
		a = r / n; d = a - t; if (d < 0) d = -d
		printf "%s %s %.3f (target %.2f)\n", m, s, a, t
		exit !(d <= 0.05 + 1e-9) }'); then
		pass "$line"
	else
		fail "$line, more than 0.05 off"
	fi
}
accuracy tiny-1 - "$tmp/tiny" 0.15
accuracy small-1 low "$tmp/low" 0.70
accuracy small-1 high "$tmp/high" 0.85
accuracy small-2 - "$tmp/small2" 0.95

# 4. Reasoning and cost. The fake vendor reports reasoning tokens at
# usage.completion_tokens_details.reasoning_tokens, counted in completion_tokens.
reasoning='.usage.completion_tokens_details.reasoning_tokens // 0'
without=$(jq -s "[.[] | select(($reasoning) <= 0)] | length" "$tmp/high")
if [ "$without" -eq 0 ]; then
	pass "every small-1 high answer reports reasoning tokens"
else
	fail "$without small-1 high answers report no reasoning tokens"
fi
with=$(jq -s "[.[] | select(($reasoning) > 0)] | length" "$tmp/low")
if [ "$with" -eq 0 ]; then
	pass "no small-1 low answer reports reasoning tokens"
else
	fail "$with small-1 low answers report reasoning tokens"
fi

# A call's cost at $1 and $2 per million input and output tokens, as bobr prices it: reasoning
# tokens bill at the output price when the model sets no reasoning price.
cost='[.[] | .usage | (.prompt_tokens // 0) * 1 + (.completion_tokens // 0) * 2] | add / length / 1e6'
low_cost=$(jq -s "$cost" "$tmp/low")
high_cost=$(jq -s "$cost" "$tmp/high")
if line=$(awk -v l="$low_cost" -v h="$high_cost" 'BEGIN {
	r = l > 0 ? h / l : 0
	printf "small-1 mean cost per call: low $%.6f, high $%.6f, high over low %.2f (target 1.4 to 1.6)\n", l, h, r
	exit !(r >= 1.4 && r <= 1.6) }'); then
	pass "$line"
else
	fail "$line"
fi

# 5. The judge: each ticket with small-1 low's answer as its label.
jq -cn --slurpfile t "$tickets" --slurpfile a "$tmp/low" "$defs"'
	range(0; $t | length) as $i | ($t[$i] | text) + "\nLabel: " + ($a[$i] | answer)' >"$tmp/judge-in"
run judge-1 '' "$tmp/judge-in" "$tmp/judge"
# answers without a verdict, then yes and right, yes and wrong, no and right, no and wrong
counts=$(jq -rn --slurpfile t "$tickets" --slurpfile a "$tmp/low" --slurpfile j "$tmp/judge" "$defs"'
	[range(0; $t | length) as $i
	 | {right: (($a[$i] | answer) == $t[$i].expected),
	    verdict: ([$j[$i] | answer | split("\n")[] | select(test("^GRADE correct: (yes|no)$"))] | last
	      | if . == null then null else ltrimstr("GRADE correct: ") end)}]
	| [(map(select(.verdict == null)) | length),
	   (map(select(.verdict == "yes" and .right)) | length), (map(select(.verdict == "yes" and (.right | not))) | length),
	   (map(select(.verdict == "no" and .right)) | length), (map(select(.verdict == "no" and (.right | not))) | length)]
	| map(tostring) | join(" ")')
read -r none yes_right yes_wrong no_right no_wrong <<EOF
$counts
EOF
if [ "$none" -eq 0 ]; then
	pass "every judge-1 answer has a GRADE correct: yes or no line"
else
	fail "$none of $n judge-1 answers have no GRADE correct: yes or no line"
fi
if line=$(awk -v a="$yes_right" -v b="$yes_wrong" -v c="$no_right" -v d="$no_wrong" 'BEGIN {
	t = a + b + c + d
	po = t > 0 ? (a + d) / t : 0
	pe = t > 0 ? ((a + b) * (a + c) + (c + d) * (b + d)) / (t * t) : 1
	k = pe < 1 ? (po - pe) / (1 - pe) : 0
	printf "judge-1 agrees with small-1 low on %d of %d answers (%.3f), kappa %.3f (target 0.8 or more)\n", a + d, t, po, k
	exit !(k >= 0.8) }'); then
	pass "$line"
else
	fail "$line"
fi

finish
