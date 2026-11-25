# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Call support.triage with the native bobr client, and print the label, how the call went and its cost.

On the demo stack (scripts/demo.sh up, then the export line it prints):

    scripts/uv.sh run --project sdk/python python examples/python/quickstart.py
"""

from __future__ import annotations

import json
from pathlib import Path

import bobr

TICKETS = Path(__file__).resolve().parent.parent / "demo" / "triage.jsonl"


def first_ticket() -> str:
    """The text of the first demo ticket."""
    with TICKETS.open(encoding="utf-8") as f:
        ticket = json.loads(f.readline())
    content = ticket["input"]["messages"][0]["content"]
    if isinstance(content, str):
        return content
    return "".join(part.get("text", "") for part in content)


def main() -> None:
    with bobr.Client() as client:  # BOBR_URL and BOBR_KEY from the environment
        r = client.call("support.triage", [{"role": "user", "content": first_ticket()}])
        print(f"label={r.text} via={r.via} vendor={r.vendor} cost={r.cost_usd}")
        client.flush()  # post any row a direct call queued before the process ends


if __name__ == "__main__":
    main()
