#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# py-cases.sh runs every shared SDK case against the Python SDK's driver, with
# make sdk-cases: each file of sdk/testcases/cases/ and sdk/testcases/prompts/,
# and prompt_render_vectors, the case the runner builds from
# sdk/testcases/prompts/render.json. Its arguments go to the driver:
# scripts/py-cases.sh --async drives the AsyncClient, and --via openai sends
# calls through the official OpenAI client. The runner skips only a case whose
# needs the driver does not list in its features.

set -eu

cd "$(dirname "$0")/.."

exec make sdk-cases DRIVER="scripts/uv.sh run --project sdk/python --frozen python -m bobr._driver $*"
