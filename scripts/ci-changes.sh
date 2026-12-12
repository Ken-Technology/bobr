#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# ci-changes.sh <base> [<head>] prints which CI jobs a change needs, one name=true|false line per job, for
# $GITHUB_OUTPUT: web, web_app, sdk_csharp, sdk_typescript, python, docs and docs_compose. The change is git
# diff <base> <head> (head defaults to HEAD). With no base, or a diff git cannot make, or an empty one, every
# job runs. The Go jobs are not here: scripts/goplan decides which Go packages a change reaches.
#
# A job runs unless every changed file is one it cannot read: each job has a skip list below, and any file not
# on it, a new folder or a workflow change included, runs the job. So the lists name only what a job provably
# never reads:
#
#   web/ files other than its Go package (web/*.go) and the static folder it embeds: the server never reads them.
#   sdk/csharp/, sdk/typescript/, sdk/python/: only their own job reads them; docs and docs_compose also read
#     sdk/python (the pages' python blocks run on it), and read sdk/csharp, sdk/typescript or web/ whenever a
#     page they run names that folder.
#   docs/, examples/, README.md, CONTRIBUTING.md: the server the SDK cases run against embeds none of them.
#   web/src/: the app's sources do not change what docs_compose's quickstart runs (its build setup,
#     web/package.json, the lockfile and web/.node-version still run it).
#
# The web job reads web/, api/ (the generated API types) and, for THIRD_PARTY_NOTICES, the Go modules the
# binary links: so it runs on any Go file, go.mod or go.sum change too. web_app tells whether it also runs the
# app's own checks (generated types, type check, tests, build), which read only web/ and api/: a Go change
# needs just the notices.
set -eu
cd "$(dirname "$0")/.."

jobs='web web_app sdk_csharp sdk_typescript python docs docs_compose'
all() {
	echo "ci-changes: $1; every job runs" >&2
	for j in $jobs; do echo "$j=true"; done
	exit 0
}

base=${1:-}
head=${2:-HEAD}
[ -n "$base" ] || all "no base to compare with"
# -z and --no-renames: every path as git has it (no quoting), and both sides of a rename.
files=$(git diff -z --name-only --no-renames "$base" "$head" | tr '\0' '\n') || all "git diff $base $head failed"
[ -n "$files" ] || all "the diff is empty"

# What the docs jobs read besides the docs: the code blocks they run (sh test and python test blocks of
# test: demo pages, internal/doctest) and the files a page or a skill links to (make docs-lint checks that
# each one exists).
runs() { # runs <page>...: the bodies of the pages' runnable blocks
	for p in "$@"; do
		[ -f "$p" ] && awk '/^```(sh|python) test/ { r = 1; next } /^```/ { r = 0 } r' "$p"
	done
	return 0
}
demo_pages=$(grep -rlx 'test: demo' docs 2>/dev/null || true)
# shellcheck disable=SC2086 # one page per word
demo_code=$(runs $demo_pages)
quickstart_code=$(runs docs/quickstart.md)
links=$(grep -rhoE '\]\([^)]*\)' docs skills README.md CONTRIBUTING.md 2>/dev/null || true)
reads() { # reads <text> <pattern>: true when the text matches the extended regexp
	printf '%s\n' "$1" | grep -qE "$2"
}
docs_reads_csharp=false docs_reads_typescript=false docs_reads_web=false
compose_reads_csharp=false compose_reads_typescript=false
if reads "$demo_code" 'sdk/csharp' || reads "$links" 'sdk/csharp'; then docs_reads_csharp=true; fi
if reads "$demo_code" 'sdk/typescript' || reads "$links" 'sdk/typescript'; then docs_reads_typescript=true; fi
if reads "$demo_code" 'web/|make web|pnpm' || reads "$links" '(^|[(/.])web/'; then docs_reads_web=true; fi
if reads "$quickstart_code" 'sdk/csharp'; then compose_reads_csharp=true; fi
if reads "$quickstart_code" 'sdk/typescript'; then compose_reads_typescript=true; fi

# web_not_go <file>: a web/ file that is not part of the web Go package or its embedded static folder.
web_not_go() {
	case $1 in
	*.go | web/static/*) return 1 ;;
	web/*) return 0 ;;
	esac
	return 1
}
server_never_reads() { # docs and examples: neither the server nor the SDK case runner reads them
	case $1 in
	docs/* | examples/* | README.md | CONTRIBUTING.md) return 0 ;;
	esac
	return 1
}

# skip_<job> <file>: true when the job cannot be affected by <file>.
skip_web() {
	case $1 in
	web/* | api/* | *.go | go.mod | go.sum | THIRD_PARTY_NOTICES | third_party/* | Makefile | scripts/* | .github/*) return 1 ;;
	esac
	return 0
}
skip_web_app() {
	case $1 in
	web/* | api/* | Makefile | scripts/* | .github/*) return 1 ;;
	esac
	return 0
}
skip_sdk() { # skip_sdk <own folder> <file>
	case $2 in
	"$1"/*) return 1 ;;
	*.go) return 1 ;;
	sdk/csharp/* | sdk/typescript/* | sdk/python/*) return 0 ;;
	esac
	web_not_go "$2" && return 0
	server_never_reads "$2" && return 0
	return 1
}
skip_sdk_csharp() { skip_sdk sdk/csharp "$1"; }
skip_sdk_typescript() { skip_sdk sdk/typescript "$1"; }
skip_python() { skip_sdk sdk/python "$1"; }
skip_docs() {
	case $1 in
	*.go) return 1 ;;
	sdk/csharp/*) [ "$docs_reads_csharp" = false ] && return 0 ;;
	sdk/typescript/*) [ "$docs_reads_typescript" = false ] && return 0 ;;
	esac
	[ "$docs_reads_web" = false ] && web_not_go "$1" && return 0
	return 1
}
skip_docs_compose() { # the image builds from the whole repo, web app included; the job runs docs/quickstart.md
	case $1 in
	docs/quickstart.md) return 1 ;;
	docs/* | web/src/*) return 0 ;;
	sdk/csharp/*) [ "$compose_reads_csharp" = false ] && return 0 ;;
	sdk/typescript/*) [ "$compose_reads_typescript" = false ] && return 0 ;;
	esac
	return 1
}

for j in $jobs; do
	run=false
	# A path holds no newline: git diff -z kept any that did, and tr turned it into two paths that run every job.
	while IFS= read -r f; do
		if ! "skip_$j" "$f"; then
			run=true
			break
		fi
	done <<EOF
$files
EOF
	echo "$j=$run"
done
echo "ci-changes: $(printf '%s\n' "$files" | wc -l | tr -d ' ') changed files" >&2
