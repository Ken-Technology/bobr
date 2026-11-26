#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# go-test.sh <go> [packages]: make test. Runs go test -race on the packages (./... by default),
# and splits the slowest test packages across several processes. Their tests run one after
# another, so as one process each they took most of make test: internal/api about 5 minutes
# in CI, against under a minute for any other package.
#
# A split package's test binary is built once. Each process lists the package's tests and runs
# every Nth of them, so together the processes run each test exactly once. A test that passes
# in the package's own process passes here too, unless it leans on a test that ran before it.
#
# SPLIT is "<package>=<processes> ...", with paths relative to the module. SPLIT= splits nothing.
set -eu

go=$1
shift
[ $# -gt 0 ] || set -- ./...
split=${SPLIT-internal/api=4 internal/store=2}
mod=$("$go" list -m)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
"$go" list "$@" >"$tmp/pkgs"

# The split packages that are on the list, as <import path> <processes>.
: >"$tmp/split"
for s in $split; do
	p=$mod/${s%=*}
	if grep -qxF "$p" "$tmp/pkgs"; then
		echo "$p ${s#*=}" >>"$tmp/split"
	fi
done
cut -d' ' -f1 "$tmp/split" >"$tmp/split-pkgs"

fail=0
rest=$(grep -vxF -f "$tmp/split-pkgs" "$tmp/pkgs" || true)
if [ -n "$rest" ]; then
	# shellcheck disable=SC2086 # one word per package
	"$go" test -race -p 4 -timeout 20m $rest &
	rest_pid=$!
fi

# Build each split package once, then start its processes.
: >"$tmp/shards"
while read -r p n; do
	name=$(echo "$p" | tr / _)
	if ! "$go" test -race -c -o "$tmp/$name.test" "$p"; then
		echo "FAIL	$p [build failed]"
		fail=1
		continue
	fi
	dir=$("$go" list -f '{{.Dir}}' "$p")
	(cd "$dir" && "$tmp/$name.test" -test.list '.*') >"$tmp/$name.list"
	i=0
	while [ "$i" -lt "$n" ]; do
		re=$(awk -v n="$n" -v i="$i" 'NR % n == i' "$tmp/$name.list" | paste -sd'|' -)
		i=$((i + 1))
		[ -n "$re" ] || continue
		out=$tmp/$name.$i.out
		(
			start=$(date +%s)
			cd "$dir"
			if "$tmp/$name.test" -test.paniconexit0 -test.timeout=20m -test.run "^($re)\$" >"$out" 2>&1; then
				echo "ok  	$p	[$i/$n] $(($(date +%s) - start))s"
			else
				cat "$out"
				echo "FAIL	$p	[$i/$n] $(($(date +%s) - start))s"
				exit 1
			fi
		) &
		echo "$!" >>"$tmp/shards"
	done
done <"$tmp/split"

while read -r pid; do
	wait "$pid" || fail=1
done <"$tmp/shards"
if [ -n "$rest" ]; then
	wait "$rest_pid" || fail=1
fi
exit "$fail"
