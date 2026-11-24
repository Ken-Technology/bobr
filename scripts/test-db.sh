#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# test-db.sh starts the shared test Postgres, creates it when it does not exist,
# and waits until it is ready. make test-db runs it.
#
#   BOBR_TEST_PG_NAME        the container, default bobr-test-pg
#   BOBR_TEST_PG_PORT        the 127.0.0.1 port a new container publishes,
#                            default 54329; 0 lets Docker pick a free one
#   BOBR_TEST_PG_SOCKET_DIR  when set, a host directory the container mounts at
#                            /var/run/postgresql, where Postgres creates its
#                            Unix socket, so tests can connect without going
#                            through Docker's port forwarding
#
# make test reads the real port back with docker port, so it follows whatever
# port the container has. The container is a throwaway database on your own
# Docker daemon: one that exists but does not start, for example because
# another program took its port, that runs without publishing 5432 on the
# host, or that does not mount BOBR_TEST_PG_SOCKET_DIR when it is set, is
# removed and created again. A container made with a socket directory still
# publishes its port.

set -eu

name=${BOBR_TEST_PG_NAME:-bobr-test-pg}
port=${BOBR_TEST_PG_PORT:-54329}
sockdir=${BOBR_TEST_PG_SOCKET_DIR:-}
sockname=.s.PGSQL.5432

if [ -n "$sockdir" ]; then
	case $sockdir in
	/*) ;;
	*)
		echo "BOBR_TEST_PG_SOCKET_DIR must be an absolute path, not $sockdir" >&2
		exit 1
		;;
	esac
	if [ -L "$sockdir" ] || { [ -e "$sockdir" ] && [ ! -d "$sockdir" ]; }; then
		echo "BOBR_TEST_PG_SOCKET_DIR $sockdir must be a directory, not a link or a file" >&2
		exit 1
	fi
	# 0777: the container's postgres user, which rootless Docker maps to another
	# host user, creates its socket here. Postgres's entrypoint then takes the
	# directory over, so an existing one is left as it is.
	if [ ! -d "$sockdir" ]; then
		mkdir -p "$(dirname "$sockdir")"
		mkdir -m 0777 "$sockdir"
	fi
	sockdir=$(cd "$sockdir" && pwd -P)
	# A Unix socket path holds about 100 bytes at most.
	if [ $((${#sockdir} + ${#sockname} + 1)) -gt 100 ]; then
		echo "BOBR_TEST_PG_SOCKET_DIR $sockdir is too long: $sockdir/$sockname must fit in 100 bytes" >&2
		exit 1
	fi
fi

# socket_mount prints the host directory a container mounts at /var/run/postgresql.
socket_mount() {
	docker container inspect -f '{{range .Mounts}}{{if eq .Destination "/var/run/postgresql"}}{{.Source}}{{end}}{{end}}' "$1"
}

# create makes the container and starts it. When the start fails it removes the
# container it made, so a retry starts clean. When the name is taken because
# another job made the container a moment ago, it leaves that one to the ready
# loop below.
create() {
	set -- -p "127.0.0.1:$port:5432"
	if [ -n "$sockdir" ]; then
		set -- "$@" -v "$sockdir:/var/run/postgresql"
	fi
	if ! id=$(docker create --name "$name" -e POSTGRES_PASSWORD=bobr "$@" postgres:17); then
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
	elif [ -n "$sockdir" ] && [ "$(socket_mount "$id")" != "$sockdir" ]; then
		echo "$name does not keep its socket in $sockdir; removing it and creating it again" >&2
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
if [ -n "$sockdir" ]; then
	# The server listens on TCP only after its first-start setup, so the socket
	# it has now is the final server's. Check that this host sees it.
	i=0
	until [ -S "$sockdir/$sockname" ]; do
		i=$((i + 1))
		if [ "$i" -ge 10 ]; then
			echo "$name is ready, but its socket does not show in $sockdir on this host; Docker Desktop cannot share a Unix socket with the host, so unset BOBR_TEST_PG_SOCKET there" >&2
			exit 1
		fi
		sleep 1
	done
	echo "test Postgres ready on $sockdir/$sockname and $addr"
	exit 0
fi
echo "test Postgres ready on $addr"
