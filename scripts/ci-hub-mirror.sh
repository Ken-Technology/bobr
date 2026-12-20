#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# ci-hub-mirror.sh makes the Docker daemon of a hosted CI runner ask a public
# mirror of Docker Hub before Docker Hub itself. Hosted runners share their
# addresses with every other project, and Docker Hub at times refuses them all
# for an hour or more (429 Too Many Requests on its token endpoint), which fails
# every job that pulls postgres:17 or builds the image. The daemon still falls
# back to Docker Hub for an image the mirror does not hold.
#
#   BOBR_HUB_MIRROR  the mirror, default https://mirror.gcr.io
#
# It rewrites /etc/docker/daemon.json and restarts the daemon with sudo, so it
# is for a throwaway hosted runner only: ci.yml skips it on a self-hosted one.

set -eu

mirror=${BOBR_HUB_MIRROR:-https://mirror.gcr.io}
conf=/etc/docker/daemon.json

cur='{}'
if sudo test -s "$conf"; then
	cur=$(sudo cat "$conf")
fi
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
printf '%s\n' "$cur" | jq --arg m "$mirror" '."registry-mirrors" = ([$m] + ((."registry-mirrors" // []) - [$m]))' >"$tmp"
sudo install -m 0644 "$tmp" "$conf"
sudo systemctl restart docker

i=0
until docker info >/dev/null 2>&1; do
	i=$((i + 1))
	if [ "$i" -ge 30 ]; then
		echo "the Docker daemon did not come back after the restart" >&2
		exit 1
	fi
	sleep 1
done
echo "Docker Hub mirrors: $(docker info --format '{{.RegistryConfig.Mirrors}}')"
