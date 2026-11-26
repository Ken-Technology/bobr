#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# py-cases.sh runs the shared SDK cases that sdk/python/cases.txt lists against
# the Python SDK's driver, with make sdk-cases. Its arguments go to the driver:
# scripts/py-cases.sh --async drives the AsyncClient. Blank lines and # lines of
# cases.txt are skipped; every other line is the "name" of a file in
# sdk/testcases/cases/ or sdk/testcases/prompts/, or prompt_render_vectors, the
# case the runner builds from sdk/testcases/prompts/render.json.

set -eu

cd "$(dirname "$0")/.."

[ -f sdk/python/cases.txt ] || { echo "py-cases: sdk/python/cases.txt is missing" >&2; exit 1; }
names=$(grep -v -e '^[[:space:]]*#' -e '^[[:space:]]*$' sdk/python/cases.txt | tr -d ' \t\r' || true)
if [ -z "$names" ]; then
	echo "py-cases: sdk/python/cases.txt lists no case" >&2
	exit 0
fi

known=$(scripts/uv.sh run --project sdk/python --frozen python -I -c '
import json, sys
for path in sys.argv[1:]:
    with open(path) as f:
        case = json.load(f)
    print("prompt_render_vectors" if path.endswith("/prompts/render.json") else case["name"])
' sdk/testcases/cases/*.json sdk/testcases/prompts/*.json)

alt=
for name in $names; do
	if ! printf '%s\n' "$known" | grep -qxF -- "$name"; then
		echo "py-cases: no case named $name" >&2
		exit 1
	fi
	alt=${alt:+$alt|}$name
done

exec make sdk-cases DRIVER="scripts/uv.sh run --project sdk/python --frozen python -m bobr._driver $*" CASES="^($alt)\$"
