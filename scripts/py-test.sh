#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# py-test.sh checks the Python SDK in sdk/python: ruff's lint and format,
# pyright in strict mode, pyright --verifytypes (every public name fully
# typed), and its pytest tests on Python 3.10 and 3.14, the oldest and the
# newest it supports. make py-test runs it. With UV_PYTHON set, everything runs
# on that Python alone: UV_PYTHON=3.10 make py-test.

set -eu

cd "$(dirname "$0")/.."

uv=scripts/uv.sh
"$uv" run --project sdk/python --frozen ruff check sdk/python
"$uv" run --project sdk/python --frozen ruff format --check sdk/python
(cd sdk/python && ../../scripts/uv.sh run --frozen pyright)
# The public API fully typed: pyright --verifytypes must score it 1. It exits 1
# when the score is lower, so its JSON is read whatever its exit code.
(cd sdk/python && ../../scripts/uv.sh run --frozen pyright --verifytypes bobr --ignoreexternal --outputjson || true) |
	"$uv" run --project sdk/python --frozen python -I -c '
import json, sys
try:
    report = json.load(sys.stdin)
except ValueError:
    sys.exit("verifytypes: pyright printed no JSON report")
types = report.get("typeCompleteness") or {}
score = types.get("completenessScore")
if score == 1:
    print("verifytypes: the public API of bobr is fully typed (score 1)")
    sys.exit(0)
for d in report.get("generalDiagnostics") or []:
    print("verifytypes:", d.get("message", ""), file=sys.stderr)
for s in types.get("symbols") or []:
    if not s.get("isTypeKnown") or s.get("isTypeAmbiguous"):
        print("verifytypes: not fully typed:", s.get("name"), file=sys.stderr)
        for d in s.get("diagnostics") or []:
            print("    " + d.get("message", "").replace("\n", "\n    "), file=sys.stderr)
sys.exit(f"verifytypes: the type completeness score is {score}, not 1")
'
# The tests on each Python, each in a fresh environment built from the lock
# file; uv fetches a Python the machine does not have.
for python in ${UV_PYTHON:-3.10 3.14}; do
	echo "py-test: the tests on Python $python"
	"$uv" run --project sdk/python --frozen --isolated --python "$python" pytest sdk/python/tests -q
done
