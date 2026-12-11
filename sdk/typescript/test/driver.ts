// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The driver for the shared SDK cases (sdk/testcases): one JSON message per stdin line,
// one JSON answer per stdout line, in order. Logs go to stderr only.
import { randomBytes } from "node:crypto";
import { createInterface } from "node:readline";
import * as otel from "@opentelemetry/api";
import { AsyncLocalStorageContextManager } from "@opentelemetry/context-async-hooks";
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-http";
import { SimpleSpanProcessor, TracerProvider } from "@opentelemetry/sdk-trace";
import {
  Bobr, BobrError, Prompt, otlpConfig, tool, trace, type CallInfo, type CallRequest, type CallResult, type CallScope, type EvalItem, type PrivacyNeed,
  type ResolvedPrompt,
} from "../src/index.js";

// A context manager makes the active span real, as an app's OpenTelemetry SDK does (R15).
otel.context.setGlobalContextManager(new AsyncLocalStorageContextManager().enable());

type Msg = Record<string, any>;
let client: Bobr | undefined;
let provider: TracerProvider | undefined; // the app's OpenTelemetry SDK: each span goes at once to bobr through the gateway (R21)

function request(m: Msg): CallRequest {
  return {
    operation: m.operation, messages: m.messages ?? [], model: m.model, maxTokens: m.max_tokens,
    temperature: m.temperature, thinking: m.thinking, tenant: m.tenant, entity: m.entity, unit: m.unit, session: m.session,
    run: m.run, variant: m.variant, traceparent: m.traceparent, tracestate: m.tracestate,
    pick: m.pick, privacy: privacy(m.privacy),
    cache: m.cache ? { noCache: m.cache.no_cache, noStore: m.cache.no_store, maxAgeSeconds: m.cache.max_age_seconds } : undefined,
    variables: m.variables,
  };
}

// withPrompt is the call's request with the prompt {name, label | version} it names, got by P1 (P7).
async function withPrompt(c: Bobr, m: Msg): Promise<CallRequest> {
  const req = request(m);
  if (m.prompt) req.prompt = await c.prompts.get(m.prompt.name, { label: m.prompt.label, version: m.prompt.version });
  return req;
}

// promptAnswer is prompt_get's answer: the prompt's fields flat, in snake_case.
function promptAnswer(p: Prompt): Msg {
  return {
    ok: true, name: p.name, version: p.version, label: p.label, type: p.type, text: p.text, messages: p.messages,
    variables: p.variables, hash: p.hash, is_fallback: p.isFallback,
  };
}

// privacy is the protocol's privacy requirement (snake_case) as the SDK's PrivacyNeed.
function privacy(p: Msg | undefined): PrivacyNeed | undefined {
  return p ? { zdr: p.zdr, noTraining: p.no_training, regions: p.regions } : undefined;
}

function wire(r: CallResult): Msg {
  return {
    text: r.text, finish_reason: r.finishReason,
    usage: {
      input_tokens: r.usage.inputTokens, cache_read_tokens: r.usage.cacheReadTokens, cache_write_tokens: r.usage.cacheWriteTokens,
      cache_write_long_tokens: r.usage.cacheWriteLongTokens, reasoning_tokens: r.usage.reasoningTokens, output_tokens: r.usage.outputTokens,
    },
    call_id: r.callId, vendor: r.vendor, model: r.model, variant: r.variant, cost_usd: r.costUsd, fell_back: r.fellBack, via: r.via,
    trace_id: r.traceId, payer: r.payer, privacy: r.privacy,
    cache: { status: r.cache.status, reason: r.cache.reason, age_seconds: r.cache.ageSeconds },
    budget: r.budget, // its keys are the wire names: name, bucket, used, remaining, resets, action
  };
}

// scope is the operation and scope fields of an evaluate or ocr message (R18).
function scope(m: Msg): CallScope {
  return {
    operation: m.operation, model: m.model, tenant: m.tenant, entity: m.entity, unit: m.unit, session: m.session,
    run: m.run, variant: m.variant, traceparent: m.traceparent,
  };
}

// info is the call fields of an evaluate or ocr answer.
function info(r: CallInfo): Msg {
  return { call_id: r.callId, vendor: r.vendor, model: r.model, variant: r.variant, cost_usd: r.costUsd, fell_back: r.fellBack, via: r.via };
}

// items maps the message's items to the SDK's: each part's image_url is imageUrl. Absent or null is none.
function items(list: Msg[] | null | undefined): EvalItem[] {
  return (list ?? []).map((it) => ({
    id: it.id, text: it.text, json: it.json,
    parts: it.parts?.map((p: Msg) => ({ type: p.type, text: p.text, imageUrl: p.image_url })),
  }));
}

// inSpan runs fn inside a new span that is a child of m.active_span: its trace id, flags and trace state, and a new
// span id. It answers fn's answer with the child's span id as active_span_id. With no active_span it runs fn as is.
async function inSpan(m: Msg, fn: () => Promise<Msg>): Promise<Msg> {
  const active = m.active_span;
  if (!active) return fn();
  const p = /^00-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})$/.exec(active.traceparent ?? "");
  if (!p) throw new Error("active_span.traceparent is not a valid version-00 traceparent");
  const child: otel.SpanContext = {
    traceId: p[1], spanId: randomBytes(8).toString("hex"), traceFlags: parseInt(p[3], 16),
    traceState: otel.createTraceState(active.tracestate), isRemote: false,
  };
  const answer = await otel.context.with(otel.trace.setSpanContext(otel.context.active(), child), fn);
  return { ...answer, active_span_id: child.spanId };
}

async function handle(m: Msg): Promise<Msg> {
  if (m.op === "config") {
    client = new Bobr({
      url: m.url, key: m.key, vendorKeys: m.vendor_keys ?? {}, timeoutMs: m.timeout_ms, resolveTtlMs: m.resolve_ttl_ms, configPath: m.config_path,
      promptTtlMs: m.prompt_ttl_ms, cacheDir: m.prompt_cache_dir,
    });
    provider = new TracerProvider({ spanProcessors: [new SimpleSpanProcessor({ exporter: new OTLPTraceExporter(otlpConfig(client)) })] });
    otel.trace.disable(); // a second config replaces the provider
    otel.trace.setGlobalTracerProvider(provider);
    return { ok: true, features: ["adapters", "prompts", "batch", "tracing"] };
  }
  if (!client) throw new Error("the first message must be config");
  switch (m.op) {
    case "call": {
      const c = client;
      return inSpan(m, async () => ({ ok: true, ...wire(await c.call(await withPrompt(c, m))) }));
    }
    case "stream": {
      const c = client;
      return inSpan(m, async () => { // the whole loop runs inside the span
        let events = 0;
        let text = "";
        let result: CallResult | undefined;
        for await (const ev of c.stream(await withPrompt(c, m))) {
          if (ev.text !== undefined) {
            events++;
            text += ev.text;
          }
          if (ev.result) result = ev.result;
        }
        if (!result) throw new Error("the stream ended without a result");
        return { ok: true, events, text, result: wire(result) };
      });
    }
    case "resolve":
      return {
        ok: true,
        resolved: await client.resolve({
          operation: m.operation, model: m.model, tenant: m.tenant, entity: m.entity, variant: m.variant, pick: m.pick, privacy: privacy(m.privacy),
        }),
      };
    case "report":
      return { ok: true, ...(await client.report(m.rows ?? [])) };
    case "flush":
      return { ok: true, pending: await client.flush() };
    case "evaluate": {
      const r = await client.evaluate({
        ...scope(m), items: items(m.items), questions: m.questions ?? [], context: m.context, allowAbstain: m.allow_abstain, extra: m.extra,
      });
      // The answer keys are single words, so the verdicts go out as they are.
      const usage = { units: r.usage.units, unit_kind: r.usage.unitKind, units_counted: r.usage.unitsCounted };
      return { ok: true, id: r.id, verdicts: r.verdicts, usage, ...info(r) };
    }
    case "ocr": {
      const d = m.document ?? {};
      const r = await client.ocr({
        ...scope(m), pages: m.pages, includeImageBase64: m.include_image_base64,
        document: { type: d.type, documentUrl: d.document_url, imageUrl: d.image_url, documentName: d.document_name },
      });
      const pages = r.pages.map((p) => ({ index: p.index, markdown: p.markdown })); // the driver table's fields
      return { ok: true, pages, pages_processed: r.pagesProcessed, ...info(r) };
    }
    case "budget_check":
      return { ok: true, check: await client.checkBudgets({ operation: m.operation, tenant: m.tenant, entity: m.entity }) };
    case "outcome": {
      const r = await client.outcome({
        name: m.name, unit: m.unit, tenant: m.tenant, entity: m.entity, callId: m.call_id, value: m.value, at: m.at, externalId: m.external_id,
      });
      if (r.error) throw r.error; // answered as a failed method
      return { ok: true, inserted: r.inserted, duplicates: r.duplicates };
    }
    case "trace": { // R21: the steps run inside the trace, then every span is exported before the answer
      const c = client;
      const steps: Msg[] = [];
      try {
        const ids = await trace(m.name, { session: m.session, user: m.user, input: m.input, sensitive: m.sensitive }, async (t) => {
          for (const s of m.steps ?? []) {
            if (s.op === "tool") steps.push({ ok: true, result: await tool(s.name, s.args, () => s.result) });
            else if (s.op === "call") steps.push({ ok: true, ...wire(await c.call(request(s))) });
            else throw new Error(`a trace step is a tool or a call, not ${s.op}`);
          }
          if (m.output !== undefined) t.output(m.output);
          return { trace_id: t.traceId, span_id: t.spanId };
        });
        return { ok: true, ...ids, steps };
      } finally {
        await provider?.forceFlush();
      }
    }
    case "score": {
      const target = m.call_id !== undefined ? m.call_id : { traceId: m.trace_id, spanId: m.span_id, sessionId: m.session_id };
      const r = await client.score(target, { name: m.name, value: m.value, choice: m.choice, comment: m.comment, externalId: m.external_id });
      if (!r.ok) throw r.error; // answered as a failed method
      return { ok: true, score: r.score };
    }
    case "score_delete": {
      const r = await client.deleteScore(m.external_id ? { externalId: m.external_id } : m.id);
      if (!r.ok) throw r.error; // answered as a failed method
      return { ok: true };
    }
    case "prompt_get":
      return promptAnswer(await client.prompts.get(m.name, { label: m.label, version: m.version, fallback: m.fallback }));
    case "prompt_render": {
      const p = m.prompt ? new Prompt(m.prompt as ResolvedPrompt) : await client.prompts.get(m.name, { label: m.label, version: m.version });
      const out = p.render(m.variables ?? {});
      return typeof out === "string" ? { ok: true, type: p.type, text: out } : { ok: true, type: p.type, messages: out };
    }
    case "prompt_preload":
      return { ok: true, count: await client.prompts.preload({ label: m.label }) };
    case "batch_submit": {
      const job = await client.batch.submit({
        operation: m.operation, within: m.within, deadline: m.deadline, lanes: m.lanes, escalate: m.escalate, maxCostUsd: m.max_cost_usd,
        confidence: m.confidence, maxConcurrency: m.max_concurrency, rows: m.rows ?? [], pageRows: m.page_rows,
      });
      if (m.wait) await job.wait();
      return { ok: true, job_id: job.id, job: job.job, added: job.added, skipped: job.skipped };
    }
    case "batch_show": {
      const job = await client.batch.get(m.job_id);
      return { ok: true, job_id: job.id, job: job.job };
    }
    case "batch_results": {
      const job = await client.batch.get(m.job_id);
      const results = [];
      for await (const r of job.results({ state: m.state, limit: m.limit })) results.push(r);
      results.sort((a, b) => (a.custom_id < b.custom_id ? -1 : a.custom_id > b.custom_id ? 1 : 0));
      return { ok: true, results };
    }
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
