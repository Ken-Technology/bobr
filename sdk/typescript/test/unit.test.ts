// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { chmod, mkdtemp, readdir, readFile, rm, stat, writeFile } from "node:fs/promises";
import { createServer, type RequestListener } from "node:http";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Bobr, BobrError, type BobrOptions, type Resolved, type StreamEvent } from "../src/index.js";
import { cost, keyAllowed, planDirect, traceId } from "../src/direct.js";
import { cacheControl, parseBudgetHeader } from "../src/openai.js";
import { uuidv7 } from "../src/uuid.js";
import * as otel from "@opentelemetry/api";
import { AsyncLocalStorageContextManager } from "@opentelemetry/context-async-hooks";
import { setOtelLoaderForTests } from "../src/trace.js";

type Seen = { url: string; headers: Headers; body: any };
type Handler = (url: string, init: RequestInit) => Response | Promise<Response>;

function fakeFetch(seen: Seen[], h: Handler): typeof fetch {
  return (async (input: string | URL | Request, init: RequestInit = {}) => {
    const url = String(input);
    seen.push({ url, headers: new Headers(init.headers), body: init.body ? JSON.parse(String(init.body)) : undefined });
    return h(url, init);
  }) as typeof fetch;
}

const resolved = {
  operation: "support.reply", group: "support", variant: "default", type: "chat", sensitive: false,
  settings: { model: "small-1", thinking: "low", max_tokens: 512 },
  model_name: "small-1", model_version: 1,
  model: { types: ["chat"], price: { input: 1, output: 2 }, route: [{ vendors: [{ vendor: "fake-a", vendor_model: "small-1" }] }] },
  config_hash: "",
  vendors: { "fake-a": { adapter: "openai", base_url: "https://vendor.test/v1/" } },
};

const completion = {
  choices: [{ message: { role: "assistant", content: "hi there" }, finish_reason: "stop" }],
  usage: { prompt_tokens: 12, completion_tokens: 5, prompt_tokens_details: { cached_tokens: 2 } },
};

const bobrHeaders = { "X-Bobr-Call-Id": "c1", "X-Bobr-Vendor": "fake-a", "X-Bobr-Model": "small-1", "X-Bobr-Variant": "default", "X-Bobr-Cost": "0.00002" };

test("a call falls back to the first vendor when the gateway gets no answer", async () => {
  const seen: Seen[] = [];
  let gatewayUp = true;
  const client = new Bobr({
    url: "http://bobr.test", key: "k", vendorKeys: { "fake-a": "sk-a" },
    fetch: fakeFetch(seen, (url) => {
      if (url.startsWith("http://bobr.test")) {
        if (!gatewayUp) throw new TypeError("fetch failed");
        if (url.includes("/admin/v1/resolve")) return Response.json(resolved);
        return Response.json(completion, { headers: bobrHeaders });
      }
      return Response.json(completion);
    }),
  });
  const ask = { operation: "support.reply", messages: [{ role: "user" as const, content: "hi" }] };

  const first = await client.call(ask);
  assert.equal(first.via, "gateway");
  assert.equal(first.costUsd, 0.00002);
  assert.equal(await client.flush(), 0); // waits for the refresh the call started
  assert.ok(seen.some((s) => s.url.startsWith("http://bobr.test/admin/v1/resolve?")), "no resolve after the first call");

  gatewayUp = false;
  const second = await client.call({ ...ask, maxTokens: 9 });
  assert.equal(second.via, "direct");
  assert.equal(second.vendor, "fake-a");
  assert.equal(second.text, "hi there");
  assert.match(second.callId, /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  assert.deepEqual(second.usage, { inputTokens: 10, cacheReadTokens: 2, cacheWriteTokens: 0, cacheWriteLongTokens: 0, reasoningTokens: 0, outputTokens: 5 });
  assert.equal(second.costUsd, 0.000022); // (10*1 + 2*1 + 5*2) / 1e6: no cache_read price, so cache reads bill at input

  const direct = seen.at(-1)!;
  assert.equal(direct.url, "https://vendor.test/v1/chat/completions");
  assert.equal(direct.headers.get("authorization"), "Bearer sk-a");
  assert.equal(direct.body.model, "small-1");
  assert.equal(direct.body.max_tokens, 512); // the registry wins over the caller's 9
  assert.equal(direct.body.reasoning_effort, "low");
  assert.equal("stream" in direct.body, false);

  assert.equal(await client.flush(), 1); // the gateway is still down, so the row stays queued
});

test("no key for the first vendor is gateway_unreachable, and nothing is sent to it", async () => {
  const seen: Seen[] = [];
  let gatewayUp = true;
  const client = new Bobr({
    url: "http://bobr.test", key: "k",
    fetch: fakeFetch(seen, (url) => {
      if (!gatewayUp) throw new TypeError("fetch failed");
      return url.includes("/admin/v1/resolve") ? Response.json(resolved) : Response.json(completion, { headers: bobrHeaders });
    }),
  });
  await client.call({ operation: "support.reply", messages: [{ role: "user", content: "hi" }] });
  await client.flush(); // waits for the refresh the call started
  gatewayUp = false;
  const sent = seen.length;
  await assert.rejects(client.call({ operation: "support.reply", messages: [{ role: "user", content: "hi" }] }),
    (e: unknown) => e instanceof BobrError && e.code === "gateway_unreachable" && e.status === 0 && /fake-a/.test(e.message));
  assert.equal(seen.length, sent + 1); // the one refused gateway request, nothing to the vendor
});

// rig is a client on a fake fetch: bobr at http://bobr.test, the vendor anywhere else. gateway may
// answer a request to bobr itself; when it returns undefined, the default answer goes out.
function rig(o: { options?: BobrOptions; config?: object; gateway?: (url: string, init: RequestInit) => Response | Promise<Response | undefined> | undefined; vendor?: Handler } = {}) {
  const seen: Seen[] = [];
  const state = { up: true };
  const client = new Bobr({
    url: "http://bobr.test/", key: "k", vendorKeys: { "fake-a": "sk-a" }, ...o.options,
    fetch: fakeFetch(seen, async (url, init) => {
      if (url.startsWith("http://bobr.test")) {
        if (!state.up) throw new TypeError("fetch failed", { cause: Object.assign(new Error("connect ECONNREFUSED"), { code: "ECONNREFUSED" }) });
        const res = await o.gateway?.(url, init);
        if (res) return res;
        if (url.includes("/admin/v1/resolve")) return Response.json(o.config ?? resolved);
        if (url.includes("/v1/ledger/calls")) return Response.json({ inserted: JSON.parse(String(init.body)).calls.length, skipped: 0 });
        return Response.json(completion, { headers: bobrHeaders });
      }
      return o.vendor ? o.vendor(url, init) : Response.json(completion);
    }),
  });
  const to = (prefix: string) => seen.filter((s) => s.url.startsWith(prefix));
  return {
    client, seen, state,
    chats: () => to("http://bobr.test/v1/chat/completions"),
    resolves: () => to("http://bobr.test/admin/v1/resolve"),
    posts: () => to("http://bobr.test/v1/ledger/calls"),
    vendor: () => to("https://vendor.test"),
  };
}

const ask = { operation: "support.reply", messages: [{ role: "user" as const, content: "hi" }] };

function isError(code: string, status: number, more: (e: BobrError) => boolean = () => true) {
  return (e: unknown) => {
    assert.ok(e instanceof BobrError, `not a BobrError: ${e}`);
    assert.equal(e.code, code);
    assert.equal(e.status, status);
    return more(e);
  };
}

test("R1, R5: a URL fetch cannot send to is refused when the client is built, never a gateway that is down", () => {
  for (const url of ["bobr.internal:8080", "localhost:8080", "http://bad host", "ftp://bobr.test", "http://user:secret@bobr.test"]) {
    assert.throws(() => new Bobr({ url, fetch: (() => assert.fail("nothing is sent")) as typeof fetch }), TypeError, url);
  }
  for (const url of ["http://localhost:8080", "https://bobr.test/base/"]) assert.ok(new Bobr({ url }));
  // Trailing slashes go, in time linear in the URL: a long run of slashes inside it stays.
  assert.equal(new Bobr({ url: "https://bobr.test/base///" }).otlpConfig().url, "https://bobr.test/base/otlp/v1/traces");
  const slashes = "http://bobr.test" + "/".repeat(100_000) + "x";
  assert.equal(new Bobr({ url: slashes }).otlpConfig().url, slashes + "/otlp/v1/traces");
});

test("R2: the request carries the operation, the scope headers, the key and the caller's fields", async () => {
  const r = rig();
  const res = await r.client.call({ ...ask, model: "small-2", maxTokens: 64, temperature: 0, thinking: "max", tenant: "t1", entity: "e1", unit: "u1", session: "s1" });
  assert.equal(res.via, "gateway");
  assert.equal(res.callId, "c1");
  assert.equal(res.fellBack, false);
  const sent = r.chats()[0];
  assert.equal(sent.url, "http://bobr.test/v1/chat/completions"); // the trailing slash of the URL is dropped
  for (const [h, v] of Object.entries({
    authorization: "Bearer k", "content-type": "application/json", accept: "application/json",
    "x-bobr-operation": "support.reply", "x-bobr-tenant": "t1", "x-bobr-entity": "e1", "x-bobr-unit": "u1", "x-bobr-session": "s1",
  })) assert.equal(sent.headers.get(h), v, h);
  assert.deepEqual(sent.body, { model: "small-2", messages: ask.messages, max_tokens: 64, temperature: 0, reasoning_effort: "xhigh" });
  await r.client.flush();
  const q = new URL(r.resolves()[0].url).searchParams;
  assert.deepEqual(Object.fromEntries(q), { operation: "support.reply", type: "chat", model: "small-2", tenant: "t1", entity: "e1", fallback: "true" });

  await r.client.call({ ...ask, tenant: "t1", entity: "e1", unit: "u2" });
  assert.equal(r.resolves().length, 1, "a fresh config for the same operation, tenant and entity is not resolved again");
});

const traceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01";

test("R2: run and traceparent go as X-Bobr-Run and traceparent, only when set", async () => {
  const r = rig();
  await r.client.call({ ...ask, run: "r1", traceparent });
  await r.client.call(ask);
  const [set, unset] = r.chats();
  assert.equal(set.headers.get("x-bobr-run"), "r1");
  assert.equal(set.headers.get("traceparent"), traceparent);
  assert.equal(unset.headers.has("x-bobr-run"), false);
  assert.equal(unset.headers.has("traceparent"), false);
});

test("R2: an array content is its text parts joined, and X-Bobr-Fell-Back is read", async () => {
  const r = rig({
    gateway: (url) => url.includes("/chat/") ? Response.json(
      { choices: [{ message: { content: [{ type: "text", text: "a" }, { type: "image" }, { type: "text", text: "b" }] }, finish_reason: "length" }] },
      { headers: { ...bobrHeaders, "X-Bobr-Fell-Back": "true" } }) : undefined,
  });
  const res = await r.client.call(ask);
  assert.equal(res.text, "ab");
  assert.equal(res.finishReason, "length");
  assert.equal(res.fellBack, true);
  assert.deepEqual(res.usage, { inputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, cacheWriteLongTokens: 0, reasoningTokens: 0, outputTokens: 0 });
});

test("R4, R13: a 502 from bobr itself is final: server_error with its call id, sent once, no fallback", async () => {
  const r = rig({
    gateway: (url) => url.includes("/chat/") ? Response.json({ error: { code: "server_error", message: "m" } },
      { status: 502, headers: { "X-Bobr-Call-Id": "c9", "x-should-retry": "false" } }) : undefined,
  });
  await r.client.resolve({ operation: "support.reply" }); // a cached config the fallback could use
  await assert.rejects(r.client.call(ask), isError("server_error", 502, (e) => e.callId === "c9" && !e.retryable && e.retryAfterMs === 0 && e.message === "m"));
  assert.equal(r.chats().length, 1);
  assert.equal(r.vendor().length, 0);
});

test("R5: a 503 from a proxy, with no X-Bobr-Call-Id, counts as down, plain text or JSON", async () => {
  for (const answer of [
    () => new Response("gateway unavailable", { status: 503, headers: { "Content-Type": "text/plain" } }),
    () => Response.json({ error: { code: "unavailable", message: "the database is down" } }, { status: 503, headers: { "Retry-After": "1" } }),
  ]) {
    let broken = false;
    const r = rig({ gateway: (url) => (broken ? answer() : undefined) });
    await r.client.resolve({ operation: "support.reply" });
    broken = true;
    const res = await r.client.call(ask);
    assert.equal(res.via, "direct");
    assert.equal(r.vendor().length, 1);
  }
});

test("R5: a 401, and a 504 that carries X-Bobr-Call-Id, are errors and never a fallback", async () => {
  let answer = () => Response.json({ error: { code: "unauthorized", message: "unknown key" } }, { status: 401 });
  const r = rig({ gateway: (url) => (url.includes("/chat/") ? answer() : undefined) });
  await r.client.resolve({ operation: "support.reply" });
  await assert.rejects(r.client.call(ask), isError("unauthorized", 401, (e) => e.callId === "" && e.message === "unknown key"));
  answer = () => Response.json({ error: { code: "timeout", message: "vendor timeout" } }, { status: 504, headers: { "X-Bobr-Call-Id": "c2" } });
  await assert.rejects(r.client.call(ask), isError("timeout", 504, (e) => e.callId === "c2"));
  assert.equal(r.vendor().length, 0);
});

test("R4: an error with no JSON body is http_<status>, with no call id, retry delay or retry", async () => {
  const r = rig({ gateway: (url) => (url.includes("/chat/") ? new Response("oops", { status: 400, headers: { "Retry-After": "1.5" } }) : undefined) });
  await assert.rejects(r.client.call(ask), isError("http_400", 400, (e) => e.callId === "" && e.retryAfterMs === 0 && !e.retryable && e.message !== ""));
});

test("R4, R13: limited with Retry-After 2 and x-should-retry true is retryable after 2000 ms, and sent once", async () => {
  const r = rig({
    gateway: (url) => url.includes("/chat/") ? Response.json({ error: { code: "limited", message: "too many calls" } },
      { status: 503, headers: { "X-Bobr-Call-Id": "c3", "Retry-After": "2", "x-should-retry": "true" } }) : undefined,
  });
  await assert.rejects(r.client.call(ask), isError("limited", 503, (e) => e.retryAfterMs === 2000 && e.retryable && e.callId === "c3"));
  assert.equal(r.chats().length, 1);
});

test("R6: no headers within the timeout is a timeout, status 0, and never a fallback", async () => {
  const r = rig({
    options: { timeoutMs: 50 },
    gateway: (url, init) => url.includes("/chat/")
      ? new Promise<Response>((_, reject) => init.signal!.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError"))))
      : undefined,
  });
  await r.client.resolve({ operation: "support.reply" });
  const start = Date.now();
  await assert.rejects(r.client.call(ask), isError("timeout", 0, (e) => e.callId === "" && !e.retryable));
  assert.ok(Date.now() - start < 2000);
  assert.equal(r.vendor().length, 0);
});

test("R6: a timeoutMs of 0, below 0 or NaN is the default 60 seconds, not an instant timeout", async () => {
  for (const timeoutMs of [0, -1, NaN]) {
    const r = rig({
      options: { timeoutMs },
      gateway: (url, init) => url.includes("/chat/")
        ? new Promise<Response>((resolve, reject) => {
          const t = setTimeout(() => resolve(Response.json(completion, { headers: bobrHeaders })), 20);
          init.signal!.addEventListener("abort", () => (clearTimeout(t), reject(new DOMException("aborted", "AbortError"))));
        })
        : undefined,
    });
    assert.equal((await r.client.call(ask)).via, "gateway", `timeoutMs ${timeoutMs}`);
  }
});

test("the caller's abort rejects with its reason and never falls back", async () => {
  const r = rig({
    gateway: (url, init) => url.includes("/chat/")
      ? new Promise<Response>((_, reject) => init.signal!.addEventListener("abort", () => reject(init.signal!.reason)))
      : undefined,
  });
  await r.client.resolve({ operation: "support.reply" });
  const ctl = new AbortController();
  const reason = new Error("the user left");
  setTimeout(() => ctl.abort(reason), 10);
  await assert.rejects(r.client.call({ ...ask, signal: ctl.signal }), (e) => e === reason);
  assert.equal(r.vendor().length, 0);
});

// listen starts a local HTTP server for a test and closes it, with its connections, when the test ends.
async function listen(t: { after(fn: () => unknown): void }, handler: RequestListener): Promise<string> {
  const server = createServer(handler);
  await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
  t.after(() => new Promise<void>((done) => (server.closeAllConnections(), server.close(() => done()))));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

test("R13: a redirect is an answer, never followed: from bobr it is http_307, from a vendor vendor_error 307", async (t) => {
  let followed = 0;
  const elsewhere = await listen(t, (_, res) => (followed++, res.end(JSON.stringify(completion))));
  const redirect = await listen(t, (_, res) => res.writeHead(307, { Location: `${elsewhere}/v1/chat/completions` }).end());
  const proxy = await listen(t, (_, res) => res.writeHead(503, { "Content-Type": "text/plain" }).end("no gateway"));

  await assert.rejects(new Bobr({ url: redirect, key: "k" }).call(ask), isError("http_307", 307));

  const dir = await mkdtemp(join(tmpdir(), "bobr-sdk-test-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const configPath = join(dir, "bobr-config.json");
  const config = { ...resolved, vendors: { "fake-a": { adapter: "openai", base_url: `${redirect}/v1`, key_header: "api-key" } } };
  await writeFile(configPath, JSON.stringify({ "support.reply\u0000\u0000\u0000": { resolved: config, at: Date.now() } }), { mode: 0o600 });
  const client = new Bobr({ url: proxy, key: "k", vendorKeys: { "fake-a": "sk-a" }, configPath });
  await assert.rejects(client.call(ask), isError("vendor_error", 307));
  assert.equal(followed, 0, "the redirect was followed, with the key and the prompt");
});

// sseBody is a stream body that splits the text at the given byte offsets, one read per piece.
function sseBody(text: string, cuts: number[]): ReadableStream<Uint8Array> {
  const bytes = new TextEncoder().encode(text);
  const edges = [0, ...cuts, bytes.length];
  return new ReadableStream({
    start(c) {
      for (let i = 1; i < edges.length; i++) c.enqueue(bytes.slice(edges[i - 1], edges[i]));
      c.close();
    },
  });
}

const sseText = [
  ": a comment",
  "event: message",
  'data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"Hel"},"finish_reason":null}],"usage":null}\r',
  "",
  'data: {"choices":[{"index":0,"delta":{"content":"lo, wörld"},"finish_reason":null}]}',
  "",
  'data:{"choices":[{"index":0,"delta":{"content":"!"},"finish_reason":null}]}',
  "",
  'data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}',
  "",
  'data: {"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":5,"completion_tokens_details":{"reasoning_tokens":1}}}',
  "",
  "data: [DONE]",
  "",
  "",
].join("\n");

async function collect(gen: AsyncGenerator<StreamEvent>): Promise<StreamEvent[]> {
  const out: StreamEvent[] = [];
  for await (const ev of gen) out.push(ev);
  return out;
}

test("R3: a stream yields each text event, then the result with the usage and no cost", async () => {
  const cutInLine = sseText.indexOf("Hel") + 1;
  const cutInChar = new TextEncoder().encode(sseText.slice(0, sseText.indexOf("ö"))).length + 1; // between the two bytes of ö
  const r = rig({
    gateway: (url) => url.includes("/chat/") ? new Response(sseBody(sseText, [cutInLine, cutInChar]), {
      headers: { "Content-Type": "text/event-stream; charset=utf-8", "X-Bobr-Call-Id": "c4", "X-Bobr-Vendor": "fake-a", "X-Bobr-Model": "small-1", "X-Bobr-Variant": "default" },
    }) : undefined,
  });
  const events = await collect(r.client.stream(ask));
  assert.deepEqual(events.slice(0, 3), [{ text: "Hel" }, { text: "lo, wörld" }, { text: "!" }]);
  assert.equal(events.length, 4);
  assert.deepEqual(events[3].result, {
    text: "Hello, wörld!", finishReason: "stop", callId: "c4", vendor: "fake-a", model: "small-1", variant: "default",
    usage: { inputTokens: 12, cacheReadTokens: 0, cacheWriteTokens: 0, cacheWriteLongTokens: 0, reasoningTokens: 1, outputTokens: 4 },
    costUsd: null, fellBack: false, via: "gateway", traceId: "", payer: "", privacy: "",
    cache: { status: "off", reason: "", ageSeconds: 0 }, budget: null,
  });
  const sent = r.chats()[0];
  assert.equal(sent.headers.get("accept"), "text/event-stream");
  assert.equal(sent.body.stream, true);
  assert.deepEqual(sent.body.stream_options, { include_usage: true });
  assert.equal(r.resolves().length, 1, "a stream refreshes the config like a call");
});

test("R3: a stream that ends before [DONE] is stream_error, status 200", async () => {
  const cut = sseText.slice(0, sseText.indexOf("data: [DONE]"));
  const r = rig({
    gateway: (url) => url.includes("/chat/") ? new Response(sseBody(cut, []), { headers: { "Content-Type": "text/event-stream", "X-Bobr-Call-Id": "c5" } }) : undefined,
  });
  const got: StreamEvent[] = [];
  await assert.rejects(async () => {
    for await (const ev of r.client.stream(ask)) got.push(ev);
  }, isError("stream_error", 200, (e) => e.callId === "c5" && e.message === "the stream ended before data: [DONE]"));
  assert.equal(got.length, 3, "the text events before the break were delivered");
  assert.equal(r.resolves().length, 0);
});

test("R3: a stream whose connection breaks is stream_error, and the message names the transport error and its cause", async () => {
  const first = new TextEncoder().encode(sseText.slice(0, sseText.indexOf("data: [DONE]")));
  const broken = new TypeError("terminated", { cause: Object.assign(new Error("other side closed"), { name: "SocketError" }) });
  let sent = false;
  const body = new ReadableStream<Uint8Array>({
    pull(c) {
      if (sent) return c.error(broken);
      sent = true;
      c.enqueue(first);
    },
  });
  const r = rig({
    gateway: (url) => url.includes("/chat/") ? new Response(body, { headers: { "Content-Type": "text/event-stream", "X-Bobr-Call-Id": "c8" } }) : undefined,
  });
  const got: StreamEvent[] = [];
  await assert.rejects(async () => {
    for await (const ev of r.client.stream(ask)) got.push(ev);
  }, isError("stream_error", 200, (e) => e.callId === "c8" &&
    e.message === "the stream broke before data: [DONE]: TypeError: terminated (SocketError: other side closed)"));
  assert.equal(got.length, 3, "the text events before the break were delivered");
});

test("R3: a stream line over 16 MiB is stream_error, not a buffer that grows without end", async () => {
  const long = `data: ${"a".repeat(16 * 1024 * 1024)}\n\n`;
  const body = `${long}data: {"choices":[{"delta":{"content":"Hi"}}]}\n\ndata: [DONE]\n\n`;
  const pieces = Array.from({ length: Math.ceil(body.length / (1 << 20)) - 1 }, (_, i) => (i + 1) << 20); // one read per MiB
  const r = rig({
    gateway: (url) => url.includes("/chat/") ? new Response(sseBody(body, pieces), { headers: { "Content-Type": "text/event-stream", "X-Bobr-Call-Id": "c7" } }) : undefined,
  });
  await assert.rejects(collect(r.client.stream(ask)), isError("stream_error", 200, (e) => e.callId === "c7" && /16 MiB/.test(e.message)));
});

test("R3: an error chunk ends the stream with its code; a 200 that is not a stream is read as an error", async () => {
  const body = 'data: {"choices":[{"delta":{"content":"Hi"}}]}\n\ndata: {"error":{"message":"vendor broke","type":"server_error","code":"server_error"}}\n\n';
  let plain = false;
  const r = rig({
    gateway: (url) => !url.includes("/chat/") ? undefined
      : plain ? Response.json(completion, { headers: bobrHeaders })
      : new Response(sseBody(body, []), { headers: { "Content-Type": "text/event-stream", "X-Bobr-Call-Id": "c6" } }),
  });
  await assert.rejects(collect(r.client.stream(ask)), isError("server_error", 200, (e) => e.message === "vendor broke" && e.callId === "c6"));
  plain = true;
  await assert.rejects(collect(r.client.stream(ask)), isError("http_200", 200));
});

test("R8: a stream with the gateway down makes one direct call, not streamed, and yields its text as one event", async () => {
  const r = rig();
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const events = await collect(r.client.stream(ask));
  assert.deepEqual(events.map((e) => e.text), ["hi there", undefined]);
  assert.equal(events[1].result?.via, "direct");
  assert.equal(r.vendor().length, 1);
  assert.equal("stream" in r.vendor()[0].body, false);
  assert.equal("stream_options" in r.vendor()[0].body, false);
});

test("R8: the direct call uses the key header, the max tokens field, the registry's settings and the route vendor's price", async () => {
  const config = structuredClone(resolved) as any;
  config.settings = { temperature: 0.2, max_tokens: 0 };
  config.model.route[0].vendors[0] = { vendor: "fake-a", vendor_model: "", price: { input: 10, output: 10 } };
  config.vendors["fake-a"] = { adapter: "openai", base_url: "https://vendor.test/openai///", key_header: "api-key", max_tokens_field: "max_completion_tokens" };
  const r = rig({ config });
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const res = await r.client.call({ ...ask, temperature: 0.9, thinking: "max", maxTokens: 77 });
  const sent = r.vendor()[0];
  assert.equal(sent.url, "https://vendor.test/openai/chat/completions");
  assert.equal(sent.headers.get("api-key"), "sk-a");
  assert.equal(sent.headers.get("authorization"), null);
  assert.deepEqual(sent.body, { model: "small-1", messages: ask.messages, max_completion_tokens: 77, temperature: 0.2, reasoning_effort: "xhigh" });
  assert.equal(res.costUsd, 0.00017); // (10 + 2 + 5) * 10 / 1e6: the route vendor's price replaces the model's
});

test("R8: an adapter the SDK cannot call, and an unknown endpoint, are gateway_unreachable", async () => {
  const anthropic = structuredClone(resolved) as any;
  anthropic.vendors["fake-a"].adapter = "anthropic";
  const noEndpoint = structuredClone(resolved) as any;
  noEndpoint.vendors = {};
  for (const [config, why] of [[anthropic, /cannot call the anthropic adapter/], [noEndpoint, /no endpoint for vendor fake-a/]] as const) {
    const r = rig({ config });
    await r.client.resolve({ operation: "support.reply" });
    r.state.up = false;
    await assert.rejects(r.client.call(ask), isError("gateway_unreachable", 0, (e) => why.test(e.message) && /ECONNREFUSED/.test(e.message)));
    assert.equal(r.vendor().length, 0);
  }
});

test("R5, R8: a cached base_url that does not parse is gateway_unreachable: nothing is sent and no row is queued", async () => {
  const config = { ...resolved, vendors: { "fake-a": { adapter: "openai", base_url: "http://bad host/v1" } } };
  const r = rig({ config });
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  await assert.rejects(r.client.call(ask), isError("gateway_unreachable", 0, (e) => /vendor fake-a is not a valid http or https URL/.test(e.message)));
  assert.equal(r.seen.filter((s) => s.url.startsWith("http://bad host")).length, 0);
  assert.equal(await r.client.flush(), 0);
});

test("R8: a vendor key goes only over https or to a loopback address", async () => {
  const at = (base_url: string) => ({ ...resolved, vendors: { "fake-a": { adapter: "openai", base_url } } });
  for (const [base_url, origin] of [["http://vendor.test/v1", "http://vendor.test"], ["http://10.0.0.5/v1", "http://10.0.0.5"], ["http://[::2]/v1", "http://[::2]"]]) {
    const r = rig({ config: at(base_url) });
    await r.client.resolve({ operation: "support.reply" });
    r.state.up = false;
    await assert.rejects(r.client.call(ask), isError("gateway_unreachable", 0, (e) =>
      /only over https or to a loopback address/.test(e.message) && e.message.endsWith(`the endpoint of vendor fake-a is ${origin}`)));
    assert.equal(r.vendor().length, 0, base_url);
    assert.equal(r.seen.filter((s) => !s.url.startsWith("http://bobr.test")).length, 0, `${base_url}: the key went out`);
    r.state.up = true;
    assert.equal(await r.client.flush(), 0);
    assert.equal(r.posts().length, 0, `${base_url}: a row was queued`);
  }
  for (const base_url of ["https://vendor.test/v1", "http://localhost:9/v1", "http://127.0.0.2:9/v1", "http://[::1]:9/v1"]) {
    const plan = planDirect(at(base_url) as unknown as Resolved, { "fake-a": "sk-a" }, ask, "down");
    assert.equal(plan.endpoint.base_url, base_url);
    assert.equal(plan.vendor, "fake-a");
  }
  for (const [url, allowed] of [
    ["http://vendor.test/v1", false], ["http://10.0.0.5/v1", false], ["http://[::2]/v1", false],
    ["https://vendor.test/v1", true], ["http://localhost:9/v1", true], ["http://127.0.0.2:9/v1", true], ["http://[::1]:9/v1", true],
  ] as const) assert.equal(keyAllowed(url), allowed, url);
});

test("R7, R8: the cache key is the exact operation, tenant, entity and variant, not the unit", async () => {
  const r = rig();
  await r.client.resolve({ operation: "support.reply", tenant: "t1" });
  r.state.up = false;
  await assert.rejects(r.client.call({ ...ask, operation: "support.rep", tenant: "t1" }), isError("gateway_unreachable", 0));
  await assert.rejects(r.client.call({ ...ask, tenant: "t12" }), isError("gateway_unreachable", 0));
  await assert.rejects(r.client.call(ask), isError("gateway_unreachable", 0));
  await assert.rejects(r.client.call({ ...ask, tenant: "t1", variant: "cand" }), isError("gateway_unreachable", 0));
  assert.equal((await r.client.call({ ...ask, tenant: "t1", unit: "u9" })).via, "direct");
});

// echoVariant answers a resolve with the variant the query names, else default, as bobr does with fallback=true.
const echoVariant = (url: string) =>
  url.includes("/admin/v1/resolve") ? Response.json({ ...resolved, variant: new URL(url).searchParams.get("variant") ?? "default" }) : undefined;

test("R7: resolve asks for the named variant, else the stable one, and never sends a unit", async () => {
  const r = rig({ gateway: echoVariant });
  await r.client.call({ ...ask, unit: "u1" });
  await r.client.call({ ...ask, unit: "u1", variant: "cand" });
  await r.client.flush();
  assert.equal(r.resolves().length, 2, "a named variant has its own cache entry");
  const [stable, named] = r.resolves().map((s) => new URL(s.url).searchParams);
  assert.deepEqual(Object.fromEntries(stable), { operation: "support.reply", type: "chat", fallback: "true" });
  assert.deepEqual(Object.fromEntries(named), { operation: "support.reply", type: "chat", variant: "cand" });
  const [drawn, forced] = r.chats();
  assert.equal(drawn.headers.has("x-bobr-variant"), false);
  assert.equal(forced.headers.get("x-bobr-variant"), "cand");

  r.state.up = false;
  const cand = await r.client.call({ ...ask, unit: "u1", variant: "cand" });
  assert.deepEqual([cand.via, cand.variant], ["direct", "cand"]);
  const stableRun = await r.client.call({ ...ask, unit: "u1" });
  assert.deepEqual([stableRun.via, stableRun.variant], ["direct", "default"]);
  await assert.rejects(r.client.call({ ...ask, variant: "b" }), isError("gateway_unreachable", 0, (e) => /no config is cached/.test(e.message)));
  assert.equal(r.vendor().length, 2);
});

test("R8: a config that says no_direct_fallback is never called directly", async () => {
  const r = rig({ config: { ...resolved, no_direct_fallback: true } });
  assert.equal((await r.client.resolve({ operation: "support.reply" })).no_direct_fallback, true);
  r.state.up = false;
  const refused = isError("gateway_unreachable", 0, (e) => /says no_direct_fallback/.test(e.message));
  await assert.rejects(r.client.call(ask), refused);
  await assert.rejects(collect(r.client.stream(ask)), refused);
  assert.equal(r.vendor().length, 0);
  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  assert.equal(r.posts().length, 0, "no row was queued");
});

test("R8, R11: a vendor error is vendor_error with its status, and its row is queued as an error", async () => {
  const r = rig({ vendor: () => Response.json({ error: { message: "slow down" } }, { status: 429 }) });
  await r.client.resolve({ operation: "support.reply", tenant: "t1", entity: "e1" });
  r.state.up = false;
  await assert.rejects(r.client.call({ ...ask, tenant: "t1", entity: "e1", unit: "u1" }), isError("vendor_error", 429, (e) => /slow down/.test(e.message)));
  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  const row = r.posts()[0].body.calls[0];
  assert.equal(row.status, "error");
  assert.equal(row.error_kind, "rate_limit");
  assert.equal(row.http_status, 429);
  assert.equal(row.cost_usd, 0);
  assert.equal(row.cost_source, "none");
  assert.equal(row.finish_reason, undefined);
  assert.equal(row.unit_key, "u1");
  assert.equal(row.tenant, "t1");
});

test("R11: a direct call queues one ingest row with the call's id, usage and cost", async () => {
  const r = rig();
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const before = Date.now();
  const res = await r.client.call(ask);
  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  const row = r.posts()[0].body.calls[0];
  assert.equal(r.posts()[0].headers.get("authorization"), "Bearer k");
  assert.deepEqual({ ...row, started_at: undefined, latency_ms: undefined }, {
    id: res.callId, call_id: res.callId, attempt: 1, started_at: undefined, operation: "support.reply", group: "support", variant: "default",
    type: "chat", model: "small-1", model_version: 1, vendor: "fake-a", vendor_model: "small-1", status: "ok", finish_reason: "stop",
    usage: { input_tokens: 10, cache_read_tokens: 2, cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 5 },
    cost_usd: 0.000022, cost_source: "estimate", latency_ms: undefined, cache_status: "off", tenant: "", entity: "", unit_key: "",
    config_hash: "", external_id: res.callId, trusted: false, source: "ingest", trace_id: res.callId.replaceAll("-", ""),
  });
  assert.ok(Date.parse(row.started_at) >= before - 1 && row.started_at.endsWith("Z"));
  assert.equal(typeof row.latency_ms, "number");
});

test("R11: the direct row carries run, and trace_id from a valid traceparent or the call id", async () => {
  const r = rig();
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const tagged = await r.client.call({ ...ask, run: "r1", traceparent });
  const zeroTrace = await r.client.call({ ...ask, traceparent: "00-00000000000000000000000000000000-00f067aa0ba902b7-01" });
  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  const [a, b] = r.posts().flatMap((p) => p.body.calls);
  assert.equal(a.id, tagged.callId);
  assert.equal(a.run, "r1");
  assert.equal(a.trace_id, "4bf92f3577b34da6a3ce929d0e0e4736");
  assert.equal(b.id, zeroTrace.callId);
  assert.equal("run" in b, false);
  assert.equal(b.trace_id, zeroTrace.callId.replaceAll("-", ""));

  const callId = "0190a0b1-c2d3-7e4f-8a9b-0c1d2e3f4a5b";
  for (const [tp, want] of [
    [traceparent, "4bf92f3577b34da6a3ce929d0e0e4736"],
    [traceparent.toUpperCase(), "0190a0b1c2d37e4f8a9b0c1d2e3f4a5b"],
    [`01${traceparent.slice(2)}`, "0190a0b1c2d37e4f8a9b0c1d2e3f4a5b"],
    ["00-00000000000000000000000000000000-00f067aa0ba902b7-01", "0190a0b1c2d37e4f8a9b0c1d2e3f4a5b"],
    ["00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01", "0190a0b1c2d37e4f8a9b0c1d2e3f4a5b"],
    [traceparent.slice(0, 54), "0190a0b1c2d37e4f8a9b0c1d2e3f4a5b"],
    [undefined, "0190a0b1c2d37e4f8a9b0c1d2e3f4a5b"],
  ] as const) assert.equal(traceId(tp, callId), want, String(tp));
});

test("R11: a direct call naming a variant has variant_forced", async () => {
  const r = rig({ gateway: echoVariant });
  await r.client.resolve({ operation: "support.reply", variant: "cand" });
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const named = await r.client.call({ ...ask, variant: "cand" });
  const drawn = await r.client.call(ask);
  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  const [a, b] = r.posts().flatMap((p) => p.body.calls);
  assert.deepEqual([a.id, a.variant, a.variant_forced], [named.callId, "cand", true]);
  assert.deepEqual([b.id, b.variant], [drawn.callId, "default"]);
  assert.equal("variant_forced" in b, false);
});

test("R11: 1001 direct calls with the gateway down leave the newest 1000 rows queued", async () => {
  const r = rig();
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const ids: string[] = [];
  for (let i = 0; i < 1001; i++) ids.push((await r.client.call(ask)).callId);
  assert.equal(await r.client.flush(), 1000);
  const refused = r.posts().length; // the posts sent while the gateway was down
  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  const posted = r.posts().slice(refused).flatMap((p) => p.body.calls.map((c: any) => c.id));
  assert.deepEqual(posted, ids.slice(1), "the oldest row was dropped, the rest posted oldest first");
});

test("R11: after the gateway is back, a 250-row queue is posted in requests of 100, 100 and 50", async () => {
  const r = rig();
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  for (let i = 0; i < 250; i++) await r.client.call(ask);
  r.state.up = true;
  await r.client.call(ask); // a successful answer from bobr posts the queue
  assert.equal(await r.client.flush(), 0);
  assert.deepEqual(r.posts().map((p) => p.body.calls.length), [100, 100, 50]);
});

test("R11: a post that fails keeps the rows and never fails the call", async () => {
  let ingest = 404;
  const r = rig({ gateway: (url) => (url.includes("/v1/ledger/calls") ? Response.json({ inserted: 1, skipped: 0 }, { status: ingest }) : undefined) });
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  await r.client.call(ask);
  await r.client.call(ask);
  r.state.up = true;
  assert.equal((await r.client.call(ask)).via, "gateway");
  assert.equal(await r.client.flush(), 2);
  ingest = 200;
  assert.equal(await r.client.flush(), 0);
  assert.equal(await r.client.flush(), 0);
  assert.equal(r.posts().filter((p) => p.body.calls.length > 0).length, 3, "two refused posts, one accepted, none for an empty queue");
});

test("R11: a 400 whose message names calls[N] drops that row, and the rest are posted again", async () => {
  const batches: string[][] = [];
  let bad = "";
  const r = rig({
    gateway: (url, init) => {
      if (!url.includes("/v1/ledger/calls")) return undefined;
      const ids: string[] = JSON.parse(String(init.body)).calls.map((c: any) => c.id);
      batches.push(ids);
      const i = ids.indexOf(bad);
      return i < 0
        ? Response.json({ inserted: ids.length, skipped: 0 })
        : Response.json({ error: { code: "invalid", message: `calls[${i}]: unit_key is longer than 256 bytes` } }, { status: 400 });
    },
  });
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const ids: string[] = [];
  for (let i = 0; i < 3; i++) ids.push((await r.client.call(ask)).callId);
  bad = ids[1];
  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  assert.deepEqual(batches, [ids, [ids[0], ids[2]]], "only row 1 was dropped");
});

test("R11: any other 400 drops that request's rows; a 5xx or a 429 keeps them", async () => {
  let answer: (rows: number) => Response = () => Response.json({ error: { code: "x", message: "calls[0]: x" } }, { status: 500 });
  const sizes: number[] = [];
  const r = rig({
    gateway: (url, init) => {
      if (!url.includes("/v1/ledger/calls")) return undefined;
      const rows = JSON.parse(String(init.body)).calls.length;
      sizes.push(rows);
      return answer(rows);
    },
  });
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  for (let i = 0; i < 101; i++) await r.client.call(ask);
  r.state.up = true;
  assert.equal(await r.client.flush(), 101);
  answer = () => Response.json({ error: { code: "x", message: "calls[0]: x" } }, { status: 429 });
  assert.equal(await r.client.flush(), 101);

  sizes.length = 0;
  answer = (rows) =>
    sizes.length === 1
      ? Response.json({ error: { code: "invalid", message: "the body is not valid JSON" } }, { status: 400 })
      : Response.json({ inserted: rows, skipped: 0 });
  assert.equal(await r.client.flush(), 0);
  assert.deepEqual(sizes, [100, 1], "the first request's 100 rows were dropped, the last one posted");
});

test("R11: report gives rows an id, call_id and external_id in place and returns the counts", async () => {
  const r = rig({ gateway: (url) => (url.includes("/v1/ledger/calls") ? Response.json({ inserted: 1, skipped: 1 }) : undefined) });
  const rows: any[] = [{ operation: "support.import" }, { id: "i2", call_id: "c2", external_id: "x2" }];
  assert.deepEqual(await r.client.report(rows), { inserted: 1, skipped: 1 });
  assert.match(rows[0].id, /^[0-9a-f-]{36}$/);
  assert.equal(rows[0].call_id, rows[0].id);
  assert.equal(rows[0].external_id, rows[0].id);
  assert.deepEqual(r.posts()[0].body, { calls: [{ operation: "support.import", id: rows[0].id, call_id: rows[0].id, external_id: rows[0].id }, rows[1]] });
  r.state.up = false;
  await assert.rejects(r.client.report([]), isError("gateway_unreachable", 0));
});

test("R12: a resolve writes the config file with mode 0600, and a new client on it falls back with no resolve", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "bobr-sdk-test-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const configPath = join(dir, "bobr-config.json");
  const first = rig({ options: { configPath } });
  await first.client.resolve({ operation: "support.reply" });
  assert.equal((await stat(configPath)).mode & 0o777, 0o600);
  const file = JSON.parse(await readFile(configPath, "utf8"));
  assert.deepEqual(Object.keys(file), ["support.reply\u0000\u0000\u0000"]);
  assert.deepEqual(file["support.reply\u0000\u0000\u0000"].resolved, resolved);
  assert.equal(typeof file["support.reply\u0000\u0000\u0000"].at, "number");
  assert.deepEqual(await readdir(dir), ["bobr-config.json"], "no temporary file is left");

  const second = rig({ options: { configPath } });
  second.state.up = false;
  assert.equal((await second.client.call(ask)).via, "direct");
  assert.equal(second.resolves().length, 0);
});

test("R12: a config file key of an older form is dropped, not loaded and saved back forever", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "bobr-sdk-test-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const configPath = join(dir, "bobr-config.json");
  const keys = ["support.reply\u0000\u0000", "support.other\u0000\u0000\u0000", "support.other\u0000\u0000\u0000\u0000alt-1\u0000zdr"];
  await writeFile(configPath, JSON.stringify(Object.fromEntries(keys.map((k) => [k, { resolved, at: Date.now() }]))), { mode: 0o600 });
  const r = rig({ options: { configPath } });
  await r.client.resolve({ operation: "support.reply" }); // writes the file again
  const file = JSON.parse(await readFile(configPath, "utf8"));
  assert.deepEqual(Object.keys(file).sort(), [keys[1], keys[2], "support.reply\u0000\u0000\u0000"]);
});

test("R12: a config file that is not JSON, or in a folder that does not exist, is ignored", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "bobr-sdk-test-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const configPath = join(dir, "bobr-config.json");
  await writeFile(configPath, "not json", { mode: 0o600 });
  const r = rig({ options: { configPath } });
  r.state.up = false;
  await assert.rejects(r.client.call(ask), isError("gateway_unreachable", 0));

  const lost = rig({ options: { configPath: join(dir, "missing", "bobr-config.json") } });
  assert.equal((await lost.client.resolve({ operation: "support.reply" })).operation, "support.reply");
  assert.equal((await lost.client.call(ask)).via, "gateway");
});

test("R7, R12: the time-to-live counts from the stored time: an old config is resolved again after a call, a fresh one is not", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "bobr-sdk-test-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const configPath = join(dir, "bobr-config.json");
  for (const [at, resolves] of [[0, 1], [Date.now(), 0]] as const) {
    await writeFile(configPath, JSON.stringify({ "support.reply\u0000\u0000\u0000": { resolved, at } }), { mode: 0o600 });
    const r = rig({ options: { configPath } });
    assert.equal((await r.client.call(ask)).via, "gateway");
    await r.client.flush();
    assert.equal(r.resolves().length, resolves, `stored at ${at}`);
    if (at === 0) assert.ok(JSON.parse(await readFile(configPath, "utf8"))["support.reply\u0000\u0000\u0000"].at > 0, "the new resolve is stored with its time");
  }
});

test("R7: a failed resolve after a call never fails the call, and the old config still serves a fallback", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "bobr-sdk-test-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const configPath = join(dir, "bobr-config.json");
  await writeFile(configPath, JSON.stringify({ "support.reply\u0000\u0000\u0000": { resolved, at: 0 } }), { mode: 0o600 });
  const r = rig({
    options: { configPath },
    gateway: (url) => (url.includes("/admin/v1/resolve") ? Response.json({ error: { code: "internal", message: "m" } }, { status: 500 }) : undefined),
  });
  assert.equal((await r.client.call(ask)).via, "gateway");
  assert.equal(r.resolves().length, 1);
  r.state.up = false;
  assert.equal((await r.client.call(ask)).via, "direct");
});

test("R7: the refresh after a call runs in the background with the call's model, one per key, and flush waits for it", async () => {
  const slow = async (url: string) => {
    if (!url.includes("/admin/v1/resolve")) return undefined;
    await new Promise((ok) => setTimeout(ok, 500));
    return Response.json(resolved);
  };
  const r = rig({ gateway: slow });
  const start = performance.now();
  assert.equal((await r.client.call({ ...ask, model: "small-2" })).via, "gateway");
  const took = performance.now() - start;
  assert.ok(took < 300, `the call took ${took} ms: it waited for the refresh`);
  assert.equal((await r.client.call({ ...ask, model: "small-2" })).via, "gateway");
  assert.equal(await r.client.flush(), 0);
  assert.deepEqual(r.resolves().map((s) => s.url), ["http://bobr.test/admin/v1/resolve?operation=support.reply&type=chat&model=small-2&fallback=true"]);

  r.state.up = false; // after flush the config is cached
  assert.equal((await r.client.call(ask)).via, "direct");
  assert.equal(r.resolves().length, 1);
});

test("R7: a stream through the gateway refreshes in the background too", async () => {
  const r = rig({
    gateway: (url) => url.includes("/v1/chat/completions")
      ? new Response('data: {"choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n', { headers: { "Content-Type": "text/event-stream", ...bobrHeaders } })
      : undefined,
  });
  assert.equal((await collect(r.client.stream({ ...ask, model: "small-2" }))).at(-1)!.result!.via, "gateway");
  assert.equal(await r.client.flush(), 0);
  assert.equal(new URL(r.resolves()[0].url).searchParams.get("model"), "small-2");
  r.state.up = false;
  assert.equal((await r.client.call(ask)).via, "direct");
});

test("R7: the client's timeout bounds the whole refresh, its body read included: flush returns, and a later call resolves again", async (t) => {
  let resolves = 0;
  const url = await listen(t, (req, res) => {
    if (req.url!.startsWith("/admin/v1/resolve")) {
      resolves++;
      res.writeHead(200, { "Content-Type": "application/json" }).write("{"); // the headers, then a body that never ends
      return;
    }
    res.writeHead(200, { "Content-Type": "application/json", ...bobrHeaders }).end(JSON.stringify(completion));
  });
  const client = new Bobr({ url, key: "k", timeoutMs: 200 });
  assert.equal((await client.call(ask)).via, "gateway");
  const flushed = await Promise.race([client.flush().then(() => true), new Promise((ok) => setTimeout(ok, 2000, false))]);
  assert.ok(flushed, "flush still waits for the refresh after 2 s");
  assert.equal((await client.call(ask)).via, "gateway");
  await client.flush();
  assert.equal(resolves, 2, "the stalled refresh still blocks the next one for its key");
});

test("R7: the refresh takes no abort signal of the call's: aborting once the call returned still caches the config", async () => {
  const r = rig({
    gateway: async (url, init) => {
      if (!url.includes("/admin/v1/resolve")) return undefined;
      await new Promise((ok, no) => {
        const t = setTimeout(ok, 200);
        init.signal?.addEventListener("abort", () => (clearTimeout(t), no(init.signal!.reason)));
      });
      return Response.json(resolved);
    },
  });
  const ctl = new AbortController();
  assert.equal((await r.client.call({ ...ask, signal: ctl.signal })).via, "gateway");
  ctl.abort(); // the caller gives up once the call returned
  assert.equal(await r.client.flush(), 0);
  r.state.up = false;
  assert.equal((await r.client.call(ask)).via, "direct");
});

// queueFile is a config file path in a new folder, removed after the test, and its queue file.
async function queueFile(t: { after: (fn: () => Promise<void>) => void }) {
  const dir = await mkdtemp(join(tmpdir(), "bobr-sdk-test-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const configPath = join(dir, "bobr-config.json");
  return { dir, configPath, queuePath: `${configPath}.queue` };
}

test("R11, R12: with a config file, a direct call's row is in <config path>.queue, mode 0600, before the call returns", async (t) => {
  const { dir, configPath, queuePath } = await queueFile(t);
  const r = rig({ options: { configPath } });
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const { callId } = await r.client.call(ask);
  const rows = JSON.parse(await readFile(queuePath, "utf8"));
  assert.deepEqual(rows.map((row: any) => row.id), [callId]);
  assert.equal(rows[0].source, "ingest");
  assert.equal((await stat(queuePath)).mode & 0o777, 0o600);
  assert.ok(!JSON.stringify(rows).includes("sk-a"), "the queue file holds no key");

  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  assert.deepEqual(JSON.parse(await readFile(queuePath, "utf8")), [], "the posted row left the file");
  assert.deepEqual((await readdir(dir)).sort(), ["bobr-config.json", "bobr-config.json.queue"], "no temporary file is left");
});

test("R11, R12: of 20 direct calls at once, each one's row is in the queue file when it returns", async (t) => {
  const { configPath, queuePath } = await queueFile(t);
  const r = rig({ options: { configPath } });
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const ids = await Promise.all(Array.from({ length: 20 }, async () => {
    const { callId } = await r.client.call(ask);
    const rows = JSON.parse(readFileSync(queuePath, "utf8"));
    assert.ok(rows.some((row: any) => row.id === callId), `row ${callId} is not in the file`);
    return callId;
  }));
  assert.equal(new Set(ids).size, 20);
});

test("R11, R12: a client built on a queue file of two rows has them pending while bobr is down, and posts them when it is back", async (t) => {
  const { configPath, queuePath } = await queueFile(t);
  await writeFile(queuePath, JSON.stringify([{ id: "r1", source: "ingest" }, { id: "r2", source: "ingest" }]), { mode: 0o600 });
  const r = rig({ options: { configPath } });
  r.state.up = false;
  assert.equal(await r.client.flush(), 2);
  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  assert.deepEqual(r.posts().at(-1)!.body.calls.map((c: any) => c.id), ["r1", "r2"]);
  assert.deepEqual(JSON.parse(await readFile(queuePath, "utf8")), []);
});

test("R12: a queue file that is not a JSON array is ignored, and one of 1001 rows keeps the newest 1000", async (t) => {
  const { configPath, queuePath } = await queueFile(t);
  for (const bad of ["not json", '{"id": "r1"}', "null"]) {
    await writeFile(queuePath, bad, { mode: 0o600 });
    const r = rig({ options: { configPath } });
    r.state.up = false;
    assert.equal(await r.client.flush(), 0, bad);
  }
  await writeFile(queuePath, JSON.stringify(Array.from({ length: 1001 }, (_, i) => ({ id: `r${i}` }))), { mode: 0o600 });
  const r = rig({ options: { configPath } });
  assert.equal(await r.client.flush(), 0);
  const posted = r.posts().flatMap((p) => p.body.calls.map((c: any) => c.id));
  assert.equal(posted.length, 1000);
  assert.equal(posted[0], "r1", "the oldest row was dropped");
});

test("R12: off Windows, a config file or queue file that group or other users may use is ignored", { skip: process.platform === "win32" }, async (t) => {
  const { configPath, queuePath } = await queueFile(t);
  await writeFile(configPath, JSON.stringify({ "support.reply\u0000\u0000\u0000": { resolved, at: Date.now() } }), { mode: 0o600 });
  await writeFile(queuePath, JSON.stringify([{ id: "r1" }]), { mode: 0o600 });
  for (const [config, queue] of [[0o640, 0o600], [0o600, 0o602]]) {
    await chmod(configPath, config);
    await chmod(queuePath, queue);
    const r = rig({ options: { configPath } });
    r.state.up = false;
    assert.equal(await r.client.flush(), queue === 0o600 ? 1 : 0, `queue file mode ${queue.toString(8)}`);
    if (config === 0o600) assert.equal((await r.client.call(ask)).via, "direct");
    else await assert.rejects(r.client.call(ask), isError("gateway_unreachable", 0, (e) => /no config is cached/.test(e.message)));
  }
});

test("R14: values the SDK does not know are read as strings", async () => {
  const config = structuredClone(resolved) as any;
  config.experiment = "e1";
  config.model.route[0].vendors[0].lane = "flex";
  config.model.price.unit_kind = "page";
  config.vendors["fake-z"] = { adapter: "gemini", base_url: "https://vendor-z.test/v1" };
  const r = rig({ config });
  const got: any = await r.client.resolve({ operation: "support.reply" });
  assert.deepEqual(got, config);
  assert.equal(got.experiment, "e1");
  assert.equal(got.model.route[0].vendors[0].lane, "flex");
  assert.equal(got.model.price.unit_kind, "page");
  assert.equal(got.vendors["fake-z"].adapter, "gemini");
  r.state.up = false;
  const res = await r.client.call(ask);
  assert.equal(res.via, "direct");
  assert.equal(res.vendor, "fake-a");
  assert.equal(r.vendor().length, 1);

  const newKind = rig({
    gateway: (url) => url.includes("/chat/") ? Response.json({ error: { code: "some_new_kind", message: "new" } }, { status: 400, headers: { "X-Bobr-Call-Id": "c9" } }) : undefined,
  });
  await assert.rejects(newKind.client.call(ask), isError("some_new_kind", 400, (e) => e.message === "new" && e.callId === "c9"));
});

test("R10: usage splits cache reads, cache writes and reasoning out of the prompt and completion counts", async () => {
  const r = rig({
    gateway: (url) => url.includes("/chat/") ? Response.json({
      choices: [{ message: { content: "x" }, finish_reason: "stop" }],
      usage: { prompt_tokens: 100, completion_tokens: 20, prompt_tokens_details: { cached_tokens: 40, cache_write_tokens: 30 }, completion_tokens_details: { reasoning_tokens: 5 } },
    }, { headers: bobrHeaders }) : undefined,
  });
  assert.deepEqual((await r.client.call(ask)).usage, { inputTokens: 30, cacheReadTokens: 40, cacheWriteTokens: 30, cacheWriteLongTokens: 0, reasoningTokens: 5, outputTokens: 15 });
});

const zero = { inputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, cacheWriteLongTokens: 0, reasoningTokens: 0, outputTokens: 0 };

test("R9: reasoning with no reasoning price bills at the output price, rounded to 9 places", () => {
  assert.deepEqual(cost({ ...zero, inputTokens: 1, reasoningTokens: 10 }, { input: 1.23456, output: 2 }), { usd: 0.000021235, source: "price_table" });
});

test("R9: long cache writes with no cache_write_long price bill at cache_write, as an estimate", () => {
  assert.deepEqual(cost({ ...zero, cacheWriteLongTokens: 100 }, { input: 1, cache_write: 1.25, output: 2 }), { usd: 0.000125, source: "estimate" });
});

test("R9: a per_unit price is 0 estimate; no tokens or no price is 0 none", () => {
  assert.deepEqual(cost({ ...zero, inputTokens: 10 }, { per_unit: 0.006, unit_kind: "second" }), { usd: 0, source: "estimate" });
  assert.deepEqual(cost(zero, { input: 1 }), { usd: 0, source: "none" });
  assert.deepEqual(cost({ ...zero, inputTokens: 10 }, {}), { usd: 0, source: "none" });
  assert.deepEqual(cost({ ...zero, inputTokens: 10 }, undefined), { usd: 0, source: "none" });
  assert.deepEqual(cost({ ...zero, inputTokens: 10, outputTokens: 5 }, { output: 2 }), { usd: 0.00001, source: "estimate" });
});

test("R9: the shared cost cases of testdata/cost-cases.json", async (t) => {
  let text: string;
  try {
    text = await readFile(new URL("../../../../testdata/cost-cases.json", import.meta.url), "utf8");
  } catch (e) {
    if ((e as NodeJS.ErrnoException).code === "ENOENT") return t.skip("testdata/cost-cases.json does not exist yet");
    throw e;
  }
  const file = JSON.parse(text);
  let ran = 0;
  // The SDKs price chat only: unit, modality and counted cases are the gateway's.
  const skipKeys = ["audio_input_tokens", "image_input_tokens", "audio_output_tokens", "image_output_tokens", "units_counted"];
  for (const c of file.cases) {
    if (c.usage.units != null || c.usage.vendor_cost_usd != null || skipKeys.some((k) => c.usage[k] != null)) continue;
    const u = c.usage;
    const got = cost({
      inputTokens: u.input_tokens ?? 0, cacheReadTokens: u.cache_read_tokens ?? 0, cacheWriteTokens: u.cache_write_tokens ?? 0,
      cacheWriteLongTokens: u.cache_write_long_tokens ?? 0, reasoningTokens: u.reasoning_tokens ?? 0, outputTokens: u.output_tokens ?? 0,
    }, c.vendor_price ?? c.price);
    assert.ok(Math.abs(got.usd - c.cost_usd) <= file.tolerance_usd, `${c.name}: cost ${got.usd}, want ${c.cost_usd}`);
    assert.equal(got.source, c.cost_source, c.name);
    ran++;
  }
  t.diagnostic(`${ran} cost cases ran`);
});

test("uuidv7: the time in the first 48 bits, version 7, variant 10, and no two alike", () => {
  const id = uuidv7(0x0123456789ab);
  assert.match(id, /^01234567-89ab-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  const ids = new Set(Array.from({ length: 1000 }, () => uuidv7()));
  assert.equal(ids.size, 1000);
});

// R15: the trace context of the span active when a call starts. A context manager makes context.active() real, as
// an app's OpenTelemetry SDK does; without one the API's context is always empty.
otel.context.setGlobalContextManager(new AsyncLocalStorageContextManager().enable());

const spanTrace = "4bf92f3577b34da6a3ce929d0e0e4736";
const spanId = "00f067aa0ba902b7";

// inSpan runs fn with a span context active: the trace and span above, sampled, with trace state vendor1=abc.
function inSpan<T>(fn: () => T, sc: Partial<otel.SpanContext> = {}): T {
  const span: otel.SpanContext = { traceId: spanTrace, spanId, traceFlags: 1, traceState: otel.createTraceState("vendor1=abc"), ...sc };
  return otel.context.with(otel.trace.setSpanContext(otel.context.active(), span), fn);
}

test("R15: active span fills traceparent and tracestate", async () => {
  const r = rig();
  await inSpan(() => r.client.call(ask));
  const sent = r.chats()[0].headers;
  assert.equal(sent.get("traceparent"), `00-${spanTrace}-${spanId}-01`);
  assert.equal(sent.get("tracestate"), "vendor1=abc");
});

test("R15: caller traceparent wins over the active span", async () => {
  const r = rig();
  const own = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01";
  await inSpan(() => r.client.call({ ...ask, traceparent: own }));
  await inSpan(() => r.client.call({ ...ask, traceparent: own, tracestate: "mine=1" }));
  const [plain, withState] = r.chats();
  assert.equal(plain.headers.get("traceparent"), own);
  assert.equal(plain.headers.has("tracestate"), false);
  assert.equal(withState.headers.get("traceparent"), own);
  assert.equal(withState.headers.get("tracestate"), "mine=1");
});

test("R15: no active span sends no traceparent, and a caller's tracestate never goes alone", async () => {
  const r = rig();
  await r.client.call(ask);
  await r.client.call({ ...ask, tracestate: "mine=1" });
  await inSpan(() => r.client.call({ ...ask, tracestate: "mine=1" }), { traceState: undefined });
  const [none, alone, spanOwn] = r.chats();
  for (const s of [none, alone]) {
    assert.equal(s.headers.has("traceparent"), false);
    assert.equal(s.headers.has("tracestate"), false);
  }
  assert.equal(spanOwn.headers.get("traceparent"), `00-${spanTrace}-${spanId}-01`);
  assert.equal(spanOwn.headers.has("tracestate"), false, "the span's own trace state goes, not the caller's");
});

test("R15: invalid span context sends nothing", async () => {
  const r = rig();
  await inSpan(() => r.client.call(ask), { traceId: "00000000000000000000000000000000" });
  await inSpan(() => r.client.call(ask), { spanId: "0000000000000000" });
  for (const s of r.chats()) {
    assert.equal(s.headers.has("traceparent"), false);
    assert.equal(s.headers.has("tracestate"), false);
  }
});

test("R15: stream reads the span when it starts, and its result carries traceId", async () => {
  const r = rig({
    gateway: (url) => url.includes("/chat/") ? new Response(
      'data: {"choices":[{"delta":{"content":"hi"}}]}\n\ndata: [DONE]\n\n',
      { headers: { ...bobrHeaders, "Content-Type": "text/event-stream", "X-Bobr-Trace-Id": spanTrace } }) : undefined,
  });
  const events = r.client.stream(ask); // the body runs on the first next(), inside the span
  const got: StreamEvent[] = await inSpan(async () => {
    const out: StreamEvent[] = [];
    for await (const ev of events) out.push(ev);
    return out;
  }, { traceFlags: 0 });
  const sent = r.chats()[0].headers;
  assert.equal(sent.get("traceparent"), `00-${spanTrace}-${spanId}-00`);
  assert.equal(sent.get("tracestate"), "vendor1=abc");
  assert.equal(got.at(-1)?.result?.traceId, spanTrace);
});

test("R15: tracestate over 512 bytes, or not printable ASCII, is dropped and never throws", async () => {
  const r = rig();
  // The API's own trace state stops at 512 bytes; another implementation may not.
  const raw = (s: string): otel.TraceState => ({ set: () => raw(s), unset: () => raw(s), get: () => undefined, serialize: () => s });
  await inSpan(() => r.client.call(ask), { traceState: raw(`a=${"x".repeat(510)}`) }); // 512 bytes
  await inSpan(() => r.client.call(ask), { traceState: raw(`a=${"x".repeat(511)}`) }); // 513 bytes
  await inSpan(() => r.client.call(ask), { traceState: raw("a=\u00e9") });
  await inSpan(() => r.client.call(ask), { traceState: raw("a=1\nb=2") });
  const broken: otel.TraceState = { ...raw(""), serialize: () => { throw new Error("bad trace state"); } };
  await inSpan(() => r.client.call(ask), { traceState: broken }); // only the trace state is dropped
  const [fits, long, accented, newline, unreadable] = r.chats();
  assert.equal(fits.headers.get("tracestate"), `a=${"x".repeat(510)}`);
  for (const s of [long, accented, newline, unreadable]) {
    assert.equal(s.headers.get("traceparent"), `00-${spanTrace}-${spanId}-01`);
    assert.equal(s.headers.has("tracestate"), false);
  }
});

test("R15: the built import of @opentelemetry/api tells bundlers to leave it to run time", async () => {
  const built = await readFile(new URL("../src/trace.js", import.meta.url), "utf8");
  assert.match(built, /import\(\/\* webpackIgnore: true \*\/ \/\* @vite-ignore \*\/ "@opentelemetry\/api"\)/);
});

test("R15: result carries traceId", async () => {
  let traced = true;
  const r = rig({
    gateway: (url) => url.includes("/chat/")
      ? Response.json(completion, { headers: traced ? { ...bobrHeaders, "X-Bobr-Trace-Id": spanTrace } : bobrHeaders })
      : undefined,
  });
  assert.equal((await r.client.call(ask)).traceId, spanTrace);
  traced = false;
  assert.equal((await r.client.call(ask)).traceId, "");
});

test("R11, R15: a direct call in a span answers the row's trace id, with the span as parent and the session", async () => {
  const r = rig();
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const traced = await inSpan(() => r.client.call({ ...ask, session: "s1" }));
  const plain = await r.client.call(ask);
  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  const [a, b] = r.posts().flatMap((p) => p.body.calls);
  assert.equal(traced.traceId, spanTrace);
  assert.equal(a.trace_id, spanTrace);
  assert.equal(a.parent_span_id, spanId);
  assert.equal(a.session_id, "s1");
  assert.equal(plain.traceId, plain.callId.replaceAll("-", ""));
  assert.equal(b.trace_id, plain.traceId);
  assert.equal("parent_span_id" in b, false);
  assert.equal("session_id" in b, false);
});

test("R15: no OpenTelemetry API means no trace", async () => {
  let loads = 0;
  setOtelLoaderForTests(() => {
    loads++;
    return Promise.reject(new Error("Cannot find package '@opentelemetry/api'"));
  });
  try {
    const r = rig();
    await inSpan(() => r.client.call(ask));
    await inSpan(() => r.client.call(ask));
    for (const s of r.chats()) assert.equal(s.headers.has("traceparent"), false);
    assert.equal(loads, 1, "a failed import is cached, never retried");
  } finally {
    setOtelLoaderForTests(() => import("@opentelemetry/api"));
  }
});

test("cache: cacheControl joins no-cache, no-store and max-age in that order, and leaves out a max-age out of range", () => {
  assert.equal(cacheControl({ noCache: true, noStore: true, maxAgeSeconds: 60 }), "no-cache, no-store, max-age=60");
  assert.equal(cacheControl({ noStore: true }), "no-store");
  assert.equal(cacheControl({ maxAgeSeconds: 0 }), "max-age=0");
  assert.equal(cacheControl({ maxAgeSeconds: 31536000 }), "max-age=31536000");
  for (const maxAgeSeconds of [-1, 1.5, 31536001, NaN, Infinity]) assert.equal(cacheControl({ maxAgeSeconds }), "", String(maxAgeSeconds));
  assert.equal(cacheControl({ noCache: true, maxAgeSeconds: -1 }), "no-cache");
  assert.equal(cacheControl({ noCache: false, noStore: false }), "");
  assert.equal(cacheControl({}), "");
  assert.equal(cacheControl(undefined), "");
});

test("cache: a call or stream with a cache option sends X-Bobr-Cache-Control, and one with none or nothing set sends no such header", async () => {
  const r = rig({
    gateway: (url, init) => url.includes("/chat/") && JSON.parse(String(init.body)).stream
      ? new Response(sseText, { headers: { "Content-Type": "text/event-stream", "X-Bobr-Call-Id": "c6" } }) : undefined,
  });
  await r.client.call({ ...ask, cache: { noCache: true } });
  await r.client.call(ask);
  await r.client.call({ ...ask, cache: {} });
  await collect(r.client.stream({ ...ask, cache: { noStore: true, maxAgeSeconds: 30 } }));
  const [set, none, empty, stream] = r.chats();
  assert.equal(set.headers.get("x-bobr-cache-control"), "no-cache");
  assert.equal(none.headers.has("x-bobr-cache-control"), false);
  assert.equal(empty.headers.has("x-bobr-cache-control"), false);
  assert.equal(stream.headers.get("x-bobr-cache-control"), "no-store, max-age=30");
});

test("cache: the result reads X-Bobr-Cache, its reason and its age; absent is off, an age that is not digits is 0, a new status is kept", async () => {
  const off = { status: "off", reason: "", ageSeconds: 0 };
  const answer = (cache: Record<string, string>) => rig({
    gateway: (url) => url.includes("/chat/") ? Response.json(completion, { headers: { ...bobrHeaders, ...cache } }) : undefined,
  }).client.call(ask);
  assert.deepEqual((await answer({ "X-Bobr-Cache": "hit", "X-Bobr-Cache-Age": "3" })).cache, { status: "hit", reason: "", ageSeconds: 3 });
  assert.deepEqual((await answer({ "X-Bobr-Cache": "miss", "X-Bobr-Cache-Reason": "too_old" })).cache, { status: "miss", reason: "too_old", ageSeconds: 0 });
  assert.deepEqual((await answer({})).cache, off);
  assert.deepEqual((await answer({ "X-Bobr-Cache": " " })).cache, off);
  assert.deepEqual((await answer({ "X-Bobr-Cache": "hit", "X-Bobr-Cache-Age": "soon" })).cache, { status: "hit", reason: "", ageSeconds: 0 });
  assert.deepEqual((await answer({ "X-Bobr-Cache": "hit", "X-Bobr-Cache-Age": "-2" })).cache, { status: "hit", reason: "", ageSeconds: 0 });
  assert.deepEqual((await answer({ "X-Bobr-Cache": "someday" })).cache, { status: "someday", reason: "", ageSeconds: 0 });

  const streamed = rig({
    gateway: (url) => url.includes("/chat/") ? new Response(sseText, {
      headers: { "Content-Type": "text/event-stream", "X-Bobr-Call-Id": "c5", "X-Bobr-Cache": "hit", "X-Bobr-Cache-Age": "7" },
    }) : undefined,
  });
  const events = await collect(streamed.client.stream(ask));
  assert.deepEqual(events.at(-1)?.result?.cache, { status: "hit", reason: "", ageSeconds: 7 });
});

test("cache: a direct call's result is off, and it sends the vendor no cache header", async () => {
  const r = rig();
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const res = await r.client.call({ ...ask, cache: { noCache: true, maxAgeSeconds: 60 } });
  assert.equal(res.via, "direct");
  assert.deepEqual(res.cache, { status: "off", reason: "", ageSeconds: 0 });
  assert.equal(r.vendor().length, 1);
  assert.equal(r.vendor()[0].headers.has("x-bobr-cache-control"), false);
  const events = await collect(r.client.stream({ ...ask, cache: { noStore: true } }));
  assert.deepEqual(events.at(-1)?.result?.cache, { status: "off", reason: "", ageSeconds: 0 });
});

test("R18: evaluate sends snake_case with R2's headers, reads each answer field by its type, and resolves nothing", async () => {
  const seen: Seen[] = [];
  const answer = {
    id: "e1", extra_field: 1,
    verdicts: [{ item: "c1", answers: [
      { question: "b2b", kind: "boolean", boolean: true, probability: 0.9 },
      { question: "size", kind: "choice", choice: "small", confidence: "0.7", probabilities: { small: 0.7, mid: "x", large: 0.1 } },
      { question: "intent", kind: "rank", score: 1.2, level: "medium", abstained: true, reason: "thin" },
    ] }],
    usage: {
      input_tokens: 120, cache_read_tokens: 30, cache_write_tokens: 5, cache_write_long_tokens: 2, reasoning_tokens: 7.9, output_tokens: -3,
      units: 300, unit_kind: "vendor_unit",
    },
  };
  const client = new Bobr({ url: "http://bobr.test", key: "k", fetch: fakeFetch(seen, () => Response.json(answer, { headers: bobrHeaders })) });
  const r = await client.evaluate({
    operation: "lead.fit", model: "judge-1", tenant: "t1", traceparent: "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01",
    items: [{ id: "c1", parts: [{ type: "text", text: "a" }, { type: "image_url", imageUrl: "data:image/png;base64,AA==" }] }],
    questions: [{ id: "b2b", kind: "boolean", instructions: "B2B?" }], allowAbstain: true, context: "ctx",
  });
  assert.equal(seen.length, 1);
  assert.equal(seen[0].url, "http://bobr.test/v1/evaluations");
  assert.equal(seen[0].headers.get("x-bobr-operation"), "lead.fit");
  assert.equal(seen[0].headers.get("x-bobr-tenant"), "t1");
  assert.equal(seen[0].headers.get("traceparent"), "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01");
  assert.equal(seen[0].headers.get("content-type"), "application/json");
  assert.deepEqual(seen[0].body, {
    items: [{ id: "c1", parts: [{ type: "text", text: "a" }, { type: "image_url", image_url: "data:image/png;base64,AA==" }] }],
    questions: [{ id: "b2b", kind: "boolean", instructions: "B2B?" }], context: "ctx", allow_abstain: true, model: "judge-1",
  });
  assert.deepEqual(r, {
    callId: "c1", vendor: "fake-a", model: "small-1", variant: "default", costUsd: 0.00002, fellBack: false, via: "gateway", id: "e1",
    verdicts: [{ item: "c1", answers: [
      { question: "b2b", kind: "boolean", abstained: false, boolean: true, probability: 0.9 },
      { question: "size", kind: "choice", abstained: false, choice: "small", probabilities: { small: 0.7, large: 0.1 } },
      { question: "intent", kind: "rank", abstained: true, score: 1.2, level: "medium", reason: "thin" },
    ] }],
    // The token counts behind the cost of a judge that runs through a chat model, whole and never below 0.
    usage: {
      inputTokens: 120, cacheReadTokens: 30, cacheWriteTokens: 5, cacheWriteLongTokens: 2, reasoningTokens: 7, outputTokens: 0,
      units: 300, unitKind: "vendor_unit", unitsCounted: false,
    },
  });
  assert.equal(await client.flush(), 0);
  assert.equal(seen.length, 1); // no resolve and no post of the ledger queue
});

test("R18: ocr sends Mistral's document shape and reads the pages, with pages_processed 0 when absent", async () => {
  const seen: Seen[] = [];
  const answer = {
    pages: [{ index: 0, markdown: "# Page 1", images: [{ id: "img-0", image_base64: "data:image/png;base64,AA==" }, 3], dimensions: null }, { index: "1", markdown: 2 }],
    model: "m",
  };
  const client = new Bobr({ url: "http://bobr.test", key: "k", fetch: fakeFetch(seen, () => Response.json(answer, { headers: bobrHeaders })) });
  const r = await client.ocr({
    operation: "doc.read", pages: [0, 1], includeImageBase64: true,
    document: { type: "document_url", documentUrl: "https://example.com/a.pdf", documentName: "a.pdf" },
  });
  assert.equal(seen[0].url, "http://bobr.test/v1/ocr");
  assert.deepEqual(seen[0].body, {
    document: { type: "document_url", document_url: "https://example.com/a.pdf", document_name: "a.pdf" }, pages: [0, 1], include_image_base64: true,
  });
  assert.deepEqual(r.pages, [
    { index: 0, markdown: "# Page 1", images: [{ id: "img-0", image_base64: "data:image/png;base64,AA==" }] },
    { index: 0, markdown: "", images: [] },
  ]);
  assert.equal(r.pagesProcessed, 0);
  assert.equal(r.callId, "c1");
});

test("R18: with the gateway down, evaluate and ocr throw gateway_unreachable and call no vendor", async () => {
  for (const down of [() => { throw new TypeError("fetch failed"); }, () => new Response("gateway unavailable", { status: 503 })]) {
    const seen: Seen[] = [];
    let up = true;
    const client = new Bobr({
      url: "http://bobr.test", key: "k", vendorKeys: { "fake-a": "sk-a" },
      fetch: fakeFetch(seen, (url) => (url.startsWith("http://bobr.test") && !up ? down() : Response.json(resolved))),
    });
    for (const operation of ["lead.fit", "doc.read"]) await client.resolve({ operation }); // an openai vendor and its key, cached
    up = false;
    seen.length = 0;
    const calls = [
      () => client.evaluate({ operation: "lead.fit", items: [{ id: "c1", text: "a" }], questions: [{ id: "q", kind: "boolean", instructions: "?" }] }),
      () => client.ocr({ operation: "doc.read", document: { type: "image_url", imageUrl: "https://example.com/a.png" } }),
    ];
    for (const call of calls) {
      await assert.rejects(call(), (e: unknown) => e instanceof BobrError && e.code === "gateway_unreachable" && e.status === 0 && e.callId === "");
    }
    assert.equal(seen.length, 2);
    assert.ok(seen.every((s) => s.url.startsWith("http://bobr.test/v1/")));
    assert.equal(await client.flush(), 0);
  }
});

test("R18, R5: a 502 or 503 with a final code and no call id is bobr's own error, not gateway_unreachable", async () => {
  for (const [status, code] of [[502, "tenant_key_rejected"], [503, "privacy_unmet"]] as const) {
    const seen: Seen[] = [];
    const client = new Bobr({ url: "http://bobr.test", key: "k", fetch: fakeFetch(seen, () =>
      Response.json({ error: { code, message: `bobr said ${code}` } }, { status, headers: { "x-should-retry": "true" } })) });
    await assert.rejects(client.evaluate({ operation: "lead.fit", items: [{ id: "c1", text: "a" }], questions: [{ id: "q", kind: "boolean", instructions: "?" }] }),
      isError(code, status, (e) => !e.retryable && e.callId === ""));
    await assert.rejects(client.ocr({ operation: "doc.read", document: { type: "document_url", documentUrl: "https://example.com/a.pdf" } }),
      isError(code, status, (e) => !e.retryable));
    assert.equal(seen.length, 2);
  }
});

test("R18: a bobr error is read by R4, and an answer that is not a JSON object is bad_response", async () => {
  const err = new Bobr({ url: "http://bobr.test", key: "k", fetch: fakeFetch([], () =>
    Response.json({ error: { code: "not_found", message: "no operation" } }, { status: 404, headers: { "X-Bobr-Call-Id": "c9" } })) });
  await assert.rejects(err.ocr({ operation: "x", document: { type: "document_url", documentUrl: "https://example.com/a.pdf" } }),
    (e: unknown) => e instanceof BobrError && e.code === "not_found" && e.status === 404 && e.callId === "c9");
  const bad = new Bobr({ url: "http://bobr.test", key: "k", fetch: fakeFetch([], () => new Response("[1]", { headers: bobrHeaders })) });
  await assert.rejects(bad.evaluate({ operation: "x", items: [], questions: [] }),
    (e: unknown) => e instanceof BobrError && e.code === "bad_response" && e.status === 200 && e.callId === "c1");
});

test("R18: an OCR answer without a pages array is bad_response, as in the C# and Python SDKs", async () => {
  for (const answer of [{ usage_info: { pages_processed: 1 } }, { pages: { index: 0, markdown: "# Page 1" } }]) {
    const client = new Bobr({ url: "http://bobr.test", key: "k", fetch: fakeFetch([], () => Response.json(answer, { headers: bobrHeaders })) });
    await assert.rejects(client.ocr({ operation: "doc.read", document: { type: "document_url", documentUrl: "https://example.com/a.pdf" } }),
      (e: unknown) => e instanceof BobrError && e.code === "bad_response" && e.status === 200 && e.callId === "c1");
  }
});

const budgetExample = 'name="b1", bucket="tenant=t1", used=0.83, remaining=51.2, resets=1764547200, action=over';

test("R2: X-Bobr-Budget is read into budget, and a bad one is null", async (t) => {
  let header: string | undefined;
  const url = await listen(t, (_, res) => {
    res.writeHead(200, { "Content-Type": "application/json", ...bobrHeaders, ...(header === undefined ? {} : { "X-Bobr-Budget": header }) });
    res.end(JSON.stringify(completion));
  });
  const client = new Bobr({ url, key: "k" });
  const budgetOf = async (h: string | undefined) => {
    header = h;
    return (await client.call(ask)).budget;
  };
  assert.deepEqual(await budgetOf(budgetExample), { name: "b1", bucket: "tenant=t1", used: 0.83, remaining: 51.2, resets: 1764547200, action: "over" });
  assert.deepEqual(await budgetOf('name="soft-cap", used=1.0, remaining=0.0, action=over'), { name: "soft-cap", bucket: "", used: 1, remaining: 0, resets: null, action: "over" });
  assert.equal(await budgetOf('bucket="tenant=t1", used=0.5, remaining=1.0, action=over'), null); // no name
  assert.equal(await budgetOf("%%% not a dictionary"), null);
  assert.equal(await budgetOf(undefined), null);
  await client.flush(); // the refresh the first call started

  const streamed = rig({
    gateway: (u) => u.includes("/chat/") ? new Response(sseText, {
      headers: { "Content-Type": "text/event-stream", "X-Bobr-Call-Id": "c7", "X-Bobr-Budget": 'name="b2", used=1.2, remaining=0.0, action=over' },
    }) : undefined,
  });
  const events = await collect(streamed.client.stream(ask));
  assert.deepEqual(events.at(-1)?.result?.budget, { name: "b2", bucket: "", used: 1.2, remaining: 0, resets: null, action: "over" });

  const direct = rig();
  await direct.client.resolve({ operation: "support.reply" });
  direct.state.up = false;
  assert.equal((await direct.client.call(ask)).budget, null); // a direct call has no budget mark
});

test("R17: a budget header that does not parse is null; escapes, a quoted action and unknown keys are read", () => {
  const mark = (h: string) => parseBudgetHeader(h);
  assert.deepEqual(mark('name="a \\"b\\" \\\\ c, d", used=0, remaining=-1.5, resets=-1, action="switched", later=?1, x=:aGk=:'),
    { name: 'a "b" \\ c, d', bucket: "", used: 0, remaining: -1.5, resets: -1, action: "switched" });
  assert.deepEqual(mark('\tname="b1" ,used=1,remaining=2,action=some-new:value/1'),
    { name: "b1", bucket: "", used: 1, remaining: 2, resets: null, action: "some-new:value/1" });
  for (const bad of [
    "", " ", "garbage", 'name="b1"', // no used, remaining or action
    'used=1, remaining=2, action=over', 'name="", used=1, remaining=2, action=over', // no name, an empty one
    'name="b1", used=1, remaining=2', 'name="b1", used=1, remaining=2, action=""', // no action, an empty one
    'name=b1, used=1, remaining=2, action=over', 'name="b1", bucket=t1, used=1, remaining=2, action=over', // not strings
    'name="b1", used="1", remaining=2, action=over', 'name="b1", used=1, remaining=lots, action=over', // not numbers
    'name="b1", used=1e3, remaining=2, action=over', 'name="b1", used=.5, remaining=2, action=over',
    'name="b1", used=1, remaining=2, resets=1.5, action=over', 'name="b1", used=1, remaining=2, resets=1234567890123456, action=over',
    'name="b1", used=1, remaining=2, action=1over', 'name="b1, used=1, remaining=2, action=over', // a bad token, an open quote
    'name="b\\1", used=1, remaining=2, action=over', 'name="b1"x, used=1, remaining=2, action=over', // a bad escape, text after a string
    'name="b\u00e91", used=1, remaining=2, action=over', 'name="b1", used=1, remaining=2, action=over,', // not ASCII, an empty member
    'Name="b1", used=1, remaining=2, action=over', 'name = "b1", used=1, remaining=2, action=over', // not a key
    `name="b1", used=1${"0".repeat(400)}, remaining=2, action=over`, // not a finite number
  ]) {
    assert.equal(mark(bad), null, bad);
  }
  assert.equal(parseBudgetHeader(null), null);
});

test("R17: a key the SDK does not know is skipped whatever follows it; the six it knows stay strict", () => {
  const want = { name: "b1", bucket: "", used: 1, remaining: 2, resets: null, action: "over" };
  for (const h of [
    'name="b1", fresh, used=1, remaining=2, action=over', // a flag, with no =
    'name="b1", used=1, remaining=2, action=over, x=1;a=2, y;b="c, d"', // parameters
    'name="b1", x=(1 "a, b" c);p, used=1, remaining=2, action=over', // a list in parentheses
  ]) {
    assert.deepEqual(parseBudgetHeader(h), want, h);
  }
  for (const bad of [
    'name="b1", used=1, remaining=2, action', // a known key as a flag
    'name="b1";p=1, used=1, remaining=2, action=over', // parameters on a known key
    'name="b1", used=1;p, remaining=2, action=over',
    'name="b1", X=1, used=1, remaining=2, action=over', // not a key
  ]) {
    assert.equal(parseBudgetHeader(bad), null, bad);
  }
});

test("R17: checkBudgets sends operation, tenant and entity and returns the answer as sent; an error is R4's", async () => {
  const answer = {
    operation: "support.capped", tenant: "t 1", would_admit: false, switch_to: "small-0", later: { kept: true },
    budgets: [{ budget: "capped-hard", bucket: "tenant=t 1", metric: "calls", spent: 1, limit: 1, remaining: 0, hard: true, mode: "enforce", would_admit: false }],
  };
  let reply: () => Response = () => Response.json(answer);
  const r = rig({ gateway: (url) => (url.includes("/admin/v1/budget-check") ? reply() : undefined) });
  const checks = () => r.seen.filter((s) => s.url.startsWith("http://bobr.test/admin/v1/budget-check?"));

  // A queued row of a direct call stays queued: a check posts nothing.
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  await r.client.call(ask);
  r.state.up = true;
  const posts = r.posts().length;

  assert.deepEqual(await r.client.checkBudgets({ operation: "support.capped", tenant: "t 1", entity: "e&1" }), answer);
  const sent = new URL(checks()[0].url);
  assert.deepEqual([...sent.searchParams], [["operation", "support.capped"], ["tenant", "t 1"], ["entity", "e&1"]]);
  assert.equal(checks()[0].headers.get("authorization"), "Bearer k");
  assert.deepEqual(await r.client.checkBudgets({ operation: "support.reply" }), answer);
  assert.equal(new URL(checks()[1].url).search, "?operation=support.reply");

  reply = () => Response.json({ error: { code: "forbidden", message: "the key cannot check budgets" } }, { status: 403 });
  await assert.rejects(r.client.checkBudgets({ operation: "support.capped" }), isError("forbidden", 403, (e) => e.message === "the key cannot check budgets"));
  reply = () => Response.json(["not", "an", "object"]);
  await assert.rejects(r.client.checkBudgets({ operation: "support.capped" }), isError("bad_response", 200));
  reply = () => new Response("gateway unavailable", { status: 503 }); // a proxy: an error, never a fallback
  await assert.rejects(r.client.checkBudgets({ operation: "support.capped" }), isError("http_503", 503));
  r.state.up = false;
  await assert.rejects(r.client.checkBudgets({ operation: "support.capped" }), isError("gateway_unreachable", 0));

  assert.equal(checks().length, 6, "each check is sent once, the one bobr did not answer included");
  assert.equal(r.posts().length, posts, "a check posts no queued rows");
  assert.equal(r.vendor().length, 1, "only the direct call reached the vendor");
});

// outcomes answers POST /v1/outcomes with answer, and records the method of each request to it.
function outcomes(answer: () => Response) {
  const methods: string[] = [];
  const r = rig({
    gateway: (url, init) => {
      if (!url.endsWith("/v1/outcomes")) return undefined;
      methods.push(String(init.method));
      return answer();
    },
  });
  return { ...r, methods, sent: () => r.seen.filter((s) => s.url === "http://bobr.test/v1/outcomes") };
}

const unavailable = () =>
  Response.json({ error: { code: "unavailable", message: "bobr cannot store outcomes right now; try again" } }, { status: 503 });

test("outcome posts one outcome in snake_case", async () => {
  const r = outcomes(() => Response.json({ inserted: 1, duplicates: 0 }));
  const out = await r.client.outcome({ name: "reply", unit: "u0042", value: 0, at: new Date("2026-11-24T10:03:00Z"), externalId: "reply-8812" });
  assert.deepEqual(out, { inserted: 1, duplicates: 0 });
  assert.equal(r.seen.length, 1);
  assert.deepEqual(r.methods, ["POST"]);
  const [s] = r.sent();
  assert.equal(s.headers.get("authorization"), "Bearer k");
  assert.equal(s.headers.get("content-type"), "application/json");
  assert.deepEqual(s.body, { outcomes: [{ name: "reply", unit: "u0042", value: 0, at: "2026-11-24T10:03:00.000Z", external_id: "reply-8812" }] });
});

test("outcome leaves out empty fields", async () => {
  const r = outcomes(() => Response.json({ inserted: 1, duplicates: 0 }));
  await r.client.outcome({ name: "reply", callId: "c1", tenant: "" });
  assert.deepEqual(r.sent()[0].body, { outcomes: [{ name: "reply", call_id: "c1" }] });
});

test("outcome returns, never throws, when bobr is unreachable", async (t) => {
  const warn = t.mock.method(console, "warn", () => {});
  const r = outcomes(unavailable);
  r.state.up = false;
  const out = await r.client.outcome({ name: "reply", unit: "u0042", externalId: "reply-8812" });
  assert.equal(out.inserted, 0);
  assert.equal(out.duplicates, 0);
  assert.ok(out.error instanceof BobrError);
  assert.equal(out.error.code, "gateway_unreachable");
  assert.equal(out.error.status, 0);
  assert.equal(warn.mock.callCount(), 1);
  const line = warn.mock.calls[0].arguments.join(" ");
  assert.equal(line, "bobr: outcome not stored: gateway_unreachable (status 0)");
  assert.doesNotMatch(line, /u0042|reply/);
});

test("outcome returns bobr's error", async (t) => {
  const warn = t.mock.method(console, "warn", () => {});
  const r = outcomes(unavailable);
  const out = await r.client.outcome({ name: "reply", unit: "u0042" });
  assert.equal(out.inserted, 0);
  assert.equal(out.duplicates, 0);
  assert.ok(out.error instanceof BobrError);
  assert.equal(out.error.code, "unavailable");
  assert.equal(out.error.status, 503);
  assert.deepEqual(warn.mock.calls.map((c) => c.arguments.join(" ")), ["bobr: outcome not stored: unavailable (status 503)"]);
});

test("outcome sends once", async (t) => {
  t.mock.method(console, "warn", () => {});
  const r = outcomes(unavailable);
  await r.client.outcome({ name: "reply", unit: "u0042", externalId: "reply-8812" });
  assert.equal(r.seen.length, 1);
});

test("outcome returns a timeout as timeout, and any other failure as client_error", async (t) => {
  const warn = t.mock.method(console, "warn", () => {});
  const slow = rig({
    options: { timeoutMs: 50 },
    gateway: (_, init) => new Promise<Response>((_, reject) => init.signal!.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")))),
  });
  const late = await slow.client.outcome({ name: "reply", unit: "u0042" });
  assert.deepEqual([late.inserted, late.duplicates, late.error?.code, late.error?.status], [0, 0, "timeout", 0]);
  const broken = rig({ options: { key: "k\nx" } }); // a key fetch cannot send as a header
  const failed = await broken.client.outcome({ name: "reply", unit: "u0042" });
  assert.deepEqual([failed.inserted, failed.duplicates, failed.error?.code, failed.error?.status], [0, 0, "client_error", 0]);
  const r = outcomes(() => Response.json({ inserted: 1, duplicates: 0 }));
  const nan = await r.client.outcome({ name: "reply", unit: "u0042", value: NaN }); // JSON has no NaN
  assert.deepEqual([nan.inserted, nan.duplicates, nan.error?.code, nan.error?.status], [0, 0, "client_error", 0]);
  assert.equal(r.seen.length, 0);
  assert.deepEqual(warn.mock.calls.map((c) => c.arguments.join(" ")),
    ["bobr: outcome not stored: timeout (status 0)", "bobr: outcome not stored: client_error (status 0)", "bobr: outcome not stored: client_error (status 0)"]);
});

test("outcome reads a 200 {} as zero counts, and a 200 that is not a JSON object as bad_response", async (t) => {
  const warn = t.mock.method(console, "warn", () => {});
  const empty = await outcomes(() => Response.json({})).client.outcome({ name: "reply", unit: "u0042" });
  assert.deepEqual(empty, { inserted: 0, duplicates: 0 }, "no error: bobr answered, with no counts");
  for (const answer of [() => new Response("<html>not bobr</html>", { headers: { "content-type": "text/html" } }), () => Response.json([1, 2])]) {
    const out = await outcomes(answer).client.outcome({ name: "reply", unit: "u0042" });
    assert.deepEqual([out.inserted, out.duplicates, out.error?.code, out.error?.status], [0, 0, "bad_response", 200]);
  }
  assert.deepEqual(warn.mock.calls.map((c) => c.arguments.join(" ")),
    ["bobr: outcome not stored: bad_response (status 200)", "bobr: outcome not stored: bad_response (status 200)"]);
});

test("outcome and score log a code that is not one of bobr's as http_<status>", async (t) => {
  const warn = t.mock.method(console, "warn", () => {});
  const forged = () => Response.json({ error: { code: "x\nbobr: forged line", message: "no" } }, { status: 400 });
  const r = rig({ gateway: (url) => (url.endsWith("/v1/outcomes") || url.endsWith("/v1/scores") ? forged() : undefined) });
  const out = await r.client.outcome({ name: "reply", unit: "u0042" });
  const scored = await r.client.score("c", { name: "n", value: 1 });
  assert.equal(out.error?.code, "x\nbobr: forged line", "the error keeps the code as sent");
  assert.equal(!scored.ok && scored.error.code, "x\nbobr: forged line");
  assert.deepEqual(warn.mock.calls.map((c) => c.arguments.join(" ")),
    ["bobr: outcome not stored: http_400 (status 400)", "bobr: score failed: http_400 (400)"]);
});

test("score posts the body of R20", async () => {
  const stored = { id: "s1", call_id: "c", name: "n", value: 1, state: "scored", source: "feedback", external_id: "e", created_at: "2026-11-24T10:03:00Z", rubric: "later" };
  const r = rig({ gateway: (url) => (url.endsWith("/v1/scores") ? Response.json({ scores: [stored] }) : undefined) });
  const out = await r.client.score("c", { name: "n", value: 1, externalId: "e" });
  assert.deepEqual(out, { ok: true, score: stored }, "the score as bobr sent it, a field the SDK does not know included");
  assert.equal(r.seen.length, 1);
  const [s] = r.seen;
  assert.ok(s.url.endsWith("/v1/scores"));
  assert.equal(s.headers.get("content-type"), "application/json");
  assert.equal(s.headers.get("authorization"), "Bearer k");
  assert.deepEqual(s.body, { scores: [{ call_id: "c", name: "n", value: 1, external_id: "e" }] });
  assert.ok(!("comment" in s.body.scores[0]));
});

test("score resolves and never throws when bobr cannot be reached", async (t) => {
  const warn = t.mock.method(console, "warn", () => {});
  const r = rig();
  r.state.up = false;
  const out = await r.client.score("c", { name: "n", value: 0, comment: "private words" });
  assert.equal(out.ok, false);
  assert.ok(!out.ok && out.error instanceof BobrError);
  assert.equal(!out.ok && out.error.status, 0);
  assert.equal(!out.ok && out.error.code, "gateway_unreachable");
  assert.equal(r.seen.length, 1, "sent once");
  assert.equal(warn.mock.callCount(), 1);
  const line = warn.mock.calls[0].arguments.join(" ");
  assert.equal(line, "bobr: score failed: gateway_unreachable (0)");
  assert.doesNotMatch(line, /private words/);
});

test("score returns bobr's error, and a failure before sending as local", async (t) => {
  const warn = t.mock.method(console, "warn", () => {});
  const r = rig({ gateway: (url) => (url.endsWith("/v1/scores")
    ? Response.json({ error: { code: "invalid", message: "scores[0]: set value or choice" } }, { status: 400 }) : undefined) });
  const out = await r.client.score("c", { name: "n" });
  assert.deepEqual(!out.ok && [out.error.code, out.error.status, out.error.message], ["invalid", 400, "scores[0]: set value or choice"]);
  const broken = rig({ options: { key: "k\nx" } }); // a key fetch cannot send as a header
  const failed = await broken.client.score("c", { name: "n", value: 1, comment: "private words" });
  assert.deepEqual(!failed.ok && [failed.error.code, failed.error.status], ["local", 0]);
  assert.deepEqual(warn.mock.calls.map((c) => c.arguments.join(" ")), ["bobr: score failed: invalid (400)", "bobr: score failed: local (0)"]);
});

test("deleteScore withdraws by id or externalId, once, and never throws", async (t) => {
  const warn = t.mock.method(console, "warn", () => {});
  const methods: string[] = [];
  const r = rig({ gateway: (url, init) => {
    if (!url.includes("/v1/scores")) return undefined;
    methods.push(String(init.method));
    return url.endsWith("=gone") ? Response.json({ error: { code: "not_found", message: "no such score" } }, { status: 404 }) : new Response(null, { status: 204 });
  } });
  assert.deepEqual(await r.client.deleteScore("s 1"), { ok: true });
  assert.deepEqual(await r.client.deleteScore({ externalId: "fb 1&x" }), { ok: true });
  assert.deepEqual(r.seen.map((s) => s.url.slice(s.url.indexOf("/v1/"))), ["/v1/scores/s%201", "/v1/scores?external_id=fb+1%26x"]);
  assert.deepEqual(methods, ["DELETE", "DELETE"]);
  assert.equal(r.seen[0].headers.get("authorization"), "Bearer k");
  const gone = await r.client.deleteScore({ externalId: "gone" });
  assert.deepEqual(!gone.ok && [gone.error.code, gone.error.status], ["not_found", 404]);
  r.state.up = false;
  const down = await r.client.deleteScore("s1");
  assert.deepEqual(!down.ok && [down.error.code, down.error.status], ["gateway_unreachable", 0]);
  assert.deepEqual(warn.mock.calls.map((c) => c.arguments.join(" ")), ["bobr: score failed: not_found (404)", "bobr: score failed: gateway_unreachable (0)"]);
});

test("score refuses a value that is not finite before sending", async (t) => {
  t.mock.method(console, "warn", () => {});
  const r = rig({ gateway: (url) => (url.endsWith("/v1/scores") ? Response.json({ scores: [{ id: "s1" }] }) : undefined) });
  for (const value of [NaN, Infinity, -Infinity]) { // JSON has no NaN: it would go as null, and a choice beside it stored alone
    const out = await r.client.score("c", { name: "n", value, choice: "good" });
    assert.deepEqual(!out.ok && [out.error.code, out.error.status, out.error.message], ["local", 0, "value must be a finite number"], String(value));
  }
  assert.equal(r.seen.length, 0);
});
