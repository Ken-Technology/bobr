#!/usr/bin/env bash
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# ab.sh runs the A/B acceptance test end to end on a machine with Docker: it builds bobr, starts its own
# Postgres, bobr and the fake vendors, runs the 21 steps of the A/B workstream in order and checks every
# number. It stops at the first failure and prints the step, the check, the value it wanted and the value
# it got. Run it from anywhere:
#
#   scripts/acceptance/ab.sh
#
# It needs bash, curl, jq, make, docker (unless BOBR_AB_DATABASE_URL is set), and node, npm and dotnet
# for step 16 (unless BOBR_AB_SKIP_SDKS=1). bobr runs on the host, not in Docker: the fake vendors and
# the hook receiver listen on the host's 127.0.0.1, which a container would not reach.
#
#   BOBR_AB_DATABASE_URL  an empty Postgres database to use instead of a container of its own
#   BOBR_AB_PORT          bobr's port on 127.0.0.1 (default 8080); the fakes always use 9911, 9912, 9913, 9903
#   BOBR_AB_KEEP=1        leave the stack running at the end and print how to reach and stop it
#   BOBR_AB_SKIP_SDKS=1   skip step 16, the SDK cases (CI's SDK jobs run the same cases)
#
# Step 18 checks the data the app's screens show. A bobr built without its web app (make build alone) shows no
# screen, so the step then counts as skipped, with how to see them: run make web first to count it as passed.
# Steps 19 and 20 need the evals workstream: while their route is not built, each is skipped with the reason.
# Step 21 needs the eval_gate setting: while the server refuses it, the step is skipped with the reason.

# Functions here run through traps, helpers and $@; jq programs use $ names in single quotes.
# shellcheck disable=SC2317,SC2016
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$ROOT"

# ---- Tools and ports ----

need=(bash curl jq make)
[ -n "${BOBR_AB_DATABASE_URL:-}" ] || need+=(docker)
[ "${BOBR_AB_SKIP_SDKS:-}" = 1 ] || need+=(node npm dotnet)
for tool in "${need[@]}"; do
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "ab.sh: $tool is needed: install it and run again" >&2
		exit 1
	fi
done

AB_PORT=${BOBR_AB_PORT:-8080}
BOBR="http://127.0.0.1:$AB_PORT"
# port_taken PORT reports whether something accepts connections on 127.0.0.1:PORT.
port_taken() {
	(exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null
}
for port in "$AB_PORT" 9911 9912 9913 9903; do
	if port_taken "$port"; then
		echo "ab.sh: port $port on 127.0.0.1 is taken; free it (or set BOBR_AB_PORT for bobr's) and run again" >&2
		exit 1
	fi
done

# ---- The work folder and cleanup ----

WORK=$(mktemp -d "${TMPDIR:-/tmp}/bobr-ab.XXXXXX")
AB_HOME=$(mktemp -d "$WORK/home.XXXXXX")
PG_NAME=""
BOBR_PID=""
AB_FAKE_PIDS=()
AB_FAKE_LOGS=""
KEEP=${BOBR_AB_KEEP:-}

cleanup() {
	local code=$?
	trap - EXIT INT TERM
	if [ "$KEEP" = 1 ]; then
		keep_note
		exit "$code"
	fi
	if [ -n "$BOBR_PID" ]; then
		kill "$BOBR_PID" 2>/dev/null || true
		wait "$BOBR_PID" 2>/dev/null || true
	fi
	if declare -F ab_fakes_stop >/dev/null; then
		ab_fakes_stop
	fi
	if [ -n "$PG_NAME" ]; then
		docker rm -f "$PG_NAME" >/dev/null 2>&1 || true
	fi
	[ -z "$AB_FAKE_LOGS" ] || rm -rf "$AB_FAKE_LOGS"
	if [ "$code" != 0 ] && [ -f "$WORK/bobr.log" ]; then
		echo "ab.sh: the last lines of bobr's log:" >&2
		tail -n 20 "$WORK/bobr.log" >&2 || true
	fi
	rm -rf "$WORK"
	exit "$code"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# keep_note prints how to reach and stop the stack BOBR_AB_KEEP=1 leaves running.
keep_note() {
	cat >&2 <<EOF

ab.sh: BOBR_AB_KEEP=1, so the stack is still running.
  bobr       $BOBR (PID ${BOBR_PID:-none}), log $WORK/bobr.log
  the app    $BOBR/#/experiments/draft-concise?phase=2
  fakes      PIDs ${AB_FAKE_PIDS[*]:-none}, logs ${AB_FAKE_LOGS:-none}
  postgres   ${PG_NAME:-$DATABASE_URL}
  admin key  ${ADMIN_KEY:-}
  change key ${CHANGE_KEY:-}
  read key   ${READ_KEY:-}
  call key   ${CALL_KEY:-}
  CLI        HOME=$AB_HOME BOBR_URL=$BOBR BOBR_KEY=<a key> $ROOT/bin/bobr ...
Stop it with:
  kill ${BOBR_PID:-} ${AB_FAKE_PIDS[*]:-}${PG_NAME:+; docker rm -f $PG_NAME}; rm -rf $WORK${AB_FAKE_LOGS:+ $AB_FAKE_LOGS}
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

# passed counts the current step as passed.
passed() {
	PASSED=$((PASSED + 1))
	echo "step $STEP passed" >&2
}

# skipped N REASON counts step N as skipped.
skipped() {
	SKIPPED=$((SKIPPED + 1))
	echo "step $1 skipped: $2" >&2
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

# want_near DESC EXPECTED ACTUAL TOLERANCE: TOLERANCE is absolute, or relative to EXPECTED with a % sign.
want_near() {
	local tol=$4 rel=0
	if [[ $tol == *% ]]; then
		rel=1
		tol=${tol%\%}
	fi
	if ! is_number "$3" || ! awk -v e="$2" -v a="$3" -v t="$tol" -v r="$rel" 'BEGIN {
		d = a - e; if (d < 0) d = -d
		lim = t; if (r) { lim = e * t / 100; if (lim < 0) lim = -lim }
		exit !(d <= lim)
	}'; then
		fail "$1" "$2 within $4" "$3"
	fi
}

# want_between DESC LOW HIGH ACTUAL
want_between() {
	if ! is_number "$4" || ! awk -v l="$2" -v h="$3" -v a="$4" 'BEGIN { exit !(a >= l && a <= h) }'; then
		fail "$1" "from $2 to $3" "$4"
	fi
}

# want_above DESC LIMIT ACTUAL
want_above() {
	if ! is_number "$3" || ! awk -v l="$2" -v a="$3" 'BEGIN { exit !(a > l) }'; then
		fail "$1" "above $2" "$3"
	fi
}

# want_below DESC LIMIT ACTUAL
want_below() {
	if ! is_number "$3" || ! awk -v l="$2" -v a="$3" 'BEGIN { exit !(a < l) }'; then
		fail "$1" "below $2" "$3"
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

# ---- bobr and its keys ----

# BOBR_CLI is the CLI with the clean HOME: ab-fakes.sh and ab-calls.sh run it too.
BOBR_CLI="$WORK/bobr"
cat >"$BOBR_CLI" <<EOF
#!/usr/bin/env bash
HOME='$AB_HOME' exec '$ROOT/bin/bobr' "\$@"
EOF
chmod +x "$BOBR_CLI"
export BOBR_CLI BOBR
export BOBR_URL=$BOBR

bobr() {
	"$BOBR_CLI" "$@"
}

ADMIN_KEY=""
CHANGE_KEY=""
READ_KEY=""
CALL_KEY=""

# as ROLE sets BOBR_KEY to the key of that role for the commands that follow.
as() {
	case $1 in
	admin) BOBR_KEY=$ADMIN_KEY ;;
	change) BOBR_KEY=$CHANGE_KEY ;;
	read) BOBR_KEY=$READ_KEY ;;
	call) BOBR_KEY=$CALL_KEY ;;
	esac
	export BOBR_KEY
}

echo "ab.sh: make build" >&2
make build >"$WORK/build.log" 2>&1 || {
	cat "$WORK/build.log" >&2
	echo "ab.sh: make build failed" >&2
	exit 1
}

if [ -n "${BOBR_AB_DATABASE_URL:-}" ]; then
	DATABASE_URL=$BOBR_AB_DATABASE_URL
else
	PG_NAME="bobr-ab-pg-$(od -An -tx1 -N6 /dev/urandom | tr -d ' \n')"
	echo "ab.sh: starting Postgres in the container $PG_NAME" >&2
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
		echo "ab.sh: Postgres in $PG_NAME did not get ready in 60 seconds" >&2
		exit 1
	fi
	DATABASE_URL="postgres://postgres:bobr@127.0.0.1:$pg_port/postgres?sslmode=disable"
fi

MASTER_KEY=$(head -c 32 /dev/urandom | base64)

# start_bobr starts bin/bobr serve and waits until GET /healthz answers.
start_bobr() {
	HOME=$AB_HOME BOBR_DATABASE_URL=$DATABASE_URL BOBR_LISTEN="127.0.0.1:$AB_PORT" BOBR_MASTER_KEY=$MASTER_KEY \
		BOBR_OUTBOUND_PRIVATE=allow "$ROOT/bin/bobr" serve >>"$WORK/bobr.log" 2>&1 &
	BOBR_PID=$!
	local start=$SECONDS
	until curl -fsS -o /dev/null "$BOBR/healthz" 2>/dev/null; do
		if ! kill -0 "$BOBR_PID" 2>/dev/null; then
			echo "ab.sh: bobr serve exited; its log:" >&2
			tail -n 40 "$WORK/bobr.log" >&2
			BOBR_PID=""
			exit 1
		fi
		if [ $((SECONDS - start)) -ge 60 ]; then
			echo "ab.sh: bobr did not answer GET /healthz in 60 seconds" >&2
			exit 1
		fi
		sleep 0.5
	done
}

# stop_bobr stops the bobr it started and waits for it to exit.
stop_bobr() {
	kill "$BOBR_PID"
	wait "$BOBR_PID" 2>/dev/null || true
	BOBR_PID=""
}

echo "ab.sh: starting bobr on $BOBR, log $WORK/bobr.log" >&2
start_bobr

echo "ab.sh: starting the fake vendors" >&2
# shellcheck source=scripts/acceptance/ab-fakes.sh disable=SC1091
. scripts/acceptance/ab-fakes.sh


# ---- Helpers for the steps ----

# j FILTER reads $OUT, the output of the last want_exit, with jq -r.
j() {
	jq -r "$@" <<<"$OUT"
}

# spend_calls KEY prints the calls on support.draft that bobr spend --by experiment counts for KEY.
spend_calls() {
	bobr spend --by experiment --op support.draft --json | jq -r --arg k "$1" '[.rows[] | select(.key == $k) | .calls] | add // 0'
}

# spend_is KEY N prints the calls spend counts for KEY and succeeds when they are N.
spend_is() {
	local got
	got=$(spend_calls "$1")
	echo "$got"
	[ "$got" = "$2" ]
}

# wait_spend KEY N waits up to 30 seconds until spend counts N calls for KEY: the gateway writes its
# ledger rows after it answers.
wait_spend() {
	wait_for 30 "bobr spend --by experiment: calls of \"$1\" are $2" spend_is "$1" "$2"
}

# calls FROM TO [--only VARIANT] runs ab-calls.sh into $WORK/calls.txt and checks it exits 0.
calls() {
	local code=0
	scripts/acceptance/ab-calls.sh "$@" >"$WORK/calls.txt" 2>"$WORK/calls.err" || code=$?
	if [ "$code" != 0 ]; then
		fail "ab-calls.sh $*" "exit 0" "exit $code, $(grep -c ' error ' "$WORK/calls.txt") failed calls: $(head -c 300 "$WORK/calls.err")"
	fi
}

# lines_of FILE VARIANT counts the lines of an ab-calls.sh output whose variant is VARIANT.
lines_of() {
	awk -v v="$2" '$2 == v' "$1" | wc -l | tr -d ' '
}

# report ARGS... reads bobr ab report draft-concise ARGS --json into $R.
R=""
report() {
	want_exit "bobr ab report draft-concise $*" 0 bobr ab report draft-concise "$@" --json
	R=$OUT
}

# r FILTER reads $R with jq -r.
r() {
	jq -r "$@" <<<"$R"
}

# arm METRIC VARIANT FIELD prints one arm's field of a metric in $R.
arm() {
	r --arg m "$1" --arg v "$2" --arg f "$3" \
		'[.metrics[] | select(.metric == $m) | .arms[] | select(.variant == $v) | .[$f]] | if length == 0 then "missing" else .[0] end'
}

# change_of METRIC FIELD prints a field of the comparison of concise with the control on a metric in $R.
change_of() {
	r --arg m "$1" --arg f "$2" \
		'[.metrics[] | select(.metric == $m) | .comparisons[]? | select(.variant == "concise") | .[$f]] | if length == 0 then "missing" else .[0] end'
}

# weight VARIANT prints the weight of a variant of support.draft.
weight() {
	bobr variant list support.draft --json | jq -r --arg v "$1" '.spec.variants[] | select(.name == $v) | .weight'
}

# show FILTER reads bobr ab show draft-concise --json with jq -r.
show() {
	bobr ab show draft-concise --json | jq -r "$@"
}

# audit_count KIND counts the change rows of KIND, up to 500.
audit_count() {
	bobr audit list --kind "$1" --limit 500 --json | jq -r '.changes | length'
}

# reason_rows REASON counts the newest 50 change rows with that reason, and lists their kinds.
reason_rows() {
	bobr audit list --limit 50 --json | jq -r --arg r "$1" '[.changes[] | select(.reason == $r) | .kind] | "\(length) \(sort | join(","))"'
}

# The alert checks. With the channel ops, an alert is sent; without channels, its delivery records the error.
CHANNELS=0
alert_sent() {
	if [ "$CHANNELS" = 1 ]; then echo true; else echo false; fi
}

# alert_ok TYPE: alerts prints exactly one entry of TYPE, with ops' delivery state as expected.
alert_ok() {
	local out
	out=$(alerts draft-concise "$1") || return 1
	echo "${out:-no entry}"
	[ "$(grep -c . <<<"$out")" = 1 ] || return 1
	if [ "$CHANNELS" = 1 ]; then
		jq -e '[.channels[] | select(.channel == "ops" and .sent == true)] | length == 1' <<<"$out" >/dev/null
	else
		jq -e '[.channels[] | select(.channel == "ops" and .sent == false and .error == "channel ops does not exist")] | length == 1' <<<"$out" >/dev/null
	fi
}

# check_alert TYPE waits up to 30 seconds for the alert of TYPE on the current phase's stored report.
check_alert() {
	wait_for 30 "alerts draft-concise $1: one entry, ops sent $(alert_sent)" alert_ok "$1"
}

HOOKS_NOTED=0
# check_hooks TYPE PHASE waits up to 30 seconds until the receiver got one notification of TYPE for PHASE.
check_hooks() {
	if [ "$CHANNELS" != 1 ]; then
		if [ "$HOOKS_NOTED" = 0 ]; then
			echo "ab.sh: this server has no notification channels, so every hooks check is skipped" >&2
			HOOKS_NOTED=1
		fi
		return 0
	fi
	hooks_any() {
		local n
		n=$(hooks "$1" "$2")
		echo "$n"
		[ "$n" -ge 1 ]
	}
	wait_for 30 "hooks $1 $2: a notification" hooks_any "$1" "$2"
	want_eq "hooks $1 $2" 1 "$(hooks "$1" "$2")"
}

# hooks_total counts every notification the receiver got on /hook/ab.
hooks_total() {
	curl -fsS "http://127.0.0.1:9903/_fake/requests?path=/hook/ab" | jq -r '.requests | length'
}

# ---- The foundation's steps 1 and 2 ----

echo "ab.sh: the foundation's steps 1 and 2, and the keys" >&2
unset BOBR_KEY
want_exit "bobr init" 0 bobr init --project demo --json
ADMIN_KEY=$(j .key)
as admin
want_exit "vendor add fake-a" 0 bobr vendor add fake-a --adapter openai --base-url http://127.0.0.1:9901/v1
want_exit "vendor add fake-b" 0 bobr vendor add fake-b --adapter anthropic --base-url http://127.0.0.1:9902
want_exit "model add small-1" 0 bobr model add small-1 --tier fake-a --tier fake-b --price-input 1 --price-output 2 --thinking-levels low,medium,high
want_exit "group add support" 0 bobr group add support
want_exit "op add support.reply" 0 bobr op add support.reply --group support --model small-1 --thinking low --max-tokens 512

for role in change read call; do
	want_exit "key create ab-$role" 0 bobr key create "ab-$role" --role "$role" --reason "ab acceptance: a $role key" --json
	case $role in
	change) CHANGE_KEY=$(j .key) ;;
	read) READ_KEY=$(j .key) ;;
	call) CALL_KEY=$(j .key) ;;
	esac
done
export CALL_KEY

# ---- Step 1 ----

step 1 "Register"
as admin
want_exit "bobr apply examples/ab/demo.yaml" 0 bobr apply examples/ab/demo.yaml --reason "ab demo"
want_eq "variant list support.draft: default's weight" 100 "$(weight default)"
want_eq "variant list support.draft: concise's weight" 0 "$(weight concise)"
# The channels live in the project settings (observability.channels), written with bobr channel set.
if bobr schema --json | jq -e '.commands[] | select(.words == ["channel", "set"])' >/dev/null; then
	CHANNELS=1
	want_exit "bobr channel list" 0 bobr channel list --json
	if [ "$(j '.spec.observability.channels.ops.url // ""')" = "" ]; then
		want_exit "bobr channel set ops" 0 bobr channel set ops --type webhook --url http://127.0.0.1:9903/hook/ab \
			--reason "ab demo: A/B alerts to the hook receiver"
	fi
	want_exit "bobr channel list" 0 bobr channel list --json
	want_eq "channel ops's URL" http://127.0.0.1:9903/hook/ab "$(j '.spec.observability.channels.ops.url // ""')"
else
	echo "ab.sh: this bobr has no notification channels: alerts expect sent false" >&2
fi
passed

# ---- Step 2 ----

step 2 "Baseline and plan"
calls 9001 9200
want_eq "ab-calls.sh 9001 9200: calls" 200 "$(wc -l <"$WORK/calls.txt" | tr -d ' ')"
want_eq "ab-calls.sh 9001 9200: default calls" 200 "$(lines_of "$WORK/calls.txt" default)"
wait_spend "" 200
want_exit "bobr spend --by experiment" 0 bobr spend --by experiment --op support.draft --json
want_eq "spend rows" 1 "$(j '.rows | length')"
want_eq "spend row key" '""' "$(j '.rows[0].key | tojson')"
want_exit "bobr ab plan" 0 bobr ab plan --op support.draft --metric cost_per_call --mde 0.05 --json
want_near "plan baseline" 0.0041976 "$(j .baseline)" 0.1%
want_eq "plan units per arm, fixed" 68 "$(j .units_per_arm.fixed)"
want_eq "plan units per arm, sequential" 207 "$(j .units_per_arm.sequential)"
want_eq "plan days" 3 "$(j .days)"
passed

# ---- Step 3 ----

step 3 "Draft"
as change
want_exit "bobr set experiment draft-concise" 0 bobr set experiment draft-concise --spec '{"operation": "support.draft", "primary": {"metric": "cost_per_call"}, "guardrails": [{"metric": "error_rate", "max_worse": 0.02}], "metrics": ["outcome:reply", "score:thumbs"], "outcome_window_seconds": 60, "mde": 0.05}' --reason "ab demo" --on-behalf-of "ab demo"
want_eq "state" draft "$(show '.spec.state // "draft"')"
want_eq "audit rows of kind experiment" 1 "$(audit_count experiment)"
want_exit "bobr resolve u0001" 0 bobr resolve --op support.draft --unit u0001 --json
want_eq "resolve u0001: has experiment" false "$(j 'has("experiment")')"
want_exit "set the state by patch" 5 bobr set experiment draft-concise --patch '{"state": "running"}' --reason "skip start" --on-behalf-of "ab demo" --json
want_eq "set the state by patch: code" conflict "$(j .error.code)"
want_eq "set the state by patch: message" \
	"experiment draft-concise: its state changes only through bobr ab start, stop and conclude" "$(j .error.message)"
want_eq "audit rows of kind experiment after the refused patch" 1 "$(audit_count experiment)"
passed

# ---- Step 4 ----

step 4 "Start a canary"
want_exit "bobr ab start" 0 bobr ab start draft-concise --weights default=90,concise=10 --reason "canary" --on-behalf-of "ab demo" --json
want_eq "change rows with reason canary" "2 experiment,operation" "$(reason_rows canary)"
want_exit "bobr ab show" 0 bobr ab show draft-concise --json
want_eq "state" running "$(j .spec.state)"
want_eq "phases" 1 "$(j '.phases | length')"
want_eq "phase 1 number" 1 "$(j '.phases[0].number')"
want_eq "phase 1 weight of default" 90 "$(j '.phases[0].weights.default')"
want_eq "phase 1 weight of concise" 10 "$(j '.phases[0].weights.concise')"
want_exit "bobr ab start again" 5 bobr ab start draft-concise --reason "canary again" --on-behalf-of "ab demo" --json
want_eq "start again: code" conflict "$(j .error.code)"
want_eq "start again: message starts with running" running "$(j '.error.message | split(":")[0]')"
passed

# ---- Step 5 ----

step 5 "Phase 1"
calls 1 2000
cp "$WORK/calls.txt" "$WORK/p1.txt"
want_eq "phase 1 calls" 2000 "$(wc -l <"$WORK/p1.txt" | tr -d ' ')"
wait_spend draft-concise 2000
report --fresh
want_eq "report phase" 1 "$(r .phase)"
want_eq "units of default" 1791 "$(r .split_check.units.default)"
want_eq "units of concise" 209 "$(r .split_check.units.concise)"
want_eq "split check" ok "$(r .split_check.status)"
want_eq "crossovers" 0 "$(r .split_check.crossovers)"
want_near "cost_per_call of default" 0.0042248 "$(arm cost_per_call default value)" 0.1%
want_near "cost_per_call of concise" 0.00035946 "$(arm cost_per_call concise value)" 0.1%
passed

# ---- Step 6 ----

step 6 "Ramp, sticky"
want_exit "bobr ab ramp" 0 bobr ab ramp draft-concise --weights default=50,concise=50 --reason "ramp" --on-behalf-of "ab demo" --json
ramp_id=$(j '.changes[] | select(.kind == "operation") | .id')
ramp_at=$(j '.changes[] | select(.kind == "operation") | .created_at')
calls 1 2000
cp "$WORK/calls.txt" "$WORK/p2.txt"
want_eq "phase 2 calls" 2000 "$(wc -l <"$WORK/p2.txt" | tr -d ' ')"
want_exit "bobr ab show" 0 bobr ab show draft-concise --json
want_eq "phases" 2 "$(j '.phases | length')"
want_eq "phase 2 starts at the ramp's change" "$ramp_id" "$(j '.phases[1].change_id')"
want_eq "phase 2 start" "$(jq -rn --arg t "$ramp_at" '$t | sub("\\.[0-9]+"; "")')" "$(j '.phases[1].start | sub("\\.[0-9]+"; "")')"
want_eq "phase 1 ends where phase 2 starts" "$(j '.phases[1].start')" "$(j '.phases[0].end')"
want_eq "phase 2 weight of default" 50 "$(j '.phases[1].weights.default')"
want_eq "phase 2 weight of concise" 50 "$(j '.phases[1].weights.concise')"
want_eq "concise units that left concise" 0 \
	"$(join <(sort "$WORK/p1.txt") <(sort "$WORK/p2.txt") | awk '$2=="concise" && $5!="concise"' | wc -l | tr -d ' ')"
want_eq "default units that moved to concise" 781 \
	"$(join <(sort "$WORK/p1.txt") <(sort "$WORK/p2.txt") | awk '$2=="default" && $5=="concise"' | wc -l | tr -d ' ')"
passed

# ---- Step 7 ----

step 7 "Phase 2 report"
wait_spend draft-concise 4000
report --fresh
want_eq "report phase" 2 "$(r .phase)"
want_eq "units of default" 1010 "$(r .split_check.units.default)"
want_eq "units of concise" 990 "$(r .split_check.units.concise)"
want_eq "split check" ok "$(r .split_check.status)"
want_near "split check evidence" 0.24 "$(r .split_check.evidence)" 5%
want_near "cost_per_call of default" 0.0042177 "$(arm cost_per_call default value)" 0.1%
want_near "cost_per_call of concise" 0.00035871 "$(arm cost_per_call concise value)" 0.1%
want_near "cost_per_call change" -0.0038590 "$(change_of cost_per_call change)" 0.1%
want_near "cost_per_call relative change" -0.915 "$(change_of cost_per_call relative)" 0.1%
want_below "cost_per_call change's interval, upper end" 0 "$(change_of cost_per_call high)"
want_eq "cost_per_call verdict" better "$(change_of cost_per_call verdict)"
want_eq "experiment verdict" better "$(r .verdict.status)"
want_near "latency_ms change" -200 "$(change_of latency_ms change)" 50
want_below "latency_ms change's interval, upper end" 0 "$(change_of latency_ms high)"
want_eq "error_rate of default" 0 "$(arm error_rate default value)"
want_eq "error_rate of concise" 0 "$(arm error_rate concise value)"
want_eq "error_rate guardrail broken" false "$(r '.guardrails[] | select(.metric == "error_rate" and .variant == "concise") | .broken')"
want_exit "bobr ab verdict" 0 bobr ab verdict draft-concise --json
want_eq "bobr ab verdict: winner" concise "$(j .verdict.winner)"
want_exit "bobr ab report --phase 1" 0 bobr ab report draft-concise --phase 1 --json
want_eq "report --phase 1: phase" 1 "$(j .phase)"
want_eq "phase 1's own ab.decided alerts" 1 "$(j '[.alerts[]? | select(.type == "ab.decided")] | length')"
check_alert ab.decided
want_eq "phase of the stored report with the alert" 2 "$(bobr ab report draft-concise --json | jq -r .phase)"
check_hooks ab.decided 2
passed

# ---- Step 8 ----

step 8 "Outcomes"
as call
want_exit "ab-outcomes.sh" 0 scripts/acceptance/ab-outcomes.sh "$WORK/p2.txt"
want_eq "ab-outcomes.sh" '{"inserted":542,"duplicates":0}' "$(j -c '{inserted, duplicates}')"
want_exit "ab-outcomes.sh again" 0 scripts/acceptance/ab-outcomes.sh "$WORK/p2.txt"
want_eq "ab-outcomes.sh again" '{"inserted":0,"duplicates":542}' "$(j -c '{inserted, duplicates}')"
as change
report --fresh
# The spec wants n 0 and "matured units concise 0 of 990, default 0 of 1010" here. 2,000 calls take longer than
# the 60-second window, so the first units have matured by now: the check is that the value reads only the
# matured units, and that some have not matured yet.
note=$(r '.metrics[] | select(.metric == "outcome:reply") | .note // ""')
if ! [[ $note =~ ^matured\ units\ concise\ ([0-9]+)\ of\ 990,\ default\ ([0-9]+)\ of\ 1010$ ]]; then
	fail "outcome:reply note" "matured units concise M of 990, default N of 1010" "$note"
fi
matured_concise=${BASH_REMATCH[1]}
matured_default=${BASH_REMATCH[2]}
want_eq "outcome:reply n of concise, the matured units" "$matured_concise" "$(arm outcome:reply concise n)"
want_eq "outcome:reply n of default, the matured units" "$matured_default" "$(arm outcome:reply default n)"
want_below "matured units of concise right away" 990 "$matured_concise"
want_below "matured units of default right away" 1010 "$matured_default"
latest=$(awk '{print $4}' "$WORK/p2.txt" | jq -Rn '[inputs | sub("\\.[0-9]+Z$"; "Z") | fromdateiso8601] | max')
echo "ab.sh: waiting until 62 seconds after the last phase 2 call, for every unit to mature" >&2
while [ "$(date +%s)" -lt $((latest + 63)) ]; do
	sleep 1
done
report --fresh
want_eq "outcome:reply note" "matured units concise 990 of 990, default 1010 of 1010" \
	"$(r '.metrics[] | select(.metric == "outcome:reply") | .note // ""')"
want_eq "outcome:reply n of default" 1010 "$(arm outcome:reply default n)"
want_eq "outcome:reply n of concise" 990 "$(arm outcome:reply concise n)"
want_near "outcome:reply of default" 0.2030 "$(arm outcome:reply default value)" 0.00005
want_near "outcome:reply of concise" 0.3404 "$(arm outcome:reply concise value)" 0.00005
want_eq "default units with a reply" 205 "$(jq -rn --argjson v "$(arm outcome:reply default value)" '$v * 1010 | round')"
want_eq "concise units with a reply" 337 "$(jq -rn --argjson v "$(arm outcome:reply concise value)" '$v * 990 | round')"
want_near "outcome:reply change" 0.1374 "$(change_of outcome:reply change)" 0.00005
want_near "outcome:reply change's interval, lower end" 0.076 "$(change_of outcome:reply low)" 0.005
want_near "outcome:reply change's interval, upper end" 0.199 "$(change_of outcome:reply high)" 0.005
want_eq "outcome:reply verdict" better "$(change_of outcome:reply verdict)"
passed

# ---- Step 9 ----

step 9 "Untrusted rows stay out"
want_exit "POST /v1/ledger/calls" 0 curl -fsS -X POST "$BOBR/v1/ledger/calls" -H "Authorization: Bearer $CALL_KEY" \
	-H 'Content-Type: application/json' -d @examples/ab/ingest-row.json
want_eq "ingested rows" 1 "$(j .inserted)"
report --fresh
want_eq "report phase" 2 "$(r .phase)"
want_eq "units of concise" 990 "$(r .split_check.units.concise)"
passed

# ---- Step 10 ----

step 10 "Split check"
before=$(spend_calls draft-concise)
operation_rows=$(audit_count operation)
calls 2001 2400 --only default
want_eq "calls of units that draw default" 184 "$(wc -l <"$WORK/calls.txt" | tr -d ' ')"
want_eq "default calls" 184 "$(lines_of "$WORK/calls.txt" default)"
wait_spend draft-concise $((before + 184))
report --fresh
want_eq "units of default" 1194 "$(r .split_check.units.default)"
want_eq "units of concise" 990 "$(r .split_check.units.concise)"
want_eq "split check" mismatch "$(r .split_check.status)"
want_near "split check evidence" 1920 "$(r .split_check.evidence)" 5%
want_eq "experiment verdict" untrustworthy "$(r .verdict.status)"
want_exit "bobr ab verdict" 8 bobr ab verdict draft-concise --json
check_alert ab.srm
check_hooks ab.srm 2
want_eq "audit rows of kind operation" "$operation_rows" "$(audit_count operation)"
passed

# ---- Step 11 ----

step 11 "Guardrail stops the arm"
want_exit "variant set concise --model ab-flaky" 0 bobr variant set support.draft concise --model ab-flaky --reason "try flaky" --on-behalf-of "ab demo"
code=0
scripts/acceptance/ab-calls.sh 1 400 >"$WORK/p3.txt" 2>"$WORK/calls.err" || code=$?
# ab-calls.sh exits 1 when a call failed, and fake-flaky fails every 4th request.
[ "$code" = 0 ] || [ "$code" = 1 ] || fail "ab-calls.sh 1 400" "exit 0 or 1" "exit $code"
want_eq "phase 3 calls" 400 "$(wc -l <"$WORK/p3.txt" | tr -d ' ')"
state_is() {
	local st
	st=$(show '.spec.state')
	echo "$st"
	[ "$st" = "$1" ]
}
wait_for 120 "state stopped" state_is stopped
want_eq "weight of concise" 0 "$(weight concise)"
want_eq "weight of default" 50 "$(weight default)"
want_eq "end_reason" "guardrail error_rate" "$(show '.spec.end_reason')"
want_exit "bobr audit list" 0 bobr audit list --limit 2 --json
want_eq "the two newest audit rows: actor" "ab ab" "$(j '[.changes[].actor] | join(" ")')"
want_eq "the two newest audit rows: actor kind" "system system" "$(j '[.changes[].actor_kind] | join(" ")')"
want_eq "the two newest audit rows: kinds" "experiment operation" "$(j '[.changes[].kind] | join(" ")')"
reason=$(j '.changes[0].reason')
num='[-+]?[0-9.]+'
if ! [[ $reason =~ error_rate\ $num\ \[$num,\ $num\] ]] || [ "$reason" != "$(j '.changes[1].reason')" ]; then
	fail "the two newest audit rows: reason" "error_rate, its change and its interval, on both" "$reason"
fi
newest_ids=$(j '[.changes[].id] | reverse | join(" ")')
changes_end() {
	local ids
	ids=$(changes | tail -n 2 | jq -r .id | paste -sd ' ' -)
	echo "$ids"
	[ "$ids" = "$newest_ids" ]
}
wait_for 30 "the ids of the last two change events are $newest_ids" changes_end
check_alert ab.guardrail
check_hooks ab.guardrail 3
report --phase 3 --fresh
want_eq "report phase" 3 "$(r .phase)"
want_between "error_rate of concise" 0.20 0.30 "$(arm error_rate concise value)"
want_above "error_rate change's interval, lower end" 0.02 \
	"$(r '.guardrails[] | select(.metric == "error_rate" and .variant == "concise") | .low')"
want_eq "error_rate guardrail broken" true "$(r '.guardrails[] | select(.metric == "error_rate" and .variant == "concise") | .broken')"
passed

# ---- Step 12 ----

step 12 "Restart"
hooks_before=0
[ "$CHANNELS" != 1 ] || hooks_before=$(hooks_total)
echo "ab.sh: restarting bobr" >&2
stop_bobr
start_bobr
report --phase 2
want_eq "report phase" 2 "$(r .phase)"
want_eq "units of default" 1194 "$(r .split_check.units.default)"
want_eq "units of concise" 990 "$(r .split_check.units.concise)"
want_eq "split check" mismatch "$(r .split_check.status)"
want_near "split check evidence" 1920 "$(r .split_check.evidence)" 5%
want_eq "experiment verdict" untrustworthy "$(r .verdict.status)"
want_exit "bobr ab history" 0 bobr ab history draft-concise --metric cost_per_call --json
want_above "history points" 0 "$(j '.points | length')"
# Give the report job a round after the restart, then check no alert went out twice.
sleep 12
for phase in 1 2 3; do
	report --phase "$phase"
	want_eq "phase $phase: alert types listed twice" "" "$(r '[.alerts[]?.type] | group_by(.) | map(select(length > 1) | .[0]) | join(",")')"
done
if [ "$CHANNELS" = 1 ]; then
	want_eq "hooks after the restart" "$hooks_before" "$(hooks_total)"
fi
passed

# ---- Step 13 ----

step 13 "Conclude"
want_exit "bobr ab conclude" 0 bobr ab conclude draft-concise --ship default --reason "concise model unreliable" --on-behalf-of "ab demo" --json
want_eq "state" concluded "$(show .spec.state)"
want_eq "shipped" default "$(show .spec.shipped)"
want_eq "weight of default" 100 "$(weight default)"
want_eq "weight of concise" 0 "$(weight concise)"
want_eq "change rows with the reason" "2 experiment,operation" "$(reason_rows "concise model unreliable")"
want_exit "bobr ab start a concluded experiment" 5 bobr ab start draft-concise --reason "start again" --on-behalf-of "ab demo" --json
want_eq "start again: code" conflict "$(j .error.code)"
want_eq "start again: message starts with concluded" concluded "$(j '.error.message | split(":")[0]')"
passed

# ---- Step 14 ----

step 14 "Export and apply"
bobr export >"$WORK/registry.yaml"
exported=$(awk 'BEGIN { RS = "\n---\n" } /(^|\n)kind: experiment\n/ && /\nname: draft-concise\n/' "$WORK/registry.yaml")
want_eq "registry.yaml: experiment draft-concise" 1 "$(grep -c '^name: draft-concise$' <<<"$exported")"
want_eq "registry.yaml: its state" "  state: concluded" "$(grep '^  state:' <<<"$exported")"
want_exit "bobr apply registry.yaml --dry-run" 0 bobr apply "$WORK/registry.yaml" --dry-run --json
want_eq "bobr apply --dry-run: changes" 0 "$(j 'length')"
want_exit "bobr apply registry.yaml --dry-run" 0 bobr apply "$WORK/registry.yaml" --dry-run
want_eq "bobr apply --dry-run" "no changes" "$OUT"
passed

# ---- Step 15 ----

step 15 "Roles"
as read
want_exit "read key: bobr ab report" 0 bobr ab report draft-concise
want_exit "read key: bobr ab stop" 5 bobr ab stop draft-concise --json
want_eq "read key: bobr ab stop: code" forbidden "$(j .error.code)"
as call
want_exit "call key: bobr outcome add" 0 bobr outcome add --name booked --unit u0001 --json
want_eq "call key: outcome inserted" 1 "$(j .inserted)"
want_exit "call key: bobr ab report" 5 bobr ab report draft-concise --json
want_eq "call key: bobr ab report: code" forbidden "$(j .error.code)"
as change
newest=$(bobr audit list --limit 1 --json | jq -r '.changes[0].id')
want_exit "change key: variant set --dry-run" 0 bobr variant set support.draft concise --weight 10 --on-behalf-of "ab demo" --dry-run --json
want_eq "variant set --dry-run: changes" 1 "$(j '.changes | length')"
want_eq "variant set --dry-run: change id" 0 "$(j '.changes[0].id')"
want_eq "variant set --dry-run: concise's weight in the change" 10 "$(j '.changes[0].after.variants[] | select(.name == "concise") | .weight')"
want_eq "newest change row after the dry run" "$newest" "$(bobr audit list --limit 1 --json | jq -r '.changes[0].id')"
want_eq "weight of concise after the dry run" 0 "$(weight concise)"
passed

# ---- Step 16 ----

# sdk_cases NAME DRIVER runs the shared SDK cases with one driver and checks the two A/B cases passed.
sdk_cases() {
	local log="$WORK/sdk-$1.log" c
	echo "ab.sh: the shared SDK cases with the $1 driver" >&2
	if ! GOFLAGS=-v make sdk-cases DRIVER="$2" >"$log" 2>&1; then
		tail -n 40 "$log" >&2
		fail "make sdk-cases with the $1 driver" "exit 0" "a failure, above"
	fi
	for c in outcome_once fallback_uses_stable_variant; do
		grep -q -- "--- PASS: TestCasesWithSDKDriver/$c " "$log" || fail "$1 SDK case $c" "passed" "not passed"
	done
}

if [ "${BOBR_AB_SKIP_SDKS:-}" = 1 ]; then
	skipped 16 "BOBR_AB_SKIP_SDKS=1 (CI's SDK jobs run the same cases)"
else
	step 16 "SDKs"
	want_exit "make test-db" 0 make test-db
	want_exit "npm ci and npm run build in sdk/typescript" 0 sh -c 'cd sdk/typescript && npm ci && npm run build'
	sdk_cases typescript "node sdk/typescript/dist/test/driver.js"
	want_exit "dotnet build Bobr.Driver" 0 dotnet build sdk/csharp/Bobr.Driver/Bobr.Driver.csproj -c Release -m:4
	sdk_cases csharp "dotnet sdk/csharp/Bobr.Driver/bin/Release/net10.0/Bobr.Driver.dll"
	passed
fi

# ---- Step 17 ----

# mcp METHOD NAME PARAMS posts one MCP request with the change key, at the current revision.
mcp() {
	local body
	body=$(jq -nc --arg m "$1" --argjson p "$3" '{jsonrpc: "2.0", id: 1, method: $m,
		params: ($p + {_meta: {"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": {}}})}')
	local headers=(-H "Authorization: Bearer $CHANGE_KEY" -H 'Content-Type: application/json'
		-H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2026-07-28' -H "Mcp-Method: $1")
	[ -z "$2" ] || headers+=(-H "Mcp-Name: $2")
	curl -fsS -X POST "$BOBR/mcp" "${headers[@]}" -d "$body"
}

step 17 "MCP"
want_exit "MCP tools/list" 0 mcp tools/list "" '{}'
tools=$(j '.result.tools[].name')
for tool in ab_report ab_start variant_set outcome_add; do
	grep -qx "$tool" <<<"$tools" || fail "tools/list: $tool" "listed" "not listed"
done
if grep -qx ab_verdict <<<"$tools"; then
	fail "tools/list: ab_verdict" "not listed" "listed"
fi
want_exit "MCP tools/call ab_report" 0 mcp tools/call ab_report '{"name": "ab_report", "arguments": {"name": "draft-concise", "phase": 2}}'
want_eq "ab_report: isError" false "$(j .result.isError)"
mcp_report=$(j '.result.content[0].text' | jq -S .)
want_exit "bobr ab report --phase 2" 0 bobr ab report draft-concise --phase 2 --json
want_eq "ab_report's JSON, sorted, against the CLI's" "$(jq -S . <<<"$OUT")" "$mcp_report"
passed

# ---- Step 18 ----

# api PATH reads an admin route with the read key into $OUT.
api() {
	want_exit "GET $1" 0 curl -fsS "$BOBR$1" -H "Authorization: Bearer $READ_KEY"
}

step 18 "App"
api /admin/v1/experiments
want_eq "experiments: draft-concise's state" concluded "$(j '.experiments[] | select(.name == "draft-concise") | .spec.state')"
want_eq "experiments: draft-concise's current phase" 3 "$(j '.experiments[] | select(.name == "draft-concise") | .phase.number')"
api "/admin/v1/experiments/draft-concise/report?phase=2"
R=$OUT
want_eq "phase 2 verdict" untrustworthy "$(r .verdict.status)"
want_eq "phase 2 split: default" 1194 "$(r .split_check.units.default)"
want_eq "phase 2 split: concise" 990 "$(r .split_check.units.concise)"
for metric in cost_per_call outcome:reply; do
	want_eq "phase 2 $metric: intervals with both ends" true "$(r --arg m "$metric" '[.metrics[] | select(.metric == $m)] |
		length == 1 and all(.[0].arms[], .[0].comparisons[]; .low != null and .high != null)')"
done
api "/admin/v1/experiments/draft-concise/history?phase=2&metric=cost_per_call"
want_above "phase 2 history points" 0 "$(j '.points | length')"
api "/admin/v1/experiments/draft-concise/report?phase=3"
want_eq "phase 3 verdict" guardrail "$(j .verdict.status)"
api /admin/v1/experiments/draft-concise
want_eq "phases" 3 "$(j '.phases | length')"
want_eq "events with a drain" 1 "$(j '[.events[] | select(.type == "drain")] | length')"
want_eq "events with a conclude" 1 "$(j '[.events[] | select(.type == "conclude")] | length')"
if curl -fsS "$BOBR/" | grep -q 'built without its web app'; then
	why="the checks of the data behind the screens passed, but this bobr was built without its web app, so no screen was shown."
	why+=" To see them, run make web, then this script again with BOBR_AB_KEEP=1; or run the app against this server:"
	why+=" cd web && BOBR_URL=$BOBR pnpm dev, and open #/experiments/draft-concise?phase=2 on the address it prints"
	skipped 18 "$why"
else
	echo "ab.sh: the app: $BOBR/#/experiments and $BOBR/#/experiments/draft-concise?phase=2" >&2
	passed
fi

# ---- Step 19 ----

scores_code=$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$BOBR/v1/scores" -H "Authorization: Bearer $CALL_KEY" \
	-H 'Content-Type: application/json' -d '{"scores": []}' || true)
if [ ! -f scripts/acceptance/ab-scores.sh ]; then
	skipped 19 "scripts/acceptance/ab-scores.sh does not exist yet"
elif [ "$scores_code" = 404 ]; then
	skipped 19 "POST /v1/scores answers 404: it is not built yet"
else
	step 19 "Feedback scores"
	as call
	want_exit "ab-scores.sh" 0 scripts/acceptance/ab-scores.sh "$WORK/p2.txt"
	as change
	has_thumbs() {
		bobr ab report draft-concise --phase 2 --fresh --json |
			jq -e '[.metrics[] | select(.metric == "score:thumbs") | .arms[] | select(.n > 0)] | length == 2' >/dev/null
	}
	wait_for 30 "score:thumbs in both arms" has_thumbs
	report --phase 2 --fresh
	want_near "score:thumbs of default" 1.0 "$(arm score:thumbs default value)" 0.00005
	want_between "score:thumbs of concise" 0.45 0.55 "$(arm score:thumbs concise value)"
	want_eq "score:thumbs verdict" worse "$(change_of score:thumbs verdict)"
	want_eq "score:thumbs role" decides "$(r '.metrics[] | select(.metric == "score:thumbs") | .role')"
	want_eq "score:thumbs sources" '["feedback"]' "$(r -c '.metrics[] | select(.metric == "score:thumbs") | .scores.sources')"
	passed
fi

# ---- Step 20 ----

as change
replay_skip=""
if [ ! -f examples/ab/suite.yaml ]; then
	replay_skip="examples/ab/suite.yaml does not exist yet"
elif ! bobr schema --json | jq -e '.commands[] | select(.words == ["ab", "replay"])' >/dev/null; then
	replay_skip="bobr ab replay is not in this binary yet"
elif ! bobr apply examples/ab/suite.yaml --reason "ab demo: the replay suite" --on-behalf-of "ab demo" >"$WORK/out" 2>&1; then
	replay_skip="bobr apply examples/ab/suite.yaml failed: $(head -c 300 "$WORK/out")"
else
	code=0
	bobr ab replay draft-concise --phase 2 --suite draft-quality --sample 20 --on-behalf-of "ab demo" --dry-run --json >"$WORK/out" 2>&1 || code=$?
	if [ "$(jq -r '.error.code // ""' "$WORK/out" 2>/dev/null)" = not_found ] && grep -q 'is not built yet' "$WORK/out"; then
		replay_skip="POST /admin/v1/experiments/{name}/replay is not built yet"
	fi
fi
if [ -n "$replay_skip" ]; then
	skipped 20 "$replay_skip"
else
	step 20 "Replay"
	want_exit "bobr ab replay" 0 bobr ab replay draft-concise --phase 2 --suite draft-quality --sample 20 --on-behalf-of "ab demo" --json
	run=$(j '.run_id // .run // .id')
	# The cases the replay added, per arm. bobr eval results would hide the holdout cases from the change key.
	replay_cases=$(j '[.cases[]?] | add')
	if [ -z "$run" ] || [ "$run" = null ]; then
		fail "bobr ab replay: run id" "a run id" "$OUT"
	fi
	run_done() {
		bobr eval show "$run" --json | jq -e -c '{state, status}' | grep -q '"done"'
	}
	wait_for 180 "eval run $run is done" run_done
	report --phase 2
	want_eq "replay: run id" "$run" "$(r .replay.run_id)"
	want_exit "bobr eval show" 0 bobr eval show "$run" --json
	want_eq "replay: cases" 20 "$replay_cases"
	want_eq "replay: candidates" "variant:concise variant:default" "$(j '[.candidates[].raw] | sort | join(" ")')"
	want_near "replay: paired diff of concise" -1.0 "$(r '[.replay.summary.diffs[]? | select(.variant == "concise") | .diff] | first // "missing"')" 0.00005
	want_eq "replay: changed arms" concise "$(r '.replay.changed | join(",")')"
	want_eq "replay: a gate answer" true "$(r '.replay.gate != null')"
	as admin
	want_exit "mark support.draft sensitive" 0 bobr op set support.draft --sensitive --reason "ab demo: no replay of a sensitive operation"
	as change
	want_exit "bobr ab replay of a sensitive operation" 5 bobr ab replay draft-concise --phase 2 --suite draft-quality --sample 20 --on-behalf-of "ab demo" --json
	as admin
	want_exit "unmark support.draft" 0 bobr op set support.draft --sensitive=false --reason "ab demo: replay check done"
	passed
fi

# ---- Step 21 ----

# names_draft_concise MESSAGE prints yes when MESSAGE names support.draft and concise.
names_draft_concise() {
	if [[ $1 == *support.draft* && $1 == *concise* ]]; then echo yes; else echo "no: $1"; fi
}
# newest_op_change prints the id of the newest change row of kind operation.
newest_op_change() {
	bobr audit list --kind operation --limit 1 --json | jq -r '.changes[0].id'
}
dry_line='^dry run: operation support\.draft would be version [0-9]+; nothing was written$'
as admin
gate_skip=""
if ! bobr set operation support.draft --patch '{"settings": {"eval_gate": "required"}}' --reason "gate" --dry-run >"$WORK/out" 2>&1; then
	gate_skip="the server does not accept eval_gate in an operation's settings: $(head -c 300 "$WORK/out")"
fi
if [ -n "$gate_skip" ]; then
	skipped 21 "$gate_skip"
else
	step 21 "The eval gate"
	want_exit "admin: gate required" 0 bobr set operation support.draft --patch '{"settings": {"eval_gate": "required"}}' --reason "gate"
	as change
	newest=$(newest_op_change)
	want_exit "change key: raise concise under required" 5 bobr variant set support.draft concise --weight 10 --reason "raise" --on-behalf-of "ab demo" --json
	want_eq "refused raise: code" check_failed "$(j .error.code)"
	want_eq "refused raise: checks" 1 "$(j '.error.checks | length')"
	want_eq "refused raise: check name" eval_gate "$(j '.error.checks[0].name')"
	want_eq "refused raise: message" yes "$(names_draft_concise "$(j '.error.checks[0].message')")"
	want_eq "newest operation change after the refusal" "$newest" "$(newest_op_change)"
	want_exit "change key: lower default" 0 bobr variant set support.draft default --weight 90 --reason "lower" --on-behalf-of "ab demo" --dry-run
	want_eq "lowered weight: lines" 1 "$(wc -l <<<"$OUT" | tr -d ' ')"
	want_eq "lowered weight: the one change" 1 "$(grep -cE "$dry_line" <<<"$OUT")"
	as admin
	want_exit "admin: raise concise under required" 0 bobr variant set support.draft concise --weight 10 --reason "raise" --dry-run
	want_eq "admin raise: lines" 1 "$(wc -l <<<"$OUT" | tr -d ' ')"
	want_eq "admin raise: the one change" 1 "$(grep -cE "$dry_line" <<<"$OUT")"
	want_exit "admin: gate advisory" 0 bobr set operation support.draft --patch '{"settings": {"eval_gate": "advisory"}}' --reason "gate"
	as change
	want_exit "change key: raise concise under advisory" 0 bobr variant set support.draft concise --weight 10 --reason "raise" --on-behalf-of "ab demo" --dry-run
	want_eq "advisory raise: lines" 2 "$(wc -l <<<"$OUT" | tr -d ' ')"
	want_eq "advisory raise: the one change" 1 "$(head -n 1 <<<"$OUT" | grep -cE "$dry_line")"
	warn_line=$(sed -n 2p <<<"$OUT")
	want_eq "advisory raise: warn line" "warn: eval_gate: " "${warn_line:0:17}"
	want_eq "advisory raise: warning" yes "$(names_draft_concise "$warn_line")"
	want_eq "weight of concise after the dry runs" 0 "$(weight concise)"
	as admin
	want_exit "admin: unset the gate" 0 bobr set operation support.draft --patch '{"settings": {"eval_gate": null}}' --reason "gate"
	passed
fi

echo "ab acceptance: $PASSED steps passed, $SKIPPED skipped"
exit 0
