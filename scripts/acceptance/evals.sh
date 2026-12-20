#!/usr/bin/env bash
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# evals.sh runs the evals acceptance test end to end on a machine with Docker: it builds bobr, starts its
# own Postgres, bobr and two fake vendors that answer by examples/evals/fake-rules.json, runs the 21
# steps of the evals workstream in order and checks every number. It stops at the first failure and
# prints the step, the check, the value it wanted and the value it got. Run it from anywhere:
#
#   scripts/acceptance/evals.sh
#
# It needs bash, curl, jq, make, docker (unless BOBR_EVALS_DATABASE_URL is set), and node and npm for
# step 17 (unless BOBR_EVALS_SKIP_SDK=1). bobr runs on the host, not in Docker: the fake vendors listen on
# the host's 127.0.0.1:9901 (fake-a, also the change webhook's receiver) and 127.0.0.1:9902 (fake-b).
#
#   BOBR_EVALS_DATABASE_URL     an empty Postgres database to use instead of a container of its own
#   BOBR_EVALS_PORT             bobr's port on 127.0.0.1 (default 8080)
#   BOBR_EVALS_KEEP=1           leave the stack running at the end and print how to reach and stop it
#   BOBR_EVALS_STOP_AFTER=N     run steps 1 to N, then leave the stack running; "labels" stops inside
#                               step 9, with the 34 label items queued, for a person to label in the app
#   BOBR_EVALS_SKIP_SDK=1       post step 17's two scores with curl instead of the TypeScript SDK
#   BOBR_EVALS_CLAUDE_MODEL     step 14's claude model (default haiku)
#   BOBR_EVALS_CODEX_MODEL      step 14's codex model; without it the codex part is skipped
#   BOBR_EVALS_OPENCODE_MODEL   step 14's opencode model, <provider>/<model>; without it that part is skipped
#
# Step 14 runs the real claude, codex and opencode, each only when it is on PATH and bobr runner check
# finds it signed in to a subscription; it runs them with your own HOME, where they keep their sign-in.
# With BOBR_EVALS_KEEP=1 or BOBR_EVALS_STOP_AFTER set and pnpm on PATH, it builds the web app first
# (make web), so bobr serves the app at its URL.

# Functions here run through traps, helpers and $@; jq programs use $ names in single quotes.
# shellcheck disable=SC2317,SC2016
set -euo pipefail
# Numbers print with a decimal point, whatever the machine's locale.
export LC_ALL=C

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$ROOT"

STOP_AFTER=${BOBR_EVALS_STOP_AFTER:-}
KEEP=${BOBR_EVALS_KEEP:-}
case $STOP_AFTER in
'' | labels | [1-9] | 1[0-9] | 2[01]) ;;
*)
	echo "evals.sh: BOBR_EVALS_STOP_AFTER must be a step from 1 to 21, or labels" >&2
	exit 2
	;;
esac

# ---- Tools and ports ----

# sdk_step reports whether step 17 runs with the SDK: it is not skipped and the run gets that far.
sdk_step() {
	[ "${BOBR_EVALS_SKIP_SDK:-}" != 1 ] && { [ -z "$STOP_AFTER" ] || { [ "$STOP_AFTER" != labels ] && [ "$STOP_AFTER" -ge 17 ]; }; }
}
need=(curl jq make)
[ -n "${BOBR_EVALS_DATABASE_URL:-}" ] || need+=(docker)
if sdk_step; then need+=(node npm); fi
for tool in "${need[@]}"; do
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "evals.sh: $tool is needed: install it and run again" >&2
		exit 1
	fi
done

PORT=${BOBR_EVALS_PORT:-8080}
BOBR="http://127.0.0.1:$PORT"
FAKE_A="http://127.0.0.1:9901"
# port_taken PORT reports whether something accepts connections on 127.0.0.1:PORT.
port_taken() {
	(exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null
}
for port in "$PORT" 9901 9902; do
	if port_taken "$port"; then
		echo "evals.sh: port $port on 127.0.0.1 is taken; free it (or set BOBR_EVALS_PORT for bobr's) and run again" >&2
		exit 1
	fi
done

# ---- The work folder and cleanup ----

WORK=$(mktemp -d "${TMPDIR:-/tmp}/bobr-evals.XXXXXX")
OWN_HOME=$HOME
EVALS_HOME=$(mktemp -d "$WORK/home.XXXXXX")
PG_NAME=""
DATABASE_URL=""
PIDS=()
STOPPED=""
ADMIN_KEY=""
CHANGE_KEY=""
CALL_KEY=""

cleanup() {
	local code=$?
	trap - EXIT INT TERM
	if [ -n "$STOPPED" ] || [ "$KEEP" = 1 ]; then
		keep_note
		exit "$code"
	fi
	local pid
	# ${PIDS[@]+...}: bash 3.2 (macOS) with set -u calls an empty "${PIDS[@]}" unbound.
	for pid in ${PIDS[@]+"${PIDS[@]}"}; do
		kill "$pid" 2>/dev/null || true
	done
	for pid in ${PIDS[@]+"${PIDS[@]}"}; do
		wait "$pid" 2>/dev/null || true
	done
	if [ -n "$PG_NAME" ]; then
		docker rm -f "$PG_NAME" >/dev/null 2>&1 || true
	fi
	if [ "$code" != 0 ] && [ -f "$WORK/bobr.log" ]; then
		echo "evals.sh: the last lines of bobr's log:" >&2
		tail -n 20 "$WORK/bobr.log" >&2 || true
	fi
	rm -rf "$WORK"
	exit "$code"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# keep_note prints how to reach and stop the stack left running.
keep_note() {
	cat >&2 <<EOF

evals.sh: the stack is still running.
  bobr       $BOBR (log $WORK/bobr.log)
  the app    $BOBR/#/evals, signed in with the admin key
  admin key  ${ADMIN_KEY:-}
  change key ${CHANGE_KEY:-}
  call key   ${CALL_KEY:-}
  PIDs       ${PIDS[*]:-none} (fake-a, fake-b, bobr)
  postgres   ${PG_NAME:-$DATABASE_URL}
  CLI        HOME=$EVALS_HOME BOBR_URL=$BOBR BOBR_KEY=<a key> $ROOT/bin/bobr ...
Stop it with:
  kill ${PIDS[*]:-}${PG_NAME:+; docker rm -f $PG_NAME}; rm -rf $WORK
EOF
}

# ---- Checks ----

STEP=0
PASSED=0
SKIPPED=0

# step N TITLE starts a step.
step() {
	STEP=$1
	echo "step $1: $2" >&2
}

# passed counts the current step as passed, and stops the run here when BOBR_EVALS_STOP_AFTER names it.
passed() {
	PASSED=$((PASSED + 1))
	echo "step $STEP passed" >&2
	stop_here "$STEP"
}

# stop_here POINT leaves the stack running and exits 0 when BOBR_EVALS_STOP_AFTER is POINT.
stop_here() {
	if [ "$STOP_AFTER" = "$1" ]; then
		STOPPED=1
		echo "evals.sh: stopped after $1, as BOBR_EVALS_STOP_AFTER asks: $PASSED steps passed, $SKIPPED skipped" >&2
		exit 0
	fi
}

# fail DESC WANT GOT stops the run.
fail() {
	echo "step $STEP: $1: want $2, got $3" >&2
	exit 1
}

# want_eq DESC EXPECTED ACTUAL
want_eq() {
	[ "$2" = "$3" ] || fail "$1" "$2" "$3"
}

# is_number VALUE
is_number() {
	[[ $1 =~ ^-?[0-9]+(\.[0-9]+)?([eE][-+]?[0-9]+)?$ ]]
}

# want_near DESC EXPECTED ACTUAL TOLERANCE: TOLERANCE is absolute.
want_near() {
	if ! is_number "$3" || ! awk -v e="$2" -v a="$3" -v t="$4" 'BEGIN { d = a - e; if (d < 0) d = -d; exit !(d <= t) }'; then
		fail "$1" "$2 within $4" "$3"
	fi
}

# want_cmp DESC OP LIMIT ACTUAL: ACTUAL OP LIMIT holds, OP one of < <= > >=.
want_cmp() {
	if ! is_number "$4" || ! awk -v l="$3" -v a="$4" -v op="$2" 'BEGIN {
		exit !((op == "<" && a < l) || (op == "<=" && a <= l) || (op == ">" && a > l) || (op == ">=" && a >= l))
	}'; then
		fail "$1" "$2 $3" "$4"
	fi
}

# want_exit DESC CODE COMMAND... runs COMMAND, keeps its stdout in $OUT and its stderr in $ERR, and
# checks its exit code.
OUT=""
ERR=""
want_exit() {
	local desc=$1 want=$2 code=0
	shift 2
	"$@" >"$WORK/out" 2>"$WORK/err" || code=$?
	OUT=$(cat "$WORK/out")
	ERR=$(cat "$WORK/err")
	if [ "$code" != "$want" ]; then
		fail "$desc" "exit $want" "exit $code: $(head -c 600 <<<"$OUT$ERR")"
	fi
}

# wait_for SECONDS DESC COMMAND... runs COMMAND every 2 seconds until it exits 0. When the time is up, the
# failure shows what COMMAND printed last.
wait_for() {
	local secs=$1 desc=$2 start=$SECONDS got
	shift 2
	until "$@" >"$WORK/wait.out" 2>&1; do
		if [ $((SECONDS - start)) -ge "$secs" ]; then
			got=$(head -c 400 "$WORK/wait.out")
			fail "$desc" "true within $secs seconds" "${got:-false}"
		fi
		sleep 2
	done
}

# j FILTER reads $OUT, the output of the last want_exit, with jq -r.
j() {
	jq -r "$@" <<<"$OUT"
}

# ---- bobr, its keys and its helpers ----

# bobr runs the CLI with the clean HOME, bobr's URL and the key `as` chose.
bobr() {
	HOME=$EVALS_HOME BOBR_URL=$BOBR "$ROOT/bin/bobr" "$@"
}

# as ROLE sets BOBR_KEY to the key of that role for the commands that follow.
as() {
	case $1 in
	admin) BOBR_KEY=$ADMIN_KEY ;;
	change) BOBR_KEY=$CHANGE_KEY ;;
	call) BOBR_KEY=$CALL_KEY ;;
	esac
	export BOBR_KEY
}

# api METHOD PATH [BODY] calls bobr's API with BOBR_KEY and prints the body; any status but 200 fails.
api() {
	local status
	status=$(curl -sS -o "$WORK/api.out" -w '%{http_code}' -X "$1" -H "Authorization: Bearer $BOBR_KEY" \
		-H 'Content-Type: application/json' ${3:+--data "$3"} "$BOBR$2") || fail "$1 $2" "an answer" "no answer"
	[ "$status" = 200 ] || fail "$1 $2" 200 "$status: $(head -c 300 "$WORK/api.out")"
	cat "$WORK/api.out"
}

# calls_of RUN prints every ledger row of a run as one JSON array, paging bobr calls list. It waits a second
# first: the ledger writes a row up to 200 ms after its call answers.
calls_of() {
	local cursor=""
	sleep 1
	echo '[]' >"$WORK/calls.json"
	while :; do
		bobr calls list --run "$1" --limit 200 ${cursor:+--cursor "$cursor"} --json >"$WORK/page.json" ||
			fail "bobr calls list --run $1" "exit 0" "an error: $(head -c 300 "$WORK/page.json")"
		jq -s '.[0] + .[1].calls' "$WORK/calls.json" "$WORK/page.json" >"$WORK/calls.next"
		mv "$WORK/calls.next" "$WORK/calls.json"
		cursor=$(jq -r '.next_cursor // ""' "$WORK/page.json")
		[ -n "$cursor" ] || break
	done
	cat "$WORK/calls.json"
}

# run_ended RUN prints a run's status; for wait_for, it succeeds once the run is not running.
run_ended() {
	local status
	status=$(bobr eval show "$1" --json | jq -r .status)
	echo "$status"
	[ "$status" != running ]
}

# wait_run RUN waits up to 60 seconds for a run to end, then reads it into $OUT.
wait_run() {
	wait_for 60 "run $1 ends" run_ended "$1"
	want_exit "bobr eval show $1" 0 bobr eval show "$1" --json
}

# results prints the result count of the run in $OUT: the sum over its candidates.
results() {
	j '[.summary.candidates[]?.n] | add // 0'
}

# make_calls N makes N native calls on support.reply with the call key, ids in $WORK/calls.txt.
make_calls() {
	BOBR_URL=$BOBR BOBR_KEY=$CALL_KEY scripts/acceptance/make-calls.sh "$1" >"$WORK/calls.txt" 2>"$WORK/calls.err" ||
		fail "make-calls.sh $1" "exit 0" "$(head -c 300 "$WORK/calls.err")"
	want_eq "make-calls.sh $1: call ids" "$1" "$(grep -c . "$WORK/calls.txt")"
	sleep 1 # the ledger writes a row up to 200 ms after its call answers
}

# native_call [HEADER] makes one native call with the call key and an extra header: its status in
# $STATUS, its body in $BODY and its headers in $WORK/native.headers.
native_call() {
	STATUS=$(curl -sS -o "$WORK/native.body" -D "$WORK/native.headers" -w '%{http_code}' -X POST \
		-H "Authorization: Bearer $CALL_KEY" -H 'Content-Type: application/json' ${1:+-H "$1"} \
		--data "{\"operation\": \"support.reply\", \"request\": {\"messages\": [{\"role\": \"user\", \"content\": [{\"type\": \"text\", \"text\": \"Where is my order? [sdk-$RANDOM]\"}]}]}}" \
		"$BOBR/v1/calls") || fail "POST /v1/calls" "an answer" "no answer"
	BODY=$(cat "$WORK/native.body")
}

# header NAME prints a header of the last native call; the name is matched without regard to case.
header() {
	tr -d '\r' <"$WORK/native.headers" | grep -i "^$1:" | head -n 1 | sed 's/^[^:]*:[[:space:]]*//'
}

# gate EXIT ARGS... runs bobr eval gate ARGS --json and checks its exit code; its output is in $OUT.
gate() {
	local code=$1
	shift
	want_exit "bobr eval gate $*" "$code" bobr eval gate "$@" --json
}

# has_reason TEXT checks that the gate in $OUT gave the reason TEXT.
has_reason() {
	want_eq "a gate reason \"$1\"" true "$(j --arg r "$1" '.reasons | index($r) != null')"
}

# ---- The stack ----

if { [ "$KEEP" = 1 ] || [ -n "$STOP_AFTER" ]; } && command -v pnpm >/dev/null 2>&1; then
	echo "evals.sh: make web, so bobr serves the app" >&2
	make web >"$WORK/web.log" 2>&1 || {
		tail -n 40 "$WORK/web.log" >&2
		echo "evals.sh: make web failed" >&2
		exit 1
	}
fi
echo "evals.sh: make build" >&2
make build >"$WORK/build.log" 2>&1 || {
	cat "$WORK/build.log" >&2
	echo "evals.sh: make build failed" >&2
	exit 1
}

if [ -n "${BOBR_EVALS_DATABASE_URL:-}" ]; then
	DATABASE_URL=$BOBR_EVALS_DATABASE_URL
else
	PG_NAME="bobr-evals-pg-$(od -An -tx1 -N6 /dev/urandom | tr -d ' \n')"
	echo "evals.sh: starting Postgres in the container $PG_NAME" >&2
	docker run -d --name "$PG_NAME" -e POSTGRES_PASSWORD=bobr -p 127.0.0.1::5432 postgres:17 >/dev/null
	pg_port=""
	for _ in $(seq 60); do
		pg_port=$(docker port "$PG_NAME" 5432/tcp 2>/dev/null | sed -n '1s/.*://p')
		# Over TCP: the server initdb starts first listens only on the socket.
		if [ -n "$pg_port" ] && docker exec "$PG_NAME" pg_isready -q -h 127.0.0.1 -U postgres 2>/dev/null; then
			break
		fi
		pg_port=""
		sleep 1
	done
	if [ -z "$pg_port" ]; then
		echo "evals.sh: Postgres in $PG_NAME did not get ready in 60 seconds" >&2
		exit 1
	fi
	DATABASE_URL="postgres://postgres:bobr@127.0.0.1:$pg_port/postgres?sslmode=disable"
fi

echo "evals.sh: starting the fake vendors fake-a on 9901 and fake-b on 9902" >&2
for port in 9901 9902; do
	bin/fakevendor -listen "127.0.0.1:$port" -rules examples/evals/fake-rules.json >"$WORK/fake-$port.log" 2>&1 &
	PIDS+=("$!")
done
# The answer must come while our fake vendor runs: one that failed to bind exits, and another process on
# its port may answer instead.
for i in 0 1; do
	port=$((9901 + i))
	pid=${PIDS[$i]}
	start=$SECONDS
	until kill -0 "$pid" 2>/dev/null && curl -fsS -o /dev/null "http://127.0.0.1:$port/_fake/rules" 2>/dev/null; do
		if ! kill -0 "$pid" 2>/dev/null; then
			cat "$WORK/fake-$port.log" >&2
			echo "evals.sh: the fake vendor on $port exited" >&2
			exit 1
		fi
		if [ $((SECONDS - start)) -ge 30 ]; then
			cat "$WORK/fake-$port.log" >&2
			echo "evals.sh: the fake vendor on $port did not answer in 30 seconds" >&2
			exit 1
		fi
		sleep 0.2
	done
done

echo "evals.sh: starting bobr on $BOBR, log $WORK/bobr.log" >&2
HOME=$EVALS_HOME BOBR_DATABASE_URL=$DATABASE_URL BOBR_LISTEN="127.0.0.1:$PORT" BOBR_MASTER_KEY=$(head -c 32 /dev/urandom | base64) \
	BOBR_OUTBOUND_PRIVATE=allow "$ROOT/bin/bobr" serve >>"$WORK/bobr.log" 2>&1 &
BOBR_PID=$!
PIDS+=("$BOBR_PID")
start=$SECONDS
until kill -0 "$BOBR_PID" 2>/dev/null && curl -fsS -o /dev/null "$BOBR/healthz" 2>/dev/null; do
	if ! kill -0 "$BOBR_PID" 2>/dev/null; then
		echo "evals.sh: bobr serve exited; its log:" >&2
		tail -n 40 "$WORK/bobr.log" >&2
		exit 1
	fi
	if [ $((SECONDS - start)) -ge 60 ]; then
		echo "evals.sh: bobr did not answer GET /healthz in 60 seconds" >&2
		exit 1
	fi
	sleep 0.5
done

# ---- The foundation's steps 1 and 2, the keys and the change webhook ----

echo "evals.sh: the foundation's steps 1 and 2, the keys and the change webhook" >&2
unset BOBR_KEY
want_exit "bobr init" 0 bobr init --project demo --json
ADMIN_KEY=$(j .key)
as admin
want_exit "vendor add fake-a" 0 bobr vendor add fake-a --adapter openai --base-url http://127.0.0.1:9901/v1
want_exit "vendor add fake-b" 0 bobr vendor add fake-b --adapter anthropic --base-url http://127.0.0.1:9902
want_exit "model add small-1" 0 bobr model add small-1 --tier fake-a --tier fake-b --price-input 1 --price-output 2 --thinking-levels low,medium,high
want_exit "group add support" 0 bobr group add support
want_exit "op add support.reply" 0 bobr op add support.reply --group support --model small-1 --thinking low --max-tokens 512
want_exit "key create evals-change" 0 bobr key create evals-change --role change --reason "eval demo" --json
CHANGE_KEY=$(j .key)
want_exit "key create evals-call" 0 bobr key create evals-call --role call --reason "eval demo" --json
CALL_KEY=$(j .key)
want_exit "set settings project: the change webhook" 0 bobr set settings project \
	--patch "{\"change_webhook_url\": \"$FAKE_A/hook/changes\"}" --reason "eval demo"

# ---- Step 1 ----

step 1 "Register"
as admin
want_exit "bobr apply demo.yaml" 0 bobr apply examples/evals/demo.yaml --reason "eval demo"
want_exit "bobr judge status helpful" 0 bobr judge status helpful --json
want_eq "judge status helpful" uncalibrated "$(j .status)"
want_exit "bobr audit list --kind judge" 0 bobr audit list --kind judge --json
want_eq "change rows of kind judge" 2 "$(j '.changes | length')"
want_exit "bobr list judge" 0 bobr list judge --json
want_eq "judges" helpful,helpful-pair "$(j '[.[].name] | sort | join(",")')"
want_exit "bobr get suite support-quality" 0 bobr get suite support-quality --json
want_eq "support-quality's scorers" regex,judge "$(j '[.spec.scorers[].type] | join(",")')"
want_exit "bobr set judge stray" 5 bobr set judge stray --spec '{"rubric": "missing", "kind": "classify", "model": "judge-1"}' --reason "eval demo"
want_eq "set judge stray names the rubric missing" true \
	"$(grep -qF 'judge stray names rubric missing, which does not exist' <<<"$OUT$ERR" && echo true || echo false)"
want_exit "bobr audit list --kind judge" 0 bobr audit list --kind judge --json
want_eq "change rows of kind judge after set judge stray" 2 "$(j '.changes | length')"
want_exit "bobr get judge stray" 5 bobr get judge stray --json
passed

# ---- Step 2 ----

step 2 "Dataset"
want_exit "bobr dataset create support-gold" 0 bobr dataset create support-gold --op support.reply
want_exit "bobr dataset add support-gold" 0 bobr dataset add support-gold --file examples/evals/support-gold.jsonl --json
want_eq "dataset add" 40,0,0 "$(j '"\(.added),\(.changed),\(.unchanged)"')"
want_exit "bobr dataset show support-gold" 0 bobr dataset show support-gold --json
want_eq "dataset show: cases, dev, holdout" 40,34,6 "$(j '"\(.cases),\(.dev),\(.holdout)"')"
want_exit "bobr audit list --kind dataset" 0 bobr audit list --kind dataset --limit 500 --json
dataset_rows=$(j '.changes | length')
want_exit "bobr dataset add support-gold again" 0 bobr dataset add support-gold --file examples/evals/support-gold.jsonl --json
want_eq "dataset add again" 0,0,40 "$(j '"\(.added),\(.changed),\(.unchanged)"')"
want_exit "bobr audit list --kind dataset" 0 bobr audit list --kind dataset --limit 500 --json
want_eq "change rows of kind dataset after the same add" "$dataset_rows" "$(j '.changes | length')"
passed

# ---- Step 3 ----

step 3 "Smoke run"
want_exit "bobr spend, production" 0 bobr spend --by operation --source gateway --tagged=false --json
prod_spend=$(j -c .rows)
want_exit "bobr eval run support-smoke" 0 bobr eval run --suite support-smoke --candidate variant:default --split dev --json
SMOKE_RUN=$(j .id)
want_eq "status" "done" "$(j .status)"
want_eq "results" 34 "$(results)"
want_eq "score" 1 "$(j .summary.candidates[0].score)"
rows=$(calls_of "$SMOKE_RUN")
want_eq "calls list --run: rows" 34 "$(jq length <<<"$rows")"
want_eq "calls list --run: rows on support.reply with the run and source eval" 34 \
	"$(jq --arg r "$SMOKE_RUN" '[.[] | select(.operation == "support.reply" and .run == $r and .source == "eval")] | length' <<<"$rows")"
want_exit "bobr spend, production" 0 bobr spend --by operation --source gateway --tagged=false --json
want_eq "production spend" "$prod_spend" "$(j -c .rows)"
want_exit "bobr spend --by run" 0 bobr spend --by run --run "$SMOKE_RUN" --json
want_eq "spend --by run: the run's calls" 34 "$(j --arg r "$SMOKE_RUN" '[.rows[] | select(.key == $r) | .calls] | add // 0')"
want_cmp "spend --by run: the run's cost" ">" 0 "$(j --arg r "$SMOKE_RUN" '[.rows[] | select(.key == $r) | .cost_usd] | add // 0')"
passed

# ---- Step 4 ----

step 4 "Judge run"
want_exit "bobr eval run support-quality" 0 bobr eval run --suite support-quality --candidate variant:default --split dev --json
JUDGE_RUN=$(j .id)
want_eq "results, scored, grader errors" 34,33,1 "$(j '.summary.candidates[0] | "\(.n),\(.scored),\(.grader_errors)"')"
want_near "score" 0.939 "$(j .summary.candidates[0].score)" 0.0005
want_near "Wilson low" 0.804 "$(j .summary.candidates[0].low)" 0.0005
want_near "Wilson high" 0.983 "$(j .summary.candidates[0].high)" 0.0005
want_eq "interval" wilson "$(j .summary.candidates[0].interval)"
want_cmp "spent_usd" ">" 0.05 "$(j .spent_usd)"
JUDGE_SCORE=$(j .summary.candidates[0].score)
want_exit "bobr eval explain c05" 0 bobr eval explain "$JUDGE_RUN" c05 --json
want_eq "c05" grader_error "$(j '.results[0].state')"
rows=$(calls_of "$JUDGE_RUN")
want_eq "judge rows with the run's tag, source eval and no capture" 34 \
	"$(jq --arg r "$JUDGE_RUN" '[.[] | select(.operation == "eval.judge.helpful" and .run == $r and .source == "eval" and (.has_capture | not))] | length' <<<"$rows")"
passed

# ---- Step 5 ----

step 5 "Reuse"
want_exit "bobr eval run support-quality again" 0 bobr eval run --suite support-quality --candidate variant:default --split dev --json
want_eq "reused" 34 "$(j .summary.candidates[0].reused)"
want_eq "score" "$JUDGE_SCORE" "$(j .summary.candidates[0].score)"
want_eq "spent_usd" 0 "$(j .spent_usd)"
want_eq "calls list --run: rows" 0 "$(calls_of "$(j .id)" | jq length)"
passed

# ---- Step 6 ----

step 6 "Explain and held-out hygiene"
want_exit "bobr eval explain c12" 0 bobr eval explain "$JUDGE_RUN" c12 --json
want_eq "c12's output holds BAD reply" true "$(j '.results[0].output | tostring | contains("BAD reply")')"
want_eq "c12 decided_by" helpful "$(j '.results[0].decided_by')"
want_eq "c12's judge choice, version, a reason" no,1,true \
	"$(j '[.results[0].scores[] | select(.source == "judge")][0] | "\(.choice),\(.judge_version),\((.reason // "") != "")"')"
want_exit "bobr eval run --split holdout" 0 bobr eval run --suite support-quality --candidate variant:default --split holdout --json
HOLD_RUN=$(j .id)
as change
want_exit "bobr eval explain c09 with a change key" 5 bobr eval explain "$HOLD_RUN" c09 --json
want_eq "error code" forbidden "$(j .error.code)"
want_eq "the message says held-out case" true "$(j '.error.message | contains("held-out case")')"
want_exit "bobr eval show with a change key" 0 bobr eval show "$HOLD_RUN" --json
want_eq "the held-out run's aggregate score is shown" true "$(j '.summary.candidates[0].score != null')"
# The held-out run's generation calls keep no capture a change key can read: their requests are the cases.
gen_calls=$(calls_of "$HOLD_RUN" | jq -r '.[] | select(.operation == "support.reply") | .call_id')
want_eq "the held-out run's generation calls" 6 "$(grep -c . <<<"$gen_calls")"
for call in $gen_calls; do
	status=$(curl -sS -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $CHANGE_KEY" "$BOBR/admin/v1/calls/$call/capture")
	want_eq "the capture of held-out generation call $call with a change key: 404 or 403" true \
		"$([ "$status" = 404 ] || [ "$status" = 403 ] && echo true || echo "false ($status)")"
done
as admin
passed

# ---- Step 7 ----

step 7 "Run cap"
want_exit "bobr eval run --cap 0.05" 0 bobr eval run --suite support-quality --candidate variant:default --split dev --fresh --cap 0.05 --json
CAP_RUN=$(j .id)
want_eq "status" stopped "$(j .status)"
want_eq "stop_reason" budget "$(j .stop_reason)"
want_cmp "spent_usd" "<=" 0.05 "$(j .spent_usd)"
want_eq "results" 34 "$(results)"
want_cmp "scored" "<" 34 "$(j .summary.candidates[0].scored)"
want_exit "bobr eval results" 0 bobr eval results "$CAP_RUN" --json
want_eq "results listed" 34 "$(j '.results | length')"
want_cmp "skipped results" ">" 0 "$(j '[.results[] | select(.status == "skipped")] | length')"
want_cmp "ledger rows blocked by the run's budget" ">" 0 \
	"$(calls_of "$CAP_RUN" | jq --arg b "run:$CAP_RUN" '[.[] | select(.error_kind == "budget" and .budget_action == "blocked" and .budget_name == $b)] | length')"
as change
want_exit "bobr eval run --cap 6 with a change key" 5 bobr eval run --suite support-quality --candidate variant:default --split dev --cap 6 --json
want_eq "error code" forbidden "$(j .error.code)"
as admin
passed

# ---- Step 8 ----

step 8 "New judge version"
want_exit "bobr apply judge-helpful-v2.yaml" 0 bobr apply examples/evals/judge-helpful-v2.yaml --reason "judge v2"
want_exit "bobr get judge helpful" 0 bobr get judge helpful --json
want_eq "judge helpful's version" 2 "$(j .version)"
want_exit "bobr judge status helpful" 0 bobr judge status helpful --json
want_eq "judge status helpful" uncalibrated "$(j .status)"
want_exit "bobr eval rescore" 0 bobr eval rescore "$JUDGE_RUN" --json
RESCORE_RUN=$(j .id)
wait_run "$RESCORE_RUN"
want_eq "rescore status" "done" "$(j .status)"
rows=$(calls_of "$RESCORE_RUN")
want_eq "rescore: candidate rows" 0 "$(jq '[.[] | select(.operation == "support.reply")] | length' <<<"$rows")"
want_eq "rescore: judge rows" 34 "$(jq '[.[] | select(.operation == "eval.judge.helpful")] | length' <<<"$rows")"
# bobr eval export's results carry their scores; bobr eval results lists results without them.
want_exit "bobr eval export of the rescore" 0 bobr eval export "$RESCORE_RUN" --json
want_eq "the rescore's cases with a judge score" 34 "$(j '[.[] | select(.type == "result") | .result | select(any(.scores[]?; .source == "judge"))] | length')"
want_eq "the rescore's judge versions" 2 "$(j '[.[] | select(.type == "result") | .result.scores[]? | select(.source == "judge") | .judge_version] | unique | join(",")')"
gate 0 --suite support-quality --candidate variant:concise
want_eq "gate variant:concise" pass "$(j .answer)"
has_reason "decided on the code checks"
has_reason "judge helpful v2 is uncalibrated: its scores are shown, not counted"
passed

# ---- Step 9 ----

step 9 "Labels"
want_exit "bobr label enqueue" 0 bobr label enqueue --rubric helpful --from-run "$RESCORE_RUN" --json
want_eq "items queued" 34 "$(j .added)"
want_eq "labels/next with a change key" 403 "$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $CHANGE_KEY" \
	-H 'Content-Type: application/json' --data '{"rubric": "helpful"}' "$BOBR/admin/v1/eval/labels/next")"
cat >&2 <<EOF
evals.sh: the app part of step 9 is a person's check: open $BOBR/#/labels signed in with the admin key.
  Labels shows item 1 of 34 with its input, its output and the criterion, and no judge choice; mark it
  and press Enter, and the judge's choice appears with the agreement so far.
EOF
stop_here labels
BOBR_URL=$BOBR BOBR_KEY=$ADMIN_KEY scripts/acceptance/label-session.sh examples/evals/labels.csv >"$WORK/labels.out" 2>"$WORK/labels.err" ||
	fail "label-session.sh" "exit 0" "$(head -c 300 "$WORK/labels.err")"
want_eq "label-session.sh" "labelled 34, skipped 0" "$(cat "$WORK/labels.out")"
want_exit "bobr label queues" 0 bobr label queues --json
want_eq "label queues" "helpful: 0 pending, 34 done" "$(j '.queues[] | select(.rubric == "helpful") | "\(.rubric): \(.pending) pending, \(.done) done"')"
want_exit "bobr dataset show labels.helpful" 0 bobr dataset show labels.helpful --json
want_eq "labels.helpful's cases" 34 "$(j .cases)"
passed

# ---- Step 10 ----

step 10 "Calibrate"
want_exit "bobr judge calibrate helpful" 0 bobr judge calibrate helpful --json
want_eq "status" gate "$(j .status)"
want_eq "held-out pairs" 19 "$(j .calibration.metrics.criteria[0].held_out)"
read -r kappa kappa_low kappa_high <<<"$(j '.calibration.metrics.criteria[0] | "\(.kappa) \(.kappa_lower) \(.kappa_upper)"')"
want_eq "kappa [low, high], to 2 decimals" "1.00 [1.00, 1.00]" "$(printf '%.2f [%.2f, %.2f]' "$kappa" "$kappa_low" "$kappa_high")"
want_eq "dev labels: disagreements, grader errors" 1,1 "$(j '.calibration.metrics.dev | "\(.disagreements),\(.grader_errors)"')"
# The calibration counts its disagreements without naming them: the labelled verdicts are step 8's, so the
# one case where its judge chose otherwise than labels.csv is the disagreement.
want_exit "bobr eval export of the rescore" 0 bobr eval export "$RESCORE_RUN" --json
want_eq "the cases where the judge and labels.csv differ" c14 "$(jq -r -R -s --argjson res "$OUT" '
	[split("\n")[1:][] | select(. != "") | split(",") | {key: .[0], value: .[1]}] | from_entries as $label |
	[$res[] | select(.type == "result") | .result | .case_id as $c | .scores[]? |
		select(.source == "judge" and (.choice // "") != "" and .choice != $label[$c]) | $c] |
	unique | join(",")' examples/evals/labels.csv)"
want_exit "bobr audit list --kind judge_status" 0 bobr audit list --kind judge_status --json
want_eq "judge_status rows" 1 "$(j '.changes | length')"
want_eq "the judge_status row" "uncalibrated gate system" "$(j '.changes[0] | "\(.before.status) \(.after.status) \(.actor_kind)"')"
STATUS_CHANGE=$(j .changes[0].id)
# delivered prints how many deliveries of the judge_status row fake-a's /hook/changes holds; it succeeds at 1 or more.
delivered() {
	local n
	n=$(curl -fsS "$FAKE_A/_fake/requests?path=/hook/changes" |
		jq --argjson id "$STATUS_CHANGE" '[.requests[] | select(.body.id == $id and .body.kind == "judge_status")] | length')
	echo "$n"
	[ "$n" -ge 1 ]
}
wait_for 30 "the change webhook received the judge_status row" delivered
passed

# ---- Step 11 ----

step 11 "Gate"
gate 7 --suite support-quality --candidate model:small-2 --baseline variant:default
want_eq "gate model:small-2" regression "$(j .answer)"
want_eq "gate model:small-2: cases" 6 "$(j .n)"
want_near "gate model:small-2: diff" -0.667 "$(j .diff.value)" 0.01
want_eq "a held-out case id in the gate's output" "" "$(grep -oE '\bc(09|25|27|28|32|40)\b' <<<"$OUT$ERR" | head -n 1)"
gate 0 --suite support-quality --candidate variant:concise --baseline variant:default
want_eq "gate variant:concise" pass "$(j .answer)"
want_exit "bobr eval run support-pairwise" 0 bobr eval run --suite support-pairwise --candidate model:small-2 --baseline variant:default --split dev --json
want_eq "flip_rate" 1 "$(j .summary.pairwise[0].flip_rate)"
want_eq "every pair a tie" true "$(j '.summary.pairwise[0] | .pairs > 0 and .ties == .pairs')"
passed

# ---- Step 12 ----

step 12 "Demotion"
want_exit "bobr apply judge-model-v2.yaml" 0 bobr apply examples/evals/judge-model-v2.yaml
# demoted prints the judge's status and reason; it succeeds at advisory for the model change.
demoted() {
	local got
	got=$(bobr judge status helpful --json | jq -r '"\(.status) (\(.reason // ""))"')
	echo "$got"
	[ "$got" = "advisory (model judge-1 changed: the vendor model at fake-a is now judge-1-v2)" ]
}
wait_for 60 "judge helpful advisory (model judge-1 changed: the vendor model at fake-a is now judge-1-v2)" demoted
gate 0 --suite support-quality --candidate model:small-2 --baseline variant:default
want_eq "gate model:small-2, the judge advisory" pass "$(j .answer)"
has_reason "decided on the code checks"
has_reason "judge helpful v2 is advisory (model judge-1 changed: the vendor model at fake-a is now judge-1-v2): its scores are shown, not counted"
want_exit "bobr judge calibrate helpful" 0 bobr judge calibrate helpful --json
want_eq "status after calibrate" gate "$(j .status)"
gate 7 --suite support-quality --candidate model:small-2 --baseline variant:default
want_eq "gate model:small-2 after calibrate" regression "$(j .answer)"
passed

# ---- Step 13 ----

step 13 "Subscription runner, faked"
want_exit "bobr eval run runner:claude/haiku" 0 env BOBR_RUNNER_CLAUDE_BIN="$ROOT/bin/fake-runner" \
	HOME="$EVALS_HOME" BOBR_URL="$BOBR" "$ROOT/bin/bobr" eval run --suite support-quality --candidate runner:claude/haiku --split dev --json
RUNNER_RUN=$(j .id)
want_eq "executor" client "$(j .executor)"
want_eq "results" 34 "$(results)"
rows=$(calls_of "$RUNNER_RUN")
want_eq "runner rows" 34 "$(jq '[.[] | select(.vendor == "runner.claude")] | length' <<<"$rows")"
want_eq "runner rows: model haiku, cost 0, cost source subscription, source eval, not trusted" 34 \
	"$(jq '[.[] | select(.vendor == "runner.claude" and .model == "haiku" and .cost_usd == 0 and .cost_source == "subscription" and .source == "eval" and .trusted == false)] | length' <<<"$rows")"
want_cmp "judge rows" ">" 0 "$(jq '[.[] | select(.operation == "eval.judge.helpful")] | length' <<<"$rows")"
want_eq "judge rows that cost nothing" 0 "$(jq '[.[] | select(.operation == "eval.judge.helpful" and .cost_usd <= 0)] | length' <<<"$rows")"
want_exit "bobr eval list" 0 bobr eval list --json
runs_before=$(j -c '[.runs[].id]')
want_exit "bobr eval run runner:claude/haiku on an API key" 1 env BOBR_RUNNER_CLAUDE_BIN="$ROOT/bin/fake-runner" FAKE_RUNNER_API_KEY_SOURCE=ANTHROPIC_API_KEY \
	HOME="$EVALS_HOME" BOBR_URL="$BOBR" "$ROOT/bin/bobr" eval run --suite support-quality --candidate runner:claude/haiku --split dev --json
want_eq "the failure names the proof" true "$(grep -q apiKeySource <<<"$OUT$ERR" && echo true || echo false)"
want_exit "bobr eval list" 0 bobr eval list --json
for run in $(j -r --argjson before "$runs_before" '[.runs[].id] - $before | .[]'); do
	want_exit "bobr eval show $run" 0 bobr eval show "$run" --json
	want_eq "the failed runner run's results" 0 "$(results)"
	want_eq "the failed runner run's ledger rows" 0 "$(calls_of "$run" | jq length)"
done
want_exit "bobr eval start runner:claude/haiku" 5 bobr eval start --suite support-quality --candidate runner:claude/haiku --json
want_eq "error code" invalid "$(j .error.code)"
passed

# ---- Step 14 ----

step 14 "Subscription runners, real"
ran=0
for tool in claude codex opencode; do
	case $tool in
	claude) model=${BOBR_EVALS_CLAUDE_MODEL:-haiku} ;;
	codex) model=${BOBR_EVALS_CODEX_MODEL:-} ;;
	opencode) model=${BOBR_EVALS_OPENCODE_MODEL:-} ;;
	esac
	var=BOBR_EVALS_$(tr '[:lower:]' '[:upper:]' <<<"$tool")_MODEL
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "step 14 $tool skipped: $tool is not on PATH" >&2
		continue
	fi
	if [ -z "$model" ]; then
		echo "step 14 $tool skipped: set $var to a model your subscription offers" >&2
		continue
	fi
	# The tools keep their sign-in in your own HOME.
	check=$(HOME=$OWN_HOME BOBR_URL=$BOBR "$ROOT/bin/bobr" runner check "$tool" --json 2>"$WORK/check.err" || true)
	if [ "$(jq -r '.runners[0].subscription // false' <<<"$check" 2>/dev/null)" != true ]; then
		echo "step 14 $tool skipped: bobr runner check $tool reports no subscription: $(jq -r '.runners[0].detail // empty' <<<"$check" 2>/dev/null || head -c 200 <<<"$check")" >&2
		continue
	fi
	ran=$((ran + 1))
	want_exit "bobr runner check $tool" 0 env HOME="$OWN_HOME" BOBR_URL="$BOBR" "$ROOT/bin/bobr" runner check "$tool"
	want_eq "bobr runner check $tool prints its version and subscription: yes" true \
		"$(grep -qE "^$tool [^ ]+: subscription: yes" <<<"$OUT" && echo true || echo false)"
	# --fresh: step 13's fake runner already answered runner:claude/haiku, and a run would reuse its answers.
	want_exit "bobr eval run runner:$tool/$model" 0 env HOME="$OWN_HOME" BOBR_URL="$BOBR" "$ROOT/bin/bobr" eval run \
		--suite support-quality --candidate "runner:$tool/$model" --split dev --sample 5 --fresh --json
	want_eq "$tool: results, generated" 5,5 "$(j '.summary.candidates[0] | "\(.n),\(.generated)"')"
	rows=$(calls_of "$(j .id)")
	want_eq "$tool: candidate rows" 5 "$(jq --arg v "runner.$tool" '[.[] | select(.vendor == $v)] | length' <<<"$rows")"
	want_eq "$tool: candidate rows that cost something" 0 "$(jq --arg v "runner.$tool" '[.[] | select(.vendor == $v and .cost_usd != 0)] | length' <<<"$rows")"
	echo "step 14 $tool passed" >&2
done
if [ "$ran" = 0 ]; then
	SKIPPED=$((SKIPPED + 1))
	echo "step 14 skipped: no runner ran" >&2
	stop_here 14
else
	passed
fi

# ---- Step 15 ----

step 15 "From calls, backfill, sensitive"
make_calls 30
PROD_CALL=$(head -n 1 "$WORK/calls.txt")
want_exit "bobr dataset create from-prod" 0 bobr dataset create from-prod --op support.reply
want_exit "bobr dataset add from-prod --from-calls" 0 bobr dataset add from-prod --from-calls --op support.reply --since 1h --sample 10 --json
want_eq "cases added from calls" 10 "$(j .added)"
want_exit "bobr dataset export from-prod" 0 bobr dataset export from-prod --include-holdout
want_eq "from-prod's cases" 10 "$(grep -c . <<<"$OUT")"
want_eq "from-prod's cases with a recorded output" 10 "$(jq -s '[.[] | select(.recorded != null)] | length' <<<"$OUT")"
want_exit "bobr eval backfill --since 1h" 0 bobr eval backfill --suite support-quality --since 1h --sample 1 --json
wait_run "$(j .id)"
BACKFILL_RUN=$(j .id)
want_eq "backfill: status, results, candidate" done,30,recorded "$(j '"\(.status),\(.summary.candidates[0].n),\(.summary.candidates[0].candidate)"')"
want_eq "backfill: ledger rows by operation" "eval.judge.helpful=30" \
	"$(calls_of "$BACKFILL_RUN" | jq -r 'group_by(.operation) | map("\(.[0].operation)=\(length)") | join(",")')"
want_exit "bobr score list --call" 0 bobr score list --call "$PROD_CALL" --json
want_eq "the call's helpful score from the judge" true "$(j '[.scores[] | select(.name == "helpful" and .source == "judge")] | length > 0')"
sleep 1
MARK=$(date -u +%FT%TZ)
want_exit "bobr op set support.reply --sensitive" 0 bobr op set support.reply --sensitive --reason "eval demo"
make_calls 5
want_exit "bobr eval backfill --since $MARK" 0 bobr eval backfill --suite support-quality --since "$MARK" --sample 1 --json
wait_run "$(j .id)"
want_eq "backfill of the sensitive calls: results" 0 "$(results)"
want_eq "backfill of the sensitive calls: skipped_no_capture" 5 "$(j .summary.funnel.skipped_no_capture)"
want_exit "bobr op set support.reply --sensitive=false" 0 bobr op set support.reply --sensitive=false --reason "eval demo"
passed

# ---- Step 16 ----

step 16 "Online"
want_exit "bobr apply suite-online.yaml" 0 bobr apply examples/evals/suite-online.yaml --reason "online"
make_calls 5
# online_done prints the online runs; it succeeds once one is done with 5 results, sampled 5, skipped_sampling 0.
online_done() {
	curl -fsS -H "Authorization: Bearer $ADMIN_KEY" "$BOBR/admin/v1/eval/runs?kind=online&suite=support-quality" >"$WORK/online.json" || return 1
	jq -c '[.runs[] | {status, n: ([.summary.candidates[]?.n] | add // 0), funnel: .summary.funnel}]' "$WORK/online.json"
	jq -e '[.runs[] | select(.kind == "online" and .status == "done" and ([.summary.candidates[]?.n] | add // 0) == 5 and
		.summary.funnel.sampled == 5 and .summary.funnel.skipped_sampling == 0)] | length > 0' "$WORK/online.json" >/dev/null
}
# The loop ticks every minute and a window is due 2 minutes after the suite write: 240 seconds leaves a minute over.
wait_for 240 "an online run of 5 results, sampled 5, skipped_sampling 0" online_done
passed

# ---- Step 17 ----

step 17 "Scores from an app"
native_call
want_eq "a native call with the call key" 200 "$STATUS"
SDK_CALL=$(header X-Bobr-Call-Id)
want_eq "the call has an id" true "$([ -n "$SDK_CALL" ] && echo true || echo false)"
if [ "${BOBR_EVALS_SKIP_SDK:-}" = 1 ]; then
	echo "evals.sh: BOBR_EVALS_SKIP_SDK=1, so step 17 posts the two scores with curl, not the SDK" >&2
	as call
	for value in 1 0; do
		api POST /v1/scores "{\"scores\": [{\"call_id\": \"$SDK_CALL\", \"name\": \"user_rating\", \"value\": $value, \"external_id\": \"fb-1\"}]}" >/dev/null
	done
else
	echo "evals.sh: building the TypeScript SDK" >&2
	(cd sdk/typescript && npm ci && npm run build) >"$WORK/sdk.log" 2>&1 || fail "npm ci && npm run build in sdk/typescript" "exit 0" "$(tail -n 5 "$WORK/sdk.log")"
	want_exit "score() twice with the TypeScript SDK" 0 env BOBR_URL="$BOBR" BOBR_KEY="$CALL_KEY" CALL_ID="$SDK_CALL" \
		SDK="file://$ROOT/sdk/typescript/dist/src/index.js" node --input-type=module -e '
const { Bobr } = await import(process.env.SDK);
const bobr = new Bobr({ url: process.env.BOBR_URL, key: process.env.BOBR_KEY });
for (const value of [1, 0]) {
  const r = await bobr.score(process.env.CALL_ID, { name: "user_rating", value, externalId: "fb-1" });
  if (!r.ok) { console.error(`score ${value}: ${r.error.code} ${r.error.status}`); process.exit(1); }
}'
fi
as admin
want_exit "bobr score list --call" 0 bobr score list --call "$SDK_CALL" --json
want_eq "the call's user_rating scores: value, source" "0 feedback" "$(j '[.scores[] | select(.name == "user_rating") | "\(.value) \(.source)"] | join(",")')"
passed

# ---- Step 18 ----

step 18 "Import"
# import_check DESC RESULTS ARGS... imports a file and checks it made one run of kind import with RESULTS
# results and the scores the import counted, every one of source imported; the run's id is in $IMPORT_RUN.
import_check() {
	local desc=$1 n=$2 scores
	shift 2
	want_exit "bobr eval import $desc" 0 bobr eval import "$@" --json
	want_eq "$desc: runs of kind import, results" "1 import,$n" "$(j '"\(.runs | length) \(.runs[0].kind),\(.results)"')"
	IMPORT_RUN=$(j .runs[0].id)
	scores=$(j .scores)
	want_cmp "$desc: scores imported" ">" 0 "$scores"
	want_exit "bobr eval results $IMPORT_RUN" 0 bobr eval results "$IMPORT_RUN" --json
	want_eq "$desc: results listed" "$n" "$(j '.results | length')"
	# bobr eval export's results carry their scores; bobr eval results lists results without them.
	want_exit "bobr eval export $IMPORT_RUN" 0 bobr eval export "$IMPORT_RUN" --json
	want_eq "$desc: scores exported, those not of source imported" "$scores 0" \
		"$(j '[.[] | select(.type == "result") | .result.scores[]?] | "\(length) \([.[] | select(.source != "imported")] | length)"')"
}
import_check promptfoo 10 --format promptfoo --file examples/evals/promptfoo-results.json
import_check inspect 6 --format inspect --file examples/evals/inspect-log.json
import_check json 8 --format json --file examples/evals/kit-results.json --map examples/evals/kit-map.yaml
gate 8 --suite support-quality --candidate variant:default --baseline "recorded:$IMPORT_RUN/small-1"
want_eq "gate against an imported baseline" undecided "$(j .answer)"
# counted prints the examples the newest calibration counted and those two people labelled.
counted() {
	j '.calibration.metrics | "\(.criteria[0].held_out + .dev.pairs + .dev.grader_errors) \(.people_items)"'
}
want_exit "bobr judge status helpful" 0 bobr judge status helpful --json
read -r examples_before people_before <<<"$(counted)"
want_exit "bobr label import" 0 bobr label import --file examples/evals/labels-old.csv --json
want_eq "labels imported" 12 "$(j .labels)"
want_exit "bobr judge calibrate helpful" 0 bobr judge calibrate helpful --json
read -r examples_after people_after <<<"$(counted)"
want_cmp "examples calibrate counts after the import" ">" "$examples_before" "$examples_after"
want_cmp "examples two people labelled after the import" ">" "$people_before" "$people_after"
passed

# ---- Step 19 ----

step 19 "Daily cap"
want_exit "bobr set settings project: daily cap 0.01" 0 bobr set settings project --patch '{"tests": {"daily_cap_usd": 0.01}}' --reason "eval demo"
want_exit "bobr eval start" 0 bobr eval start --suite support-quality --candidate variant:default --split dev --fresh --json
CAPPED_RUN=$(j .id)
# paused prints the run's status; it succeeds at paused.
paused() {
	local status
	status=$(bobr eval show "$CAPPED_RUN" --json | jq -r .status)
	echo "$status"
	[ "$status" = paused ]
}
wait_for 60 "run $CAPPED_RUN paused" paused
want_exit "bobr eval show" 0 bobr eval show "$CAPPED_RUN" --json
want_eq "stop_reason" daily_cap "$(j .stop_reason)"
want_eq "resume_at is the next UTC midnight" true \
	"$(j '(.resume_at | sub("\\.[0-9]+"; "") | sub("\\+00:00$"; "Z") | fromdateiso8601) == (now | floor | . - (. % 86400) + 86400)')"
want_eq "results" 0 "$(results)"
native_call "X-Bobr-Run: try-1"
want_eq "a call with X-Bobr-Run try-1" 429 "$STATUS"
want_eq "its error code" budget_exceeded "$(jq -r .error.code <<<"$BODY")"
want_eq "X-Bobr-Budget names tests:daily" true "$(header X-Bobr-Budget | grep -qF 'name="tests:daily"' && echo true || echo false)"
native_call
want_eq "a call with no run tag" 200 "$STATUS"
want_exit "bobr set settings project: daily cap 0" 0 bobr set settings project --patch '{"tests": {"daily_cap_usd": 0}}' --reason "eval demo"
want_exit "bobr eval stop" 0 bobr eval stop "$CAPPED_RUN" --json
passed

# ---- Step 20 ----

step 20 "App"
for suite in support-smoke support-quality support-pairwise; do
	want_cmp "GET /admin/v1/eval/runs?suite=$suite: runs" ">" 0 "$(api GET "/admin/v1/eval/runs?suite=$suite" | jq '.runs | length')"
done
OUT=$(api GET "/admin/v1/eval/runs/$JUDGE_RUN")
want_eq "the step 4 run: a score, an interval, a cost and 1 grader error" "true true true 1" \
	"$(j '.summary.candidates[0] | "\(.score != null) \(.low != null and .high != null) \(.cost_usd > 0) \(.grader_errors)"')"
OUT=$(api GET /admin/v1/eval/judges/helpful/calibration)
want_eq "judge helpful: version and status" "2 gate" "$(j '"\(.version) \(.status)"')"
OUT=$(api GET /admin/v1/eval/datasets/support-gold)
want_eq "support-gold: dev and held out" "34 6" "$(j '"\(.dev) \(.holdout)"')"
OUT=$(api GET "/admin/v1/calls/$PROD_CALL/scores")
want_eq "a step 15 call's helpful score" true "$(j '[.scores[] | select(.name == "helpful")] | length > 0')"
cat >&2 <<EOF
evals.sh: the look of step 20 is a person's check, signed in with the admin key:
  Evals     $BOBR/#/evals
  Judges    $BOBR/#/judges/helpful
  Datasets  $BOBR/#/datasets/support-gold
  A call    $BOBR/#/calls/$PROD_CALL
EOF
passed

# ---- Step 21 ----

step 21 "Export"
want_exit "bobr export" 0 bobr export --json
want_eq "export: the rubric, the judges and the suites" \
	"judge helpful,judge helpful-pair,rubric helpful,suite support-pairwise,suite support-quality,suite support-smoke" \
	"$(j '[.[] | select(.kind == "rubric" or .kind == "judge" or .kind == "suite") | "\(.kind) \(.name)"] | sort | join(",")')"
as change
want_exit "bobr dataset export support-gold with a change key" 0 bobr dataset export support-gold
want_eq "dev cases exported" 34 "$(grep -c . <<<"$OUT")"
as admin
want_exit "bobr dataset export support-gold --include-holdout" 0 bobr dataset export support-gold --include-holdout
want_eq "cases exported with the held-out ones" 40 "$(grep -c . <<<"$OUT")"
passed

echo "evals acceptance: $PASSED steps passed, $SKIPPED skipped"
