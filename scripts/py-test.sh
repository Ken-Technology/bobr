#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# py-test.sh checks the Python SDK in sdk/python: ruff's lint and format,
# pyright in strict mode, and its pytest tests. make py-test runs it.

set -eu

cd "$(dirname "$0")/.."

uv=scripts/uv.sh
"$uv" run --project sdk/python --frozen ruff check sdk/python
"$uv" run --project sdk/python --frozen ruff format --check sdk/python
(cd sdk/python && ../../scripts/uv.sh run --frozen pyright)
"$uv" run --project sdk/python --frozen pytest sdk/python/tests -q
