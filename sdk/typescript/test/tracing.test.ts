// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// R21: the tracing helpers. An OpenTelemetry SDK with an in-memory exporter and a context manager stands in for the
// app's own setup.
import { test } from "node:test";
import assert from "node:assert/strict";
import * as otel from "@opentelemetry/api";
import { AsyncLocalStorageContextManager } from "@opentelemetry/context-async-hooks";
import { InMemorySpanExporter, SimpleSpanProcessor, TracerProvider, type ReadableSpan } from "@opentelemetry/sdk-trace";
import { Bobr, otlpConfig, retrieval, span, tool, trace } from "../src/index.js";
import { setOtelLoaderForTests } from "../src/trace.js";

otel.context.setGlobalContextManager(new AsyncLocalStorageContextManager().enable());
const exporter = new InMemorySpanExporter();
otel.trace.setGlobalTracerProvider(new TracerProvider({ spanProcessors: [new SimpleSpanProcessor({ exporter })] }));

// finished is the spans ended since the last call, oldest first.
function finished(): ReadableSpan[] {
  const out = exporter.getFinishedSpans();
  exporter.reset();
  return out;
}

type Seen = { url: string; headers: Headers; body: any };

// fakeBobr is a client whose fetch answers a chat completion on the chat route (a stream of one event when the body asks
// for a stream) and {} anywhere else.
function fakeBobr(seen: Seen[], answer: () => Response = () => Response.json({})): Bobr {
  const completion = { choices: [{ message: { role: "assistant", content: "hi" }, finish_reason: "stop" }], usage: { prompt_tokens: 1, completion_tokens: 1 } };
  return new Bobr({
    url: "http://bobr.test", key: "k",
    fetch: (async (input: string | URL | Request, init: RequestInit = {}) => {
      const url = String(input);
      seen.push({ url, headers: new Headers(init.headers), body: init.body ? JSON.parse(String(init.body)) : undefined });
      if (url.endsWith("/v1/chat/completions") && seen.at(-1)?.body?.stream === true) {
        const sse = `data: ${JSON.stringify({ choices: [{ delta: { content: "hi" }, finish_reason: "stop" }] })}\n\ndata: [DONE]\n\n`;
        return new Response(sse, { headers: { "Content-Type": "text/event-stream", "X-Bobr-Call-Id": "c1" } });
      }
      return url.endsWith("/v1/chat/completions") ? Response.json(completion, { headers: { "X-Bobr-Call-Id": "c1" } }) : answer();
    }) as typeof fetch,
  });
}

test("trace and tool record their spans", async () => {
  finished();
  let ids = { traceId: "", spanId: "" };
  const out = await trace("support-bot", {
    session: "sess-sdk", user: "user-sdk", tags: ["beta", "eu"], metadata: { plan: "pro" }, environment: "test", release: "1.2.3",
    input: "Where is order 1234?",
  }, async (t) => {
    ids = { traceId: t.traceId, spanId: t.spanId };
    const r = await tool("lookup_order", { order_id: "1234" }, async () => ({ status: "shipped" }));
    t.output("Order 1234 ships today.");
    return r;
  });
  assert.deepEqual(out, { status: "shipped" });
  const [t, root] = finished();
  assert.equal(root.name, "support-bot");
  assert.equal(root.kind, otel.SpanKind.INTERNAL);
  assert.equal(root.instrumentationScope.name, "bobr");
  assert.equal(root.parentSpanContext, undefined);
  assert.deepEqual({ traceId: root.spanContext().traceId, spanId: root.spanContext().spanId }, ids);
  assert.deepEqual(root.attributes, {
    "bobr.span.type": "agent", "bobr.trace.name": "support-bot", "bobr.session": "sess-sdk", "bobr.user": "user-sdk",
    "bobr.tags": ["beta", "eu"], "bobr.metadata.plan": "pro", "bobr.environment": "test", "bobr.release": "1.2.3",
    "bobr.input": "Where is order 1234?", "bobr.output": "Order 1234 ships today.",
  });
  assert.equal(t.name, "execute_tool lookup_order");
  assert.equal(t.kind, otel.SpanKind.INTERNAL);
  assert.equal(t.parentSpanContext?.spanId, ids.spanId);
  assert.equal(t.spanContext().traceId, ids.traceId);
  assert.deepEqual(t.attributes, {
    "bobr.span.type": "tool", "gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "lookup_order",
    "gen_ai.tool.call.arguments": '{"order_id":"1234"}', "gen_ai.tool.call.result": '{"status":"shipped"}',
  });
});

test("span and retrieval set their types", async () => {
  finished();
  await span("plan", { type: "chain", input: { step: 1 } }, async (s) => {
    await retrieval("shipping policy", () => [{ id: "doc-1", score: 0.82, text: "left out" }], { source: "kb" });
    await retrieval("returns", () => "no documents");
    s.output("planned");
  });
  const [kb, plain, plan] = finished();
  assert.equal(plan.name, "plan");
  assert.deepEqual(plan.attributes, { "bobr.span.type": "chain", "bobr.input": '{"step":1}', "bobr.output": "planned" });
  assert.equal(kb.name, "retrieval kb");
  assert.deepEqual(kb.attributes, {
    "bobr.span.type": "retriever", "gen_ai.operation.name": "retrieval", "gen_ai.data_source.id": "kb",
    "gen_ai.retrieval.query.text": "shipping policy", "gen_ai.retrieval.documents": '[{"id":"doc-1","score":0.82}]',
  });
  assert.equal(plain.name, "retrieval");
  assert.equal(plain.attributes["bobr.output"], "no documents");
  assert.equal(plain.attributes["gen_ai.retrieval.documents"], undefined);
  assert.equal(plain.parentSpanContext?.spanId, plan.spanContext().spanId);
});

test("an error is recorded and thrown again", async () => {
  finished();
  const boom = new TypeError("lookup failed");
  await assert.rejects(span("step", {}, () => { throw boom; }), (e) => e === boom);
  const [s] = finished();
  assert.deepEqual(s.status, { code: otel.SpanStatusCode.ERROR, message: "lookup failed" });
  assert.equal(s.events.length, 1);
  assert.equal(s.events[0].name, "exception");
  assert.equal(s.events[0].attributes?.["exception.type"], "TypeError");
  assert.equal(s.events[0].attributes?.["exception.message"], "lookup failed");
  assert.match(String(s.events[0].attributes?.["exception.stacktrace"]), /lookup failed/);
});

test("a tag that is not a string is left out and the function runs", async () => {
  finished();
  const tags = ["beta", null, 7, "eu"] as unknown as string[]; // runtime data, whatever the static type says
  assert.equal(await trace("support-bot", { tags }, () => "ran"), "ran");
  assert.equal(await trace("support-bot", { tags: "a,b" as unknown as string[] }, () => "ran too"), "ran too");
  const [listed, notList] = finished();
  assert.deepEqual(listed.attributes["bobr.tags"], ["beta", "eu"]);
  assert.equal(notList.attributes["bobr.tags"], undefined);
  assert.equal(otel.trace.getActiveSpan(), undefined); // both spans ended
});

// Security rule: a sensitive trace sends no text, on its own span and on every span under it.
test("sensitive records no text", async () => {
  finished();
  const boom = new Error("order 7731 is held");
  await assert.rejects(trace("support-bot", { sensitive: true, input: "secret 7731", session: "sess-sdk", tags: ["beta"] }, async (t) => {
    t.output("answer 7731");
    await tool("lookup_order", { order_id: "order 7731" }, () => { throw boom; });
  }), (e) => e === boom);
  const spans = finished();
  assert.equal(spans.length, 2);
  for (const s of spans) {
    for (const k of ["bobr.input", "bobr.output", "gen_ai.tool.call.arguments", "gen_ai.tool.call.result"]) {
      assert.equal(k in s.attributes, false, `${s.name} holds ${k}`);
    }
    assert.equal(s.attributes["bobr.sensitive"], true);
    assert.deepEqual(s.status, { code: otel.SpanStatusCode.ERROR });
    assert.deepEqual(s.events.map((e) => e.attributes), [{ "exception.type": "Error" }]);
    // Each text whole, not its digits: an event's time ([seconds, nanoseconds]) can hold 7731.
    assert.doesNotMatch(JSON.stringify({ a: s.attributes, s: s.status, e: s.events }), /(secret|answer|order) 7731/);
  }
  const [t, root] = spans;
  assert.equal(t.attributes["gen_ai.tool.name"], "lookup_order");
  assert.equal(root.attributes["bobr.session"], "sess-sdk");
  assert.deepEqual(root.attributes["bobr.tags"], ["beta"]);
});

test("values are cut at 1 MiB", async () => {
  finished();
  const input = "a".repeat(1_048_575) + "\u{1F600}"; // 1,048,575 bytes, then 4
  await span("big", { input }, () => undefined);
  const v = String(finished()[0].attributes["bobr.input"]);
  const bytes = Buffer.from(v, "utf8");
  assert.ok(bytes.length <= 1_048_576, `${bytes.length} bytes`);
  assert.equal(bytes.length, 1_048_575);
  assert.equal(new TextDecoder("utf-8", { fatal: true }).decode(bytes), v);
});

test("a lone surrogate is written as U+FFFD", async () => {
  finished();
  const half = "\u{1F600}".slice(0, 1); // a string cut through an emoji
  await trace("support-bot", { input: `ok ${half}`, tags: [half] }, () => undefined);
  const [s] = finished();
  assert.equal(s.attributes["bobr.input"], "ok \uFFFD");
  assert.deepEqual(s.attributes["bobr.tags"], ["\uFFFD"]);
});

test("a call inside a trace sends its session", async () => {
  finished();
  const seen: Seen[] = [];
  const client = fakeBobr(seen);
  const ask = { operation: "support.reply", messages: [{ role: "user" as const, content: "hi" }] };
  let root = { traceId: "", spanId: "" };
  await trace("support-bot", { session: "sess-42" }, async (t) => {
    root = { traceId: t.traceId, spanId: t.spanId };
    await span("inner", {}, () => client.call(ask)); // the nearest trace with a session, through a span
    await client.call({ ...ask, session: "mine" });
    for await (const _ of client.stream(ask)); // a stream takes the session too
  });
  await client.call(ask);
  const chats = seen.filter((s) => s.url.endsWith("/v1/chat/completions"));
  assert.equal(chats.length, 4);
  assert.equal(chats[0].headers.get("x-bobr-session"), "sess-42");
  assert.match(chats[0].headers.get("traceparent") ?? "", new RegExp(`^00-${root.traceId}-[0-9a-f]{16}-01$`));
  assert.equal(chats[1].headers.get("x-bobr-session"), "mine");
  assert.equal(chats[1].headers.get("traceparent"), `00-${root.traceId}-${root.spanId}-01`);
  assert.equal(chats[2].body.stream, true);
  assert.equal(chats[2].headers.get("x-bobr-session"), "sess-42");
  assert.equal(chats[2].headers.get("traceparent"), `00-${root.traceId}-${root.spanId}-01`);
  assert.equal(chats[3].headers.has("x-bobr-session"), false);
  assert.equal(chats[3].headers.has("traceparent"), false);
});

test("no OpenTelemetry API runs the function", async () => {
  finished();
  setOtelLoaderForTests(() => Promise.reject(new Error("Cannot find package '@opentelemetry/api'")));
  try {
    const out = await trace("support-bot", { session: "s", input: "x" }, async (t) => {
      assert.deepEqual({ traceId: t.traceId, spanId: t.spanId }, { traceId: "", spanId: "" });
      t.output("y");
      return (await tool("lookup_order", {}, () => 1)) + (await retrieval("q", () => 2)) + (await span("s", {}, () => 3));
    });
    assert.equal(out, 6);
    const boom = new Error("kept");
    await assert.rejects(span("s", {}, () => { throw boom; }), (e) => e === boom);
  } finally {
    setOtelLoaderForTests(() => import("@opentelemetry/api"));
  }
  assert.equal(finished().length, 0);
});

test("otlpConfig names the endpoint and key", () => {
  const client = new Bobr({ url: "http://bobr.test/", key: "bobr_k1" });
  const want = { url: "http://bobr.test/otlp/v1/traces", headers: { Authorization: "Bearer bobr_k1" } };
  assert.deepEqual(otlpConfig(client), want);
  assert.deepEqual(client.otlpConfig(), want);
});

test("score takes a trace target", async () => {
  const seen: Seen[] = [];
  const score = { id: "s1", name: "n", value: 1, state: "scored", source: "feedback", created_at: "2026-11-26T00:00:00Z" };
  const client = fakeBobr(seen, () => Response.json({ scores: [score] }));
  const t = "4bf92f3577b34da6a3ce929d0e0e4736";
  const s = "00f067aa0ba902b7";
  assert.deepEqual(await client.score({ traceId: t, spanId: s }, { name: "n", value: 1 }), { ok: true, score });
  await client.score({ sessionId: "sess-1" }, { name: "n", value: 1 });
  await client.score({ callId: "c1" }, { name: "n", value: 1 });
  await client.score("c2", { name: "n", value: 1 });
  assert.deepEqual(seen.map((x) => x.url), Array(4).fill("http://bobr.test/v1/scores"));
  assert.deepEqual(seen.map((x) => x.body), [
    { scores: [{ trace_id: t, span_id: s, name: "n", value: 1 }] },
    { scores: [{ session_id: "sess-1", name: "n", value: 1 }] },
    { scores: [{ call_id: "c1", name: "n", value: 1 }] },
    { scores: [{ call_id: "c2", name: "n", value: 1 }] },
  ]);
});
