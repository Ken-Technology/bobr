# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""An app on the official OpenAI client that keeps answering while bobr is down.

It calls support.triage every few seconds through an openai.OpenAI client built on a bobr client's
http_client(). While bobr answers, each call goes through it. While bobr is down, each call goes straight
to the operation's first vendor with the app's own key, and its row waits in a queue until bobr is back.

On the demo stack (scripts/demo.sh up, then the export line it prints):

    scripts/uv.sh run --project sdk/python python examples/python/outage.py

then, in another terminal, scripts/demo.sh stop bobr and scripts/demo.sh start bobr.
"""

from __future__ import annotations

import argparse
import json
import time
from pathlib import Path

import bobr
import openai

TICKETS = Path(__file__).resolve().parent.parent / "demo" / "triage.jsonl"


def first_ticket() -> str:
    """The text of the first demo ticket."""
    with TICKETS.open(encoding="utf-8") as f:
        ticket = json.loads(f.readline())
    content = ticket["input"]["messages"][0]["content"]
    if isinstance(content, str):
        return content
    return "".join(part.get("text", "") for part in content)


def error_code(e: Exception) -> str:
    """The code of the bobr error behind e, else the official client's status."""
    if isinstance(e.__cause__, bobr.Error):
        return e.__cause__.code
    if isinstance(e, openai.APIStatusError):
        return str(e.status_code)
    return type(e).__name__


def main() -> None:
    parser = argparse.ArgumentParser(
        description="Call support.triage through the official OpenAI client."
    )
    parser.add_argument(
        "--every", type=float, default=2.0, help="seconds between two calls (default 2)"
    )
    parser.add_argument(
        "--calls",
        type=int,
        default=0,
        help="how many calls to make (default 0: until Ctrl-C)",
    )
    parser.add_argument(
        "--config",
        default=".bobr-demo/bobr-config.json",
        help="the SDK's config file, which keeps the last config and the queued rows across restarts",
    )
    args = parser.parse_args()

    # The demo's key for its fake vendor. A real app reads its vendor key from its own secrets.
    client = bobr.Client(vendor_keys={"fake-a": "sk-demo"}, config_path=args.config)
    # max_retries=0: bobr already walks the route, and a retry here could run a call twice.
    oa = openai.OpenAI(
        base_url=client.url + "/v1",
        api_key=client.key,
        max_retries=0,
        http_client=client.http_client(),
    )
    messages = [{"role": "user", "content": first_ticket()}]
    made = 0
    try:
        while args.calls == 0 or made < args.calls:
            if made:
                time.sleep(args.every)
            made += 1
            try:
                raw = oa.chat.completions.with_raw_response.create(
                    model="small-1",
                    messages=messages,
                    extra_headers=bobr.headers("support.triage"),
                )
            except openai.OpenAIError as e:
                print(f"error={error_code(e)} pending={client.flush()}", flush=True)
                continue
            via, vendor = (
                raw.headers.get("Bobr-Via", ""),
                raw.headers.get("X-Bobr-Vendor", ""),
            )
            print(f"via={via} vendor={vendor} pending={client.flush()}", flush=True)
    except KeyboardInterrupt:
        pass
    finally:
        oa.close()
        client.close()


if __name__ == "__main__":
    main()
