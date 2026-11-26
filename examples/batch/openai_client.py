# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Run an OpenAI batch on bobr with the official openai package: upload, create, poll, download.

On the batch demo stack (examples/batch/README.md), with demo.yaml applied:

    pip install openai
    export BOBR_KEY=<a bobr key with role call or above>
    python examples/batch/openai_client.py

BOBR_URL defaults to http://127.0.0.1:8080 and BOBR_OPERATION to support.summarize. The script prints the
batch's status, its request counts and the number of output lines, and exits 0 only when the batch completed,
no request failed and the output has one line per input custom_id.
"""

from __future__ import annotations

import json
import os
import sys
import time
from pathlib import Path

from openai import OpenAI

ROWS = Path(__file__).resolve().parent / "rows-100.openai.jsonl"
TERMINAL = {"completed", "failed", "expired", "cancelled"}


def input_ids() -> set[str]:
    """The custom ids of the input file."""
    with ROWS.open(encoding="utf-8") as f:
        return {json.loads(line)["custom_id"] for line in f if line.strip()}


def main() -> int:
    url = os.environ.get("BOBR_URL", "http://127.0.0.1:8080").rstrip("/")
    client = OpenAI(
        base_url=url + "/v1",
        api_key=os.environ["BOBR_KEY"],
        default_headers={"X-Bobr-Operation": os.environ.get("BOBR_OPERATION", "support.summarize")},
    )

    with ROWS.open("rb") as f:
        upload = client.files.create(file=f, purpose="batch")
    batch = client.batches.create(
        input_file_id=upload.id,
        endpoint="/v1/chat/completions",
        completion_window="24h",
    )
    print(f"batch {batch.id}: {batch.status}")
    while batch.status not in TERMINAL:
        time.sleep(2)
        batch = client.batches.retrieve(batch.id)

    lines: list[str] = []
    if batch.output_file_id:
        content = client.files.content(batch.output_file_id).text
        lines = [line for line in content.splitlines() if line.strip()]
    counts = batch.request_counts
    total, completed, failed = (counts.total, counts.completed, counts.failed) if counts else (0, 0, 0)
    print(f"status={batch.status} total={total} completed={completed} failed={failed} output_lines={len(lines)}")

    want = input_ids()
    got = [json.loads(line)["custom_id"] for line in lines]
    ok = batch.status == "completed" and failed == 0 and len(got) == len(want) and set(got) == want
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
