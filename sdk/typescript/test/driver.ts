// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The driver for the shared SDK cases (sdk/testcases): one JSON message per stdin line,
// one JSON answer per stdout line, in order. Logs go to stderr only.
import { createInterface } from "node:readline";
import { Bobr, BobrError, type CallRequest, type CallResult } from "../src/index.js";

type Msg = Record<string, any>;
let client: Bobr | undefined;

function request(m: Msg): CallRequest {
  return {
    operation: m.operation, messages: m.messages ?? [], model: m.model, maxTokens: m.max_tokens,
    temperature: m.temperature, thinking: m.thinking, tenant: m.tenant, entity: m.entity, unit: m.unit, session: m.session,
    run: m.run, variant: m.variant, traceparent: m.traceparent,
  };
}

function wire(r: CallResult): Msg {
  return {
    text: r.text, finish_reason: r.finishReason,
    usage: {
      input_tokens: r.usage.inputTokens, cache_read_tokens: r.usage.cacheReadTokens, cache_write_tokens: r.usage.cacheWriteTokens,
      cache_write_long_tokens: r.usage.cacheWriteLongTokens, reasoning_tokens: r.usage.reasoningTokens, output_tokens: r.usage.outputTokens,
    },
    call_id: r.callId, vendor: r.vendor, model: r.model, variant: r.variant, cost_usd: r.costUsd, fell_back: r.fellBack, via: r.via,
  };
}

async function handle(m: Msg): Promise<Msg> {
  if (m.op === "config") {
    client = new Bobr({
      url: m.url, key: m.key, vendorKeys: m.vendor_keys ?? {}, timeoutMs: m.timeout_ms, resolveTtlMs: m.resolve_ttl_ms, configPath: m.config_path,
    });
    return { ok: true };
  }
  if (!client) throw new Error("the first message must be config");
  switch (m.op) {
    case "call":
      return { ok: true, ...wire(await client.call(request(m))) };
    case "stream": {
      let events = 0;
      let text = "";
      let result: CallResult | undefined;
      for await (const ev of client.stream(request(m))) {
        if (ev.text !== undefined) {
          events++;
          text += ev.text;
        }
        if (ev.result) result = ev.result;
      }
      if (!result) throw new Error("the stream ended without a result");
      return { ok: true, events, text, result: wire(result) };
    }
    case "resolve":
      return { ok: true, resolved: await client.resolve({ operation: m.operation, model: m.model, tenant: m.tenant, entity: m.entity, variant: m.variant }) };
    case "report":
      return { ok: true, ...(await client.report(m.rows ?? [])) };
    case "flush":
      return { ok: true, pending: await client.flush() };
    default:
      return { ok: false, error: { code: "driver", message: `unknown op ${m.op}`, status: 0 } };
  }
}

for await (const line of createInterface({ input: process.stdin, crlfDelay: Infinity })) {
  if (line.trim() === "") continue;
  let answer: Msg;
  try {
    answer = await handle(JSON.parse(line));
  } catch (e) {
    answer = e instanceof BobrError
      ? { ok: false, error: { code: e.code, message: e.message, status: e.status, retry_after_ms: e.retryAfterMs, call_id: e.callId, retryable: e.retryable } }
      : { ok: false, error: { code: "driver", message: String(e), status: 0 } };
  }
  process.stdout.write(JSON.stringify(answer) + "\n");
}
process.exit(0); // idle keep-alive sockets must not hold the process open after stdin closes
