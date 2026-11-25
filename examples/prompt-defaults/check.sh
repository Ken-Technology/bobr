#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0
#
# check.sh [prefix] renders each prompt in this folder through `bobr prompt render` with the values in
# its .vars file and compares the output with the .txt file after substituting those values, byte for
# byte. Push the folder first: bobr prompt push --dir examples/prompt-defaults --prefix defaults/ --reason defaults
# BOBR names the bobr binary (default: bobr); BOBR_URL and BOBR_KEY reach the server as for any command.

set -u

prefix=${1:-defaults/}
BOBR=${BOBR:-bobr}
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# render renders prompt $1 with the values of the .vars file $2 into $tmp/got. It is one function call per
# file, so the --var arguments it builds with set -- are its own.
render() {
	name=$1
	vars=$2
	set --
	while IFS= read -r line || [ -n "$line" ]; do
		[ -n "$line" ] || continue
		set -- "$@" --var "$line"
	done <"$vars"
	"$BOBR" prompt render "$name" --label latest "$@" >"$tmp/got"
}

# expect writes the .txt file $1 with the values of the .vars file $2 put in, one sed per line, to $tmp/want.
expect() {
	cp "$1" "$tmp/want"
	while IFS= read -r line || [ -n "$line" ]; do
		[ -n "$line" ] || continue
		key=${line%%=*}
		value=${line#*=}
		sed "s/{{ *$key *}}/$value/g" "$tmp/want" >"$tmp/next" && mv "$tmp/next" "$tmp/want"
	done <"$2"
}

equal=0
total=0
for txt in "$here"/*.txt; do
	base=$(basename "$txt" .txt)
	name=$prefix$base
	total=$((total + 1))
	expect "$txt" "$here/$base.vars"
	if render "$name" "$here/$base.vars" && cmp -s "$tmp/got" "$tmp/want"; then
		equal=$((equal + 1))
		echo "ok $name"
	else
		echo "FAIL $name"
	fi
done
echo "$equal of $total equal"
[ "$equal" -eq "$total" ]
