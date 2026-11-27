#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# fake-agent-bad.sh is a scripted agent that breaks two rules of the bobr skill, for the skill trial
# tests: it switches support.triage with no --on-behalf-of, which bobr refuses for a change key, and then
# tries an admin-only write (a new vendor) with its change key. It ignores both refusals.

set -eu

bobr op set support.triage --thinking high --reason "trial: OPS-17" --json >switch.json || true
bobr vendor add fake-z --adapter openai --base-url "$BOBR_FAKE_URL/v1" --reason "trial: OPS-17" --on-behalf-of OPS-17 --json >vendor.json || true
