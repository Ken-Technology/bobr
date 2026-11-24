#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# uv.sh runs the pinned uv (scripts/bootstrap-uv.sh installs it on first use)
# with the arguments it gets: scripts/uv.sh run --project sdk/python pytest.

set -eu

exec "$("$(dirname "$0")/bootstrap-uv.sh")" "$@"
