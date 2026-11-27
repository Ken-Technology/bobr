#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# demo.sh runs the demo compose stack: the root compose.yaml with
# deploy/compose.demo.yaml on top, a fake vendor in front of bobr and the demo
# data loaded. Needs Docker with Compose 2.24 or later.
#
#   scripts/demo.sh up                start it, and print the export line to copy
#   scripts/demo.sh stop <service>    stop one service, such as bobr
#   scripts/demo.sh start <service>   start it again
#   scripts/demo.sh down              remove the stack, its data and .bobr-demo/
#
# down removes a stack of this checkout even when .bobr-demo/ is gone, and refuses
# one that another checkout started under the same project name.
#
# Its secrets and the admin key live in .bobr-demo/ in the repo root. The compose
# project is COMPOSE_PROJECT_NAME, bobr-demo by default: never the root
# compose.yaml's own name, bobr, so down -v cannot remove the volumes of a real
# bobr started from the same checkout. BOBR_PORT and BOBR_FAKE_PORT move bobr and
# the fake vendor off their ports on this machine, 8080 and 9901
# (deploy/compose.demo.yaml).

set -eu

cd "$(dirname "$0")/.."

usage() {
	echo "usage: scripts/demo.sh up | stop <service> | start <service> | down" >&2
	exit 2
}

compose() {
	docker compose -p "${COMPOSE_PROJECT_NAME:-bobr-demo}" --env-file .bobr-demo/.env \
		-f compose.yaml -f deploy/compose.demo.yaml "$@"
}

# random prints n random bytes as base64 without / + and =.
random() {
	head -c "$1" /dev/urandom | base64 | tr -d '/+=\n'
}

need_env() {
	if [ ! -f .bobr-demo/.env ]; then
		echo "demo: no demo stack is set up here; run scripts/demo.sh up" >&2
		exit 1
	fi
}

case "${1:-}" in
up)
	[ $# -eq 1 ] || usage
	mkdir -p .bobr-demo
	chmod 700 .bobr-demo
	if [ ! -f .bobr-demo/.env ]; then
		# The setup container writes the admin key into .bobr-demo/ as you. Rootless Docker
		# maps you to root in a container, and any other user there cannot write to the folder.
		if docker info --format '{{range .SecurityOptions}}{{println .}}{{end}}' 2>/dev/null | grep -q '^name=rootless'; then
			uid=0 gid=0
		else
			uid=$(id -u) gid=$(id -g)
		fi
		(
			umask 077
			{
				echo "BOBR_MASTER_KEY=$(head -c 32 /dev/urandom | base64 | tr -d '\n')"
				echo "POSTGRES_PASSWORD=$(random 24)"
				echo "BOBR_BOOTSTRAP_TOKEN=$(random 24)"
				echo "DEMO_UID=$uid"
				echo "DEMO_GID=$gid"
			} >.bobr-demo/.env.new
			chmod 600 .bobr-demo/.env.new
			mv .bobr-demo/.env.new .bobr-demo/.env
		)
	fi
	compose up -d --build
	if ! out=$(compose wait demo-setup 2>&1); then
		echo "demo: the demo setup failed: $out" >&2
		echo "Its logs:" >&2
		compose logs --no-color demo-setup >&2 || true
		exit 1
	fi
	echo
	echo "The demo is up. Copy this line into your shell:"
	echo
	echo "export BOBR_URL=http://localhost:${BOBR_PORT:-8080} BOBR_KEY=\$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://localhost:${BOBR_FAKE_PORT:-9901}"
	;;
stop | start)
	[ $# -eq 2 ] || usage
	need_env
	compose "$1" "$2"
	;;
down)
	[ $# -eq 1 ] || usage
	if [ -f .bobr-demo/.env ]; then
		compose down -v
	else
		# Nothing set up here, or .bobr-demo/ removed by hand: placeholders let compose read
		# its files, so a stack left behind still goes. The project name is the same in every
		# checkout, so first make sure no other checkout started the stack.
		project=${COMPOSE_PROJECT_NAME:-bobr-demo}
		others=$(docker ps -a --filter "label=com.docker.compose.project=$project" \
			--format '{{.Label "com.docker.compose.project.working_dir"}}' |
			sort -u | grep -Fxv -e "$PWD" -e "$(pwd -P)" || :)
		if [ -n "$others" ]; then
			echo "demo: the $project stack was started from $others, not from this checkout; run scripts/demo.sh down there" >&2
			exit 1
		fi
		POSTGRES_PASSWORD=unused BOBR_MASTER_KEY=unused BOBR_BOOTSTRAP_TOKEN=unused DEMO_UID=0 DEMO_GID=0 \
			docker compose -p "$project" --env-file /dev/null \
			-f compose.yaml -f deploy/compose.demo.yaml down -v
	fi
	rm -rf .bobr-demo
	;;
*)
	usage
	;;
esac
