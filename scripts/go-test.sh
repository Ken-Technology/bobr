#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# go-test.sh <go> [packages]: make test. Runs go test -race on the packages (./... by default), as
# scripts/goplan plan lays them out: the packages one go test runs, at most 4 at a time, and the slowest
# packages split across several processes, each by the processes scripts/go-times.txt gives it. Their
# tests run one after another, so as one process each they took most of make test: internal/api about
# 5 minutes in CI, against under a minute for most packages. A package given as ./<folder>:<Test>,<Test>
# runs only those tests.
#
# A split package's test binary is built once. Each process lists the package's tests and runs every Nth
# of them, so together the processes run each test exactly once. A test that passes in the package's own
# process passes here too, unless it leans on a test that ran before it.
#
# LEG=<i>/<n> runs only leg i's share of n legs: n CI jobs given the same packages each compute the same
# plan, and together run every package and every process once. SPLIT="<folder>=<processes> ..." replaces
# the processes of the times file; SPLIT= splits nothing.
#
# RETRY=1 reruns each test that failed, once, alone, on the same build, when at most 5 failed and each
# failure names its test (a build failure, a panic or a timeout does not, and is not retried). A data race
# is never retried: the race detector found a real bug, which a rerun with other timing can miss. When
# every rerun passes, the run passes and prints a flaky warning that names each test. CI sets it on pull
# requests only, so a complete run shows every flaky test.
#
# FRESH=1 runs every test again (-count=1) instead of taking a pass from the go test cache. CI sets it on
# complete runs only: a complete run vouches for its commit and a CI fixer reads its flakes, so a cached
# pass must not stand in for a real one. A split package's processes run its test binary directly, which
# never reads the cache, with -test.count=1 either way.
#
# Each go test process may run 20 minutes: a test that hangs is cut off with a goroutine dump. The go test
# job's timeout-minutes in .github/workflows/ci.yml leaves room above it.
set -eu
timeout=20m
max_retries=5

go=$1
shift
count=
if [ "${FRESH:-}" = 1 ]; then count=-count=1; fi
[ $# -gt 0 ] || set -- ./...
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

if [ -n "${SPLIT+set}" ]; then set -- -split "$SPLIT" "$@"; fi
if [ -n "${LEG:-}" ]; then set -- -leg "$LEG" "$@"; fi
"$go" run "$here/goplan" plan -go "$go" "$@" >"$tmp/plan"
if [ ! -s "$tmp/plan" ]; then
	echo "go-test.sh: nothing to test${LEG:+ in leg $LEG}"
	exit 0
fi

fail=0
named=1     # every failure so far names the tests that failed, so a retry can tell
: >"$tmp/failed" # <import path> <output>, for each process that ran one package and failed
: >"$tmp/pids"

# The packages that run whole: one go test.
pkgs=$(awk '$1 == "pkg" { print $2 }' "$tmp/plan")
if [ -n "$pkgs" ]; then
	# shellcheck disable=SC2086 # one word per package
	{
		code=0
		"$go" test -race $count -p 4 -timeout "$timeout" $pkgs || code=$?
		echo "$code" >"$tmp/pkgs.exit"
	} 2>&1 | tee "$tmp/pkgs.out" &
	pkgs_pid=$!
fi

# The packages whose named tests run: one go test each.
k=0
while read -r kind p re; do
	[ "$kind" = run ] || continue
	k=$((k + 1))
	out=$tmp/run.$k.out
	(
		ok=0
		# shellcheck disable=SC2086 # count is one flag or none
		"$go" test -race $count -timeout "$timeout" -run "$re" "$p" >"$out" 2>&1 || ok=$?
		cat "$out"
		if [ "$ok" != 0 ]; then
			echo "$p $out" >>"$tmp/failed"
			exit 1
		fi
	) &
	echo "$!" >>"$tmp/pids"
done <"$tmp/plan"

# Build each split package once, then start its processes.
awk '$1 == "shard" { print $2 }' "$tmp/plan" | uniq >"$tmp/split"
while read -r p; do
	name=$(echo "$p" | tr / _)
	if ! "$go" test -race -c -o "$tmp/$name.test" "$p"; then
		echo "FAIL	$p [build failed]"
		fail=1 named=0
		continue
	fi
	"$go" list -f '{{.Dir}}' "$p" >"$tmp/$name.dir"
	(cd "$(cat "$tmp/$name.dir")" && "$tmp/$name.test" -test.list '.*') >"$tmp/$name.list"
done <"$tmp/split"
while read -r kind p i n; do
	[ "$kind" = shard ] || continue
	name=$(echo "$p" | tr / _)
	[ -x "$tmp/$name.test" ] || continue
	re=$(awk -v n="$n" -v i="$i" 'NR % n == i - 1' "$tmp/$name.list" | paste -sd'|' -)
	[ -n "$re" ] || continue
	out=$tmp/$name.$i.out
	(
		start=$(date +%s)
		cd "$(cat "$tmp/$name.dir")"
		if "$tmp/$name.test" -test.paniconexit0 -test.count=1 -test.timeout="$timeout" -test.run "^($re)\$" >"$out" 2>&1; then
			echo "ok  	$p	[$i/$n] $(($(date +%s) - start))s"
		else
			cat "$out"
			echo "FAIL	$p	[$i/$n] $(($(date +%s) - start))s"
			echo "$p $out" >>"$tmp/failed"
			exit 1
		fi
	) &
	echo "$!" >>"$tmp/pids"
done <"$tmp/plan"

while read -r pid; do
	wait "$pid" || fail=1
done <"$tmp/pids"
if [ -n "$pkgs" ]; then
	wait "$pkgs_pid" || true
	if [ "$(cat "$tmp/pkgs.exit")" != 0 ]; then
		fail=1
	fi
fi
[ "$fail" != 0 ] && [ "${RETRY:-}" = 1 ] || exit "$fail"

# failures <output> [<import path>]: prints "<import path> <test>..." for each package that failed in go
# test's output, or "<import path> -" when the failure names no test or is one no rerun of a test can
# clear (a build failure, a panic, a timeout, an exit, a data race). With an import path, the output is
# one process's.
failures() {
	awk -v pkg="${2-}" '
	function done(p) { if (p != "") print p (names == "" || bad ? " -" : names); names = ""; bad = 0 }
	/^--- FAIL: / { names = names " " $3; next }
	/^(panic: |fatal error: |WARNING: DATA RACE)/ || /race detected during execution of test/ { bad = 1 }
	/^FAIL\t.* \[[a-z ]*failed\]/ { bad = 1 }
	pkg == "" && /^FAIL\t/ { split($0, f, "\t"); p = f[2]; sub(/ .*/, "", p); done(p); next }
	pkg == "" && /^(ok  |\?   )\t/ { names = ""; bad = 0 }
	END { if (pkg != "") done(pkg) }
	' "$1"
}
{
	if [ -n "$pkgs" ]; then failures "$tmp/pkgs.out"; fi
	while read -r p out; do failures "$out" "$p"; done <"$tmp/failed"
} >"$tmp/retry"
if [ -n "$pkgs" ] && [ "$(cat "$tmp/pkgs.exit")" != 0 ] && [ -z "$(failures "$tmp/pkgs.out")" ]; then
	named=0 # go test failed and no package says why
fi
tests=$(awk '{ n += NF - 1 } END { print n + 0 }' "$tmp/retry")
if [ "$named" = 0 ] || grep -q ' -$' "$tmp/retry"; then
	echo "go-test.sh: a failure above names no test, or is one a rerun cannot clear (a build failure, a panic, a timeout, a data race), so none is retried"
	exit 1
fi
if [ "$tests" -gt "$max_retries" ]; then
	echo "go-test.sh: $tests tests failed, more than the $max_retries a retry reruns, so none is retried"
	exit 1
fi

# retry <import path> <test>: runs the test alone, on the build that failed.
retry() {
	name=$(echo "$1" | tr / _)
	if [ -x "$tmp/$name.test" ]; then
		(cd "$(cat "$tmp/$name.dir")" && "$tmp/$name.test" -test.paniconexit0 -test.timeout="$timeout" -test.run "^$2\$")
	else
		"$go" test -race -count=1 -timeout "$timeout" -run "^$2\$" "$1"
	fi
}
fail=0
while read -r p names; do
	for t in $names; do
		echo "go-test.sh: $p $t failed; running it again, alone"
		if retry "$p" "$t" >"$tmp/retry.out" 2>&1; then
			echo "::warning title=flaky::$p $t failed once and passed on its retry"
		else
			cat "$tmp/retry.out"
			echo "FAIL	$p	$t failed again on its retry"
			fail=1
		fi
	done
done <"$tmp/retry"
exit "$fail"
