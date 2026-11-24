#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# test-db.sh starts the shared test Postgres, creates it when it does not exist,
# and waits until it is ready. make test-db runs it.
#
#   BOBR_TEST_PG_NAME  the container, default bobr-test-pg
#   BOBR_TEST_PG_PORT  the 127.0.0.1 port a new container publishes, default
#                      54329; 0 lets Docker pick a free one
#
# make test reads the real port back with docker port, so it follows whatever
# port the container has. The container is a throwaway database on your own
# Docker daemon: one that exists but does not start, for example because
# another program took its port, or that runs without publishing 5432 on the
# host, is removed and created again.

set -eu

name=${BOBR_TEST_PG_NAME:-bobr-test-pg}
port=${BOBR_TEST_PG_PORT:-54329}

# create makes the container and starts it. When the start fails it removes the
# container it made, so a retry starts clean. When the name is taken because
# another job made the container a moment ago, it leaves that one to the ready
# loop below.
create() {
	if ! id=$(docker create --name "$name" -e POSTGRES_PASSWORD=bobr \
		-p "127.0.0.1:$port:5432" postgres:17); then
		docker container inspect "$name" >/dev/null 2>&1
		return
	fi
	docker start "$id" >/dev/null && return
	docker rm -f -v "$id" >/dev/null
	return 1
}

# start_new creates the container. With port 0 it tries a few times: the daemon
# picks a port that is free inside its own network namespace, and with several
# rootless daemons on one host that port can still be taken on the host.
start_new() {
	tries=1
	[ "$port" = 0 ] && tries=5
	i=0
	while [ "$i" -lt "$tries" ]; do
		create && return
		i=$((i + 1))
	done
	echo "could not start $name on 127.0.0.1:$port; when the port is taken, run make test-db BOBR_TEST_PG_PORT=0 to let Docker pick a free one" >&2
	exit 1
}

if id=$(docker container inspect -f '{{.Id}}' "$name" 2>/dev/null); then
	if ! docker start "$id" >/dev/null; then
		echo "$name exists but does not start; removing it and creating it again" >&2
		docker rm -f -v "$id" >/dev/null
		start_new
	elif [ -z "$(docker port "$id" 5432/tcp 2>/dev/null)" ]; then
		echo "$name publishes no host port for 5432; removing it and creating it again" >&2
		docker rm -f -v "$id" >/dev/null
		start_new
	fi
else
	start_new
fi

i=0
until docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres; do
	i=$((i + 1))
	if [ "$i" -ge 60 ]; then
		echo "$name is not ready after 60s" >&2
		exit 1
	fi
	sleep 1
done
addr=$(docker port "$name" 5432/tcp 2>/dev/null | head -n 1)
if [ -z "$addr" ]; then
	echo "$name publishes no host port for 5432" >&2
	exit 1
fi
echo "test Postgres ready on $addr"
