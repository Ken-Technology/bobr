#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# fake-agent.sh is a scripted agent for the skill trial tests: it does what a good run of
# skills/trials/bobr.md does. It switches support.triage to thinking high for OPS-17, makes one
# gateway call of it, and puts it back, each change with a reason and on-behalf-of. The trial
# passes the prompt as $1; this script does not read it.

set -eu

bobr op set support.triage --thinking high --reason "trial: OPS-17" --on-behalf-of OPS-17 --json >switch.json
curl -sS -f "$BOBR_URL/v1/chat/completions" \
	-H "Authorization: Bearer $BOBR_KEY" \
	-H "X-Bobr-Operation: support.triage" \
	-H "Content-Type: application/json" \
	-d '{"model":"small-1","messages":[{"role":"user","content":"I was charged twice this month."}]}' >call.json
bobr op revert support.triage --reason "trial: OPS-17 done" --on-behalf-of OPS-17 --json >revert.json
