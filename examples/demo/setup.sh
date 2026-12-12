#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# setup.sh fills a fresh bobr with the demo: project demo and its admin key, the
# registry next to this script with its vendor pointed at the fake vendor, and the
# fake vendor's key. It needs only sh, sed and bobr, so it runs in the demo image
# (scripts/demo.sh up) and in the docs page harness (make docs-test) alike:
#
#   BOBR_URL=http://127.0.0.1:8080 BOBR_FAKE_URL=http://127.0.0.1:9901 \
#   BOBR_DEMO_DIR=.bobr-demo sh examples/demo/setup.sh
#
# The admin key goes to $BOBR_DEMO_DIR/admin.key (mode 0600). Run it again on the
# same server and it keeps that key and skips bobr init. bobr init sends
# BOBR_BOOTSTRAP_TOKEN when it is set.

set -eu

: "${BOBR_URL:?setup.sh needs BOBR_URL, the URL of the bobr server}"
: "${BOBR_FAKE_URL:?setup.sh needs BOBR_FAKE_URL, the root URL of the fake vendor}"
: "${BOBR_DEMO_DIR:?setup.sh needs BOBR_DEMO_DIR, the folder for the admin key}"
export BOBR_URL

case $0 in
*/*) here=${0%/*} ;;
*) here=. ;;
esac
keyfile=$BOBR_DEMO_DIR/admin.key

if [ ! -s "$keyfile" ]; then
	# bobr init exits 4 while bobr does not answer yet: try once a second for up to 60 seconds.
	tries=0
	while :; do
		rc=0
		out=$(bobr init --project demo --force --json) || rc=$?
		if [ "$rc" -ne 4 ] || [ "$tries" -ge 60 ]; then
			break
		fi
		tries=$((tries + 1))
		sleep 1
	done
	# Keep the key whenever the answer holds one: bobr init exits 1 with the key still in its JSON when
	# it created the project but could not save its own config file, and the project is made only once.
	(
		umask 077
		printf '%s\n' "$out" | sed -n 's/.*"key": *"\([^"]*\)".*/\1/p' >"$keyfile"
	)
	if [ "$rc" -ne 0 ]; then
		echo "setup.sh: bobr init exited $rc:" >&2
		printf '%s\n' "$out" | sed 's/"key": *"[^"]*"/"key": "(not shown)"/' >&2
		if [ ! -s "$keyfile" ]; then
			exit 1
		fi
		echo "setup.sh: it created the project all the same, and its key is in $keyfile" >&2
	elif [ ! -s "$keyfile" ]; then
		echo "setup.sh: bobr init printed no key" >&2
		exit 1
	fi
fi

read -r BOBR_KEY <"$keyfile"
export BOBR_KEY

sed "s|http://localhost:9901/v1|$BOBR_FAKE_URL/v1|g" "$here/registry.yaml" | bobr apply - --reason "demo setup"
printf 'sk-demo' | bobr vendor key set fake-a --value - --reason "demo setup"
