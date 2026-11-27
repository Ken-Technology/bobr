// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt rules P1 to P8: the renderer, bobr.prompts with its caches and fallback, and prompts on a call.
import { test } from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { chmod, mkdtemp, readFile, readdir, rm, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Bobr, BobrError, Prompt, type BobrOptions, type Message, type ResolvedPrompt, type StreamEvent } from "../src/index.js";
import { fillMessages, jsonValue, renderPrompt, renderTemplate } from "../src/prompts.js";

type Seen = { url: string; headers: Headers; body: any };
type Handler = (url: URL, init: RequestInit) => Response | undefined | Promise<Response | undefined>;

const name = "support/reply-system";

function textPrompt(version = 1, more: Partial<ResolvedPrompt> = {}): ResolvedPrompt {
  return { name, version, label: "production", type: "text", text: `You answer for {{product}}, v${version}.`, variables: [{ name: "product" }], hash: `h${version}`, ...more };
}

// served answers a prompt as bobr does: with the ETag "<hash>", and 304 when If-None-Match holds it.
function served(p: ResolvedPrompt, init: RequestInit): Response {
  const etag = `"${p.hash}"`;
  if (new Headers(init.headers).get("if-none-match") === etag) return new Response(null, { status: 304, headers: { ETag: etag } });
  return Response.json(p, { headers: { ETag: etag } });
}

const config = {
  operation: "support.reply", group: "support", variant: "default", type: "chat", sensitive: false,
  settings: { model: "small-1" }, model_name: "small-1", model_version: 1,
  model: { types: ["chat"], price: { input: 1, output: 2 }, route: [{ vendors: [{ vendor: "fake-a", vendor_model: "small-1" }] }] },
  config_hash: "", vendors: { "fake-a": { adapter: "openai", base_url: "https://vendor.test/v1" } },
};

const completion = { choices: [{ message: { role: "assistant", content: "hi there" }, finish_reason: "stop" }], usage: { prompt_tokens: 12, completion_tokens: 5 } };
const bobrHeaders = { "X-Bobr-Call-Id": "c1", "X-Bobr-Vendor": "fake-a", "X-Bobr-Model": "small-1", "X-Bobr-Variant": "default" };
const sse = 'data: {"choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n';

// rig is a client on a fake fetch: bobr at http://bobr.test, which serves state.prompt for every prompt name, and
// the vendor anywhere else. bobr may answer a request first; undefined sends the default answer.
function rig(o: { options?: BobrOptions; bobr?: Handler; config?: object } = {}) {
  const seen: Seen[] = [];
  const state = { up: true, prompt: textPrompt(1) };
  const client = new Bobr({
    url: "http://bobr.test", key: "k", vendorKeys: { "fake-a": "sk-a" }, ...o.options,
    fetch: (async (input: string | URL | Request, init: RequestInit = {}) => {
      const url = new URL(String(input));
      seen.push({ url: String(input), headers: new Headers(init.headers), body: init.body ? JSON.parse(String(init.body)) : undefined });
      if (url.host !== "bobr.test") return Response.json(completion);
      if (!state.up) throw new TypeError("fetch failed", { cause: Object.assign(new Error("connect ECONNREFUSED"), { code: "ECONNREFUSED" }) });
      const res = await o.bobr?.(url, init);
      if (res) return res;
      if (url.pathname.startsWith("/v1/prompts/")) return served(state.prompt, init);
      if (url.pathname === "/admin/v1/resolve") return Response.json(o.config ?? config);
      if (url.pathname === "/v1/ledger/calls") return Response.json({ inserted: JSON.parse(String(init.body)).calls.length, skipped: 0 });
      if (JSON.parse(String(init.body)).stream) return new Response(sse, { headers: { "Content-Type": "text/event-stream", ...bobrHeaders } });
      return Response.json(completion, { headers: bobrHeaders });
    }) as typeof fetch,
  });
  const to = (path: string) => seen.filter((s) => new URL(s.url).host === "bobr.test" && new URL(s.url).pathname.startsWith(path));
  return {
    client, seen, state,
    gets: () => to("/v1/prompts/"),
    chats: () => to("/v1/chat/completions"),
    posts: () => to("/v1/ledger/calls"),
    vendor: () => seen.filter((s) => s.url.startsWith("https://vendor.test")),
  };
}

function isError(code: string, status: number, more: (e: BobrError) => boolean = () => true) {
  return (e: unknown) => {
    assert.ok(e instanceof BobrError, `not a BobrError: ${e}`);
    assert.equal(e.code, code);
    assert.equal(e.status, status);
    return more(e);
  };
}

async function collect(gen: AsyncGenerator<StreamEvent>): Promise<StreamEvent[]> {
  const out: StreamEvent[] = [];
  for await (const ev of gen) out.push(ev);
  return out;
}

test("render: every render.json vector gives its output or its error", async (t) => {
  const file = JSON.parse(await readFile(new URL("../../../../sdk/testcases/prompts/render.json", import.meta.url), "utf8"));
  assert.ok(file.cases.length > 0);
  for (const v of file.cases) {
    await t.test(v.name, () => {
      // As the runner does: no declared list means every variable the template uses, required.
      const declared = v.declared ?? [...new Set([...v.template.matchAll(/\{\{ *([A-Za-z0-9_]+) *\}\}/g)].map((m: RegExpMatchArray) => m[1]))].map((n) => ({ name: n }));
      const render = () => renderTemplate(v.template, declared, v.variables);
      if (v.output !== undefined) return assert.equal(render(), v.output);
      const message = v.error.code === "missing_variable"
        ? `missing variables: ${v.error.names.join(", ")}`
        : `variables ${v.error.names.join(", ")} must be strings, numbers or booleans`;
      assert.throws(render, isError("invalid", 0, (e) => e.message === message));
    });
  }
});

test("render: a value is never scanned again", () => {
  assert.equal(renderTemplate("{{ a }}{{b}}", [], { a: "{{b}}", b: "x" }), "{{b}}x");
});

test("render: numbers and booleans are written as JSON writes them, and other values are invalid", () => {
  const cases: [unknown, string][] = [[1, "1"], [1.0, "1"], [1.5, "1.5"], [1e21, "1e+21"], [1e-7, "1e-7"], [-0, "0"], [true, "true"], [false, "false"], ["{{x}}", "{{x}}"]];
  for (const [v, want] of cases) {
    assert.equal(jsonValue("v", v), want);
    assert.equal(renderTemplate("[{{v}}]", [], { v: v as string }), `[${want}]`);
  }
  for (const v of [null, {}, [], NaN, Infinity, { secret: "s3cret" }]) {
    const named = isError("invalid", 0, (e) => e.message === "variables plan must be strings, numbers or booleans" && !e.message.includes("s3cret"));
    assert.throws(() => jsonValue("plan", v), named);
    assert.throws(() => renderTemplate("{{plan}}", [], { plan: v as string }), named);
  }
  assert.throws(() => renderTemplate("", [], { b: null as unknown as string, a: [] as unknown as string }),
    isError("invalid", 0, (e) => e.message === "variables a, b must be strings, numbers or booleans"), "every bad value is named, sorted");
  assert.equal(renderTemplate("[{{v}}]", [{ name: "v", required: false }], { v: undefined as unknown as string }), "[]", "undefined is absent");
});

test("render: one error names every missing required variable; an optional one is its default or empty", () => {
  const declared = [{ name: "a" }, { name: "b", required: true }, { name: "c", required: false, default: "x" }, { name: "d", required: false }];
  const template = "{{a}}|{{b}}|{{c}}|{{d}}|{{e}}";
  assert.throws(() => renderTemplate(template, declared, { d: "TOPSECRET" }),
    isError("invalid", 0, (e) => e.message === "missing variables: a, b, e" && !e.message.includes("TOPSECRET")));
  assert.equal(renderTemplate(template, declared, { a: "1", b: "2", e: "5" }), "1|2|x||5");
  assert.equal(renderTemplate(template, declared, { a: "1", b: "2", c: "3", d: "4", e: "5" }), "1|2|3|4|5");
});

test("render: a chat prompt renders its messages and leaves out placeholders", async () => {
  const chat: ResolvedPrompt = {
    name: "support/triage", version: 2, type: "chat", hash: "c2", variables: [{ name: "product" }],
    messages: [{ role: "system", content: "Sort for {{product}}." }, { placeholder: "messages" }, { role: "assistant", content: "{{tone}}:" }],
  };
  assert.deepEqual(renderPrompt(chat, { product: "Widget", tone: "Category" }), [
    { role: "system", content: "Sort for Widget." }, { role: "assistant", content: "Category:" },
  ]);
  assert.throws(() => renderPrompt(chat, {}), isError("invalid", 0, (e) => e.message === "missing variables: product, tone"));
  assert.throws(() => renderPrompt({ ...chat, type: "audio" }, {}), isError("invalid", 0));

  const r = rig({ bobr: (url, init) => url.pathname.startsWith("/v1/prompts/") ? served(chat, init) : undefined });
  const p = await r.client.prompts.get("support/triage");
  assert.equal(p.type, "chat");
  assert.equal(p.text, "");
  assert.deepEqual(p.messages, chat.messages);
  assert.deepEqual(p.render({ product: "Widget", tone: "Category" }), renderPrompt(chat, { product: "Widget", tone: "Category" }));
  const t = new Prompt(textPrompt(1));
  assert.deepEqual(t.messages, []);
  assert.equal(t.render({ product: "Widget" }), "You answer for Widget, v1.");
});

test("get: a fresh copy is served with no request; a stale one is served at once while one refresh sends If-None-Match", async () => {
  const fresh = rig();
  const p = await fresh.client.prompts.get(name);
  assert.deepEqual([p.name, p.version, p.label, p.type, p.hash, p.isFallback], [name, 1, "production", "text", "h1", false]);
  assert.deepEqual(p.raw, textPrompt(1));
  await fresh.client.prompts.get(name);
  await fresh.client.flush();
  assert.equal(fresh.gets().length, 1, "a copy younger than the time-to-live sends nothing");
  assert.equal(fresh.gets()[0].headers.has("if-none-match"), false);
  assert.equal(fresh.gets()[0].headers.get("authorization"), "Bearer k");

  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  const stale = rig({
    options: { promptTtlMs: 0 },
    bobr: async (url, init) => {
      if (!new Headers(init.headers).has("if-none-match")) return undefined;
      await held; // the refresh answers only once the get has returned
      return undefined;
    },
  });
  await stale.client.prompts.get(name);
  const again = await stale.client.prompts.get(name);
  assert.equal(again.version, 1, "the stale copy is returned at once");
  assert.equal(stale.gets().length, 2);
  assert.equal(stale.gets()[1].headers.get("if-none-match"), '"h1"');
  let flushed = false;
  const flush = stale.client.flush().then(() => (flushed = true));
  await new Promise((resolve) => setTimeout(resolve, 20));
  assert.equal(flushed, false, "flush waits for the refresh");
  release();
  assert.equal(await flush, true);
});

test("get: a 304 keeps the copy, a 200 replaces it for the next get", async () => {
  const r = rig({ options: { promptTtlMs: 0 } });
  await r.client.prompts.get(name);
  assert.equal((await r.client.prompts.get(name)).version, 1); // its refresh answers 304
  await r.client.flush();
  r.state.prompt = textPrompt(2);
  assert.equal((await r.client.prompts.get(name)).version, 1, "the copy the 304 kept is served while the refresh runs");
  await r.client.flush();
  const p = await r.client.prompts.get(name);
  assert.equal(p.version, 2, "the 200 replaced the copy");
  assert.equal(p.text, "You answer for {{product}}, v2.");
  await r.client.flush();
  assert.deepEqual(r.gets().map((s) => s.headers.get("if-none-match")), [null, '"h1"', '"h1"', '"h2"']);

  // A 304 restarts the copy's time-to-live: the next get within it sends nothing.
  const ttl = rig({ options: { promptTtlMs: 50 } });
  await ttl.client.prompts.get(name);
  await new Promise((resolve) => setTimeout(resolve, 70));
  await ttl.client.prompts.get(name);
  await ttl.client.flush();
  await ttl.client.prompts.get(name);
  await ttl.client.flush();
  assert.equal(ttl.gets().length, 2);
});

test("get: one refresh per key; two keys refresh apart", async () => {
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  const r = rig({
    options: { promptTtlMs: 0 },
    bobr: async (url, init) => {
      const p = { ...textPrompt(1), name: decodeURIComponent(url.pathname.slice("/v1/prompts/".length)) };
      if (new Headers(init.headers).has("if-none-match")) await held;
      return url.pathname.startsWith("/v1/prompts/") ? served(p, init) : undefined;
    },
  });
  await r.client.prompts.get("support/a");
  await r.client.prompts.get("support/ab"); // a key matches only itself
  for (let i = 0; i < 3; i++) {
    await r.client.prompts.get("support/a");
    await r.client.prompts.get("support/ab");
  }
  const refreshes = (n: string) => r.gets().filter((s) => s.url.includes(encodeURIComponent(n) + "?") && s.headers.has("if-none-match")).length;
  assert.equal(refreshes("support/a"), 1);
  assert.equal(refreshes("support/ab"), 1);
  release();
  await r.client.flush();
  assert.equal(r.gets().length, 4);
});

test("get: a stale copy is served while bobr is down, and nothing throws", async () => {
  const r = rig({ options: { promptTtlMs: 0 } });
  await r.client.prompts.get(name);
  r.state.up = false;
  const p = await r.client.prompts.get(name);
  assert.deepEqual([p.version, p.isFallback], [1, false]);
  const q = await r.client.prompts.get(name, { fallback: "Default." });
  assert.deepEqual([q.version, q.isFallback, q.text], [1, false, "You answer for {{product}}, v1."]);
  assert.equal(await r.client.flush(), 0, "the failed refresh is ignored");
  assert.equal((await r.client.prompts.get(name)).version, 1);
});

test("get: a cold cache with bobr down gives the fallback with isFallback; without one it is gateway_unreachable; a 404 is an error even with a fallback", async () => {
  const r = rig();
  r.state.up = false;
  const p = await r.client.prompts.get(name, { fallback: "Hi {{customer_name}}, about {{product}} and {{customer_name}}." });
  assert.deepEqual([p.name, p.version, p.label, p.type, p.hash, p.isFallback, p.raw], [name, 0, "production", "text", "", true, undefined]);
  assert.deepEqual(p.messages, []);
  assert.deepEqual(p.variables, [{ name: "customer_name" }, { name: "product" }], "every variable it uses, each required");
  assert.throws(() => p.render({ customer_name: "Ana" }), isError("invalid", 0, (e) => e.message === "missing variables: product"));
  assert.equal(p.render({ customer_name: "Ana", product: "Widget" }), "Hi Ana, about Widget and Ana.");

  const chat = await r.client.prompts.get(name, { version: 4, fallback: [{ role: "system", content: "Be brief, {{name}}." }] });
  assert.deepEqual([chat.type, chat.text, chat.label, chat.version, chat.isFallback], ["chat", "", "", 0, true]);
  assert.deepEqual(chat.messages, [{ role: "system", content: "Be brief, {{name}}." }]);
  assert.deepEqual(chat.variables, [{ name: "name" }]);

  await assert.rejects(r.client.prompts.get(name), isError("gateway_unreachable", 0, (e) => e.message.includes("ECONNREFUSED") && e.message.includes(`${name}@production`)));
  r.state.up = true;
  assert.equal((await r.client.prompts.get(name)).isFallback, false, "a fallback is never cached");

  let answer: () => Response = () => new Response("gateway unavailable", { status: 503, headers: { "Content-Type": "text/plain" } });
  const proxy = rig({ bobr: () => answer() });
  assert.equal((await proxy.client.prompts.get(name, { fallback: "Default." })).isFallback, true, "a 503 with no X-Bobr-Call-Id is down");
  await assert.rejects(proxy.client.prompts.get(name), isError("gateway_unreachable", 0));
  answer = () => Response.json({ error: { code: "unavailable", message: "busy" } }, { status: 503, headers: { "X-Bobr-Call-Id": "c9" } });
  await assert.rejects(proxy.client.prompts.get(name, { fallback: "Default." }), isError("unavailable", 503), "bobr's own 503 is an error");
  answer = () => Response.json({ error: { code: "not_found", message: "prompt support/missing does not exist" } }, { status: 404 });
  await assert.rejects(proxy.client.prompts.get("support/missing", { fallback: "Default." }), isError("not_found", 404));
  answer = () => Response.json({ error: { code: "unauthorized", message: "bad key" } }, { status: 401 });
  await assert.rejects(proxy.client.prompts.get(name, { fallback: "Default." }), isError("unauthorized", 401));

  const slow = rig({
    options: { timeoutMs: 30 },
    bobr: (_url, init) => new Promise((_, reject) => init.signal!.addEventListener("abort", () => reject(init.signal!.reason))),
  });
  await assert.rejects(slow.client.prompts.get(name, { fallback: "Default." }), isError("timeout", 0), "a timeout is never down");
});

test("get: a fallback of null is no fallback: a cold cache with bobr down is gateway_unreachable", async () => {
  const r = rig();
  r.state.up = false;
  await assert.rejects(r.client.prompts.get(name, { fallback: null as unknown as string }), isError("gateway_unreachable", 0));
});

test("get: a returned prompt shares no array or object with the cache", async () => {
  const chat: ResolvedPrompt = {
    name, version: 4, label: "production", type: "chat", hash: "c4", variables: [{ name: "product", default: "Widget" }],
    messages: [{ role: "system", content: "Sort for {{product}}." }, { placeholder: "messages" }],
  };
  const r = rig({ bobr: (url, init) => (url.pathname.startsWith("/v1/prompts/") ? served(chat, init) : undefined) });
  const p = await r.client.prompts.get(name);
  p.messages[0].content = "Changed.";
  p.variables.push({ name: "extra" });
  p.variables[0].default = "Other";
  p.raw!.hash = "x";
  p.raw!.messages!.pop();
  const q = await r.client.prompts.get(name);
  assert.deepEqual(q.raw, chat, "the cached copy is as bobr sent it");
  assert.deepEqual([q.messages, q.variables, q.hash], [chat.messages, chat.variables, "c4"]);
  assert.equal(r.gets().length, 1, "both gets came from the cache");
});

test("get: the client's timeout bounds a whole refresh, its body included: flush returns and the copy is kept", async () => {
  let stalled = 0;
  const r = rig({
    options: { promptTtlMs: 0, timeoutMs: 100 },
    bobr: (url, init) => {
      if (!url.pathname.startsWith("/v1/prompts/") || !new Headers(init.headers).has("if-none-match")) return undefined;
      stalled++;
      // A 200 at once, then a body that never ends: only the refresh's own timeout stops the read.
      const body = new ReadableStream<Uint8Array>({
        start(c) {
          c.enqueue(new TextEncoder().encode('{"name":'));
          init.signal?.addEventListener("abort", () => c.error(init.signal!.reason));
        },
      });
      return new Response(body, { headers: { "Content-Type": "application/json" } });
    },
  });
  await r.client.prompts.get(name);
  assert.equal((await r.client.prompts.get(name)).version, 1);
  const started = Date.now();
  await r.client.flush();
  assert.ok(Date.now() - started < 5000, "flush waited on a stalled refresh");
  assert.equal(stalled, 1);
  assert.equal((await r.client.prompts.get(name)).version, 1, "the timed-out refresh kept the copy");
  await r.client.flush();
  assert.equal(stalled, 2, "the next get starts a new refresh");
});

test("get: no label asks for production and shares its cache entry; label and version together are invalid and send nothing", async () => {
  const r = rig();
  await r.client.prompts.get(name);
  const p = await r.client.prompts.get(name, { label: "production" });
  assert.equal(p.label, "production");
  assert.equal(r.gets().length, 1);
  assert.equal(r.gets()[0].url, "http://bobr.test/v1/prompts/support%2Freply-system?label=production");

  await assert.rejects(r.client.prompts.get(name, { label: "staging", version: 2 }), isError("invalid", 0));
  await assert.rejects(r.client.prompts.get(name, { version: 0 }), isError("invalid", 0));
  await assert.rejects(r.client.prompts.get(name, { version: 1.5 }), isError("invalid", 0));
  assert.equal(r.gets().length, 1, "nothing is sent");

  r.state.prompt = textPrompt(2, { label: undefined });
  const v = await r.client.prompts.get(name, { version: 2 });
  assert.deepEqual([v.version, v.label], [2, ""]);
  assert.equal(r.gets()[1].url, "http://bobr.test/v1/prompts/support%2Freply-system?version=2");
  await r.client.prompts.get(name, { label: "staging" });
  assert.equal(r.gets()[2].url, "http://bobr.test/v1/prompts/support%2Freply-system?label=staging");
  await r.client.prompts.get(name, { version: 2 });
  assert.equal(r.gets().length, 3, "a version has its own entry");
});

test("get: a disk copy survives a restart while bobr is down", async (t) => {
  const tmp = await mkdtemp(join(tmpdir(), "bobr-prompts-"));
  t.after(() => rm(tmp, { recursive: true, force: true }));
  const dir = join(tmp, "prompts"); // missing: the client makes it
  const file = join(dir, createHash("sha256").update(`${name}@production`).digest("hex") + ".json");
  const unix = process.platform !== "win32";

  const first = rig({ options: { cacheDir: dir } });
  await first.client.prompts.get(name);
  assert.deepEqual(await readdir(dir), [file.slice(dir.length + 1)]);
  const saved = JSON.parse(await readFile(file, "utf8"));
  assert.deepEqual(Object.keys(saved).sort(), ["etag", "fetched_at", "key", "prompt"]);
  assert.equal(saved.key, `${name}@production`);
  assert.equal(saved.etag, '"h1"');
  assert.match(saved.fetched_at, /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);
  assert.deepEqual(saved.prompt, textPrompt(1));
  if (unix) {
    assert.equal((await stat(file)).mode & 0o777, 0o600);
    assert.equal((await stat(dir)).mode & 0o777, 0o700);
  }

  // A new client on the folder, with every request refused: a fresh copy sends nothing.
  const restarted = rig({ options: { cacheDir: dir } });
  restarted.state.up = false;
  const p = await restarted.client.prompts.get(name);
  assert.deepEqual([p.version, p.isFallback, p.label, p.text], [1, false, "production", "You answer for {{product}}, v1."]);
  await restarted.client.flush();
  assert.equal(restarted.seen.length, 0);

  // A copy older than the time-to-live, or fetched in the future, is stale: served while one refresh runs.
  for (const fetchedAt of [new Date(Date.now() - 120_000), new Date(Date.now() + 3_600_000)]) {
    await writeFile(file, JSON.stringify({ ...saved, fetched_at: fetchedAt.toISOString() }), { mode: 0o600 });
    const old = rig({ options: { cacheDir: dir } });
    assert.equal((await old.client.prompts.get(name)).version, 1);
    await old.client.flush();
    assert.equal(old.gets().length, 1, `fetched_at ${fetchedAt.toISOString()} is stale`);
    assert.equal(old.gets()[0].headers.get("if-none-match"), '"h1"');
  }

  // A file that is not JSON, and one other users may read, are ignored.
  const bad = [async () => writeFile(file, "{not json", { mode: 0o600 })];
  if (unix) bad.push(async () => {
    await writeFile(file, JSON.stringify({ ...saved, fetched_at: new Date().toISOString() }), { mode: 0o600 });
    await chmod(file, 0o644);
  });
  for (const write of bad) {
    await write();
    const down = rig({ options: { cacheDir: dir } });
    down.state.up = false;
    await assert.rejects(down.client.prompts.get(name), isError("gateway_unreachable", 0));
  }

  // A failed write never fails a get.
  const blocked = join(tmp, "file");
  await writeFile(blocked, "");
  const nowhere = rig({ options: { cacheDir: join(blocked, "prompts") } });
  assert.equal((await nowhere.client.prompts.get(name)).version, 1);
});

test("preload: one request fills every prompt at its label", async () => {
  const tone: ResolvedPrompt = { name: "support/tone", version: 3, label: "production", type: "text", text: "Be brief.", variables: [], hash: "t3" };
  let list: () => Response = () => Response.json({ label: "production", prompts: [textPrompt(1), tone] }, { headers: { ETag: '"set1"' } });
  const r = rig({ options: { promptTtlMs: 0 }, bobr: (url) => (url.pathname === "/v1/prompts" ? list() : undefined) });
  assert.equal(await r.client.prompts.preload(), 2);
  const sent = r.seen.filter((s) => new URL(s.url).pathname === "/v1/prompts");
  assert.deepEqual(sent.map((s) => s.url), ["http://bobr.test/v1/prompts?label=production"]);

  assert.equal(r.gets().length, 0);
  r.state.up = false;
  assert.equal((await r.client.prompts.get("support/tone")).version, 3);
  assert.equal((await r.client.prompts.get(name)).text, "You answer for {{product}}, v1.");
  await r.client.flush(); // the refreshes fail while bobr is down
  r.state.up = true;
  await r.client.prompts.get("support/tone");
  await r.client.flush();
  const tones = r.gets().filter((s) => s.url.includes("support%2Ftone?"));
  const tag = `"${createHash("sha256").update("3 t3").digest("hex").slice(0, 16)}"`; // 16 hex of SHA-256 of "<version> <hash>"
  assert.equal(tones.at(-1)!.headers.get("if-none-match"), tag, "a preloaded copy revalidates with the ETag bobr sends for it alone");

  const staging = rig({ bobr: (url) => (url.pathname === "/v1/prompts" ? list() : undefined) });
  list = () => Response.json({ label: "staging", prompts: [{ ...tone, label: "staging" }] });
  assert.equal(await staging.client.prompts.preload({ label: "staging" }), 1);
  staging.state.up = false;
  assert.equal((await staging.client.prompts.get("support/tone", { label: "staging" })).label, "staging");
  await assert.rejects(staging.client.prompts.get("support/tone"), isError("gateway_unreachable", 0), "stored under its label only");

  for (const [answer, check] of [
    [() => new Response("gateway unavailable", { status: 503 }), isError("http_503", 503)],
    [() => Response.json({ prompts: [tone, { name: "x" }] }), isError("bad_response", 200)],
  ] as const) {
    list = answer;
    const failed = rig({ bobr: (url) => (url.pathname === "/v1/prompts" ? list() : undefined) });
    await assert.rejects(failed.client.prompts.preload(), check);
    failed.state.up = false;
    await assert.rejects(failed.client.prompts.get("support/tone"), isError("gateway_unreachable", 0), "a failed preload stores nothing");
  }
  const none = rig();
  none.state.up = false;
  await assert.rejects(none.client.prompts.preload(), isError("gateway_unreachable", 0));
});

test("call: variables go in the body as bobr_variables, and prompt sends X-Bobr-Prompt", async () => {
  const r = rig();
  const fetched = await r.client.prompts.get(name);
  const messages: Message[] = [{ role: "user", content: "Hi" }];
  await r.client.call({ operation: "support.reply", messages, variables: { customer_name: "Ana", seats: 3, trial: true } });
  await r.client.call({ operation: "support.reply", messages, prompt: fetched });
  r.state.up = false;
  const fallback = await r.client.prompts.get("support/other", { fallback: "Default." });
  r.state.up = true;
  await r.client.call({ operation: "support.reply", messages, prompt: fallback });
  await collect(r.client.stream({ operation: "support.reply", messages, variables: { customer_name: "Ana" }, prompt: fetched }));

  const [vars, withPrompt, withFallback, stream] = r.chats();
  assert.deepEqual(vars.body, { messages, bobr_variables: { customer_name: "Ana", seats: 3, trial: true } });
  assert.equal(vars.headers.has("x-bobr-prompt"), false);
  assert.equal(withPrompt.headers.get("x-bobr-prompt"), `${name}@1`);
  assert.deepEqual(withPrompt.body, { messages }, "nothing else changes");
  assert.equal(withFallback.headers.has("x-bobr-prompt"), false, "a fallback sends no header");
  assert.equal(stream.headers.get("x-bobr-prompt"), `${name}@1`);
  assert.deepEqual(stream.body.bobr_variables, { customer_name: "Ana" });
  assert.equal(stream.body.stream, true);
});

// boundConfig is the resolved config of an operation that binds prompt.
function boundConfig(prompt: ResolvedPrompt) {
  return { ...config, prompt };
}

test("direct: a bound text prompt becomes the first system message, and bobr_variables never reach the vendor", async () => {
  const greeting: ResolvedPrompt = { name: "support/greeting", version: 3, label: "production", type: "text", text: "Hello {{customer_name}}.", variables: [{ name: "customer_name" }], hash: "g3" };
  const r = rig({ config: boundConfig(greeting) });
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const messages: Message[] = [{ role: "system", content: "Be polite." }, { role: "user", content: "Hi" }];
  const res = await r.client.call({ operation: "support.reply", messages, variables: { customer_name: "Ana" } });
  assert.equal(res.via, "direct");
  const events = await collect(r.client.stream({ operation: "support.reply", messages, variables: { customer_name: "Bo" } }));
  assert.equal(events.at(-1)!.result!.via, "direct");

  const [call, stream] = r.vendor();
  assert.deepEqual(call.body.messages, [{ role: "system", content: "Hello Ana." }, ...messages]);
  assert.equal("bobr_variables" in call.body, false);
  assert.deepEqual(stream.body.messages, [{ role: "system", content: "Hello Bo." }, ...messages]);
  assert.equal("bobr_variables" in stream.body, false);

  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  const rows = r.posts().flatMap((s) => s.body.calls);
  assert.equal(rows.length, 2);
  for (const row of rows) assert.deepEqual([row.prompt_name, row.prompt_version, row.source], ["support/greeting", 3, "ingest"]);
});

test("direct: a bound chat prompt puts the caller's messages at its messages placeholder", async () => {
  const route: ResolvedPrompt = {
    name: "support/route", version: 2, label: "production", type: "chat", variables: [{ name: "product" }], hash: "r2",
    messages: [
      { role: "user", content: "Route this ticket." }, { placeholder: "notes" }, { placeholder: "messages" },
      { role: "system", content: "Answer in one word for {{product}}." }, { role: "assistant", content: "Team:" },
    ],
  };
  const r = rig({ config: boundConfig(route) });
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const caller = [
    { role: "system", content: "Be polite." }, { role: "developer", content: "Use the team list." },
    { role: "user", content: "My card was charged twice." }, { role: "system", content: "Late note." },
  ] as Message[];
  await r.client.call({ operation: "support.reply", messages: caller, variables: { product: "Widget" } });
  assert.deepEqual(r.vendor()[0].body.messages, [
    { role: "system", content: "Answer in one word for Widget." }, caller[0], caller[1],
    { role: "user", content: "Route this ticket." }, caller[2], caller[3], { role: "assistant", content: "Team:" },
  ]);
  r.state.up = true;
  await r.client.flush();
  assert.deepEqual([r.posts()[0].body.calls[0].prompt_name, r.posts()[0].body.calls[0].prompt_version], ["support/route", 2]);

  // With no messages placeholder, the caller's messages come after the prompt's.
  const plain: ResolvedPrompt = { ...route, messages: [{ role: "system", content: "S" }, { role: "assistant", content: "A" }] };
  assert.deepEqual(fillMessages(plain, { product: "Widget" }, [{ role: "user", content: "U" }]), [
    { role: "system", content: "S" }, { role: "assistant", content: "A" }, { role: "user", content: "U" },
  ]);
});

test("direct: a missing variable is invalid before anything is sent, and queues no row", async () => {
  const greeting: ResolvedPrompt = { name: "support/greeting", version: 3, type: "text", text: "Hello {{customer_name}} on {{plan}}.", variables: [{ name: "customer_name" }, { name: "plan" }], hash: "g3" };
  const r = rig({ config: boundConfig(greeting) });
  await r.client.resolve({ operation: "support.reply" });
  r.state.up = false;
  const ask = { operation: "support.reply", messages: [{ role: "user" as const, content: "Hi" }] };
  await assert.rejects(r.client.call({ ...ask, variables: { customer_name: "Ana" } }), isError("invalid", 0, (e) => e.message === "missing variables: plan"));
  await assert.rejects(collect(r.client.stream(ask)), isError("invalid", 0, (e) => e.message === "missing variables: customer_name, plan"));
  await assert.rejects(r.client.call({ ...ask, variables: { customer_name: "Ana", plan: { tier: 1 } as unknown as string } }), isError("invalid", 0));
  assert.equal(r.vendor().length, 0, "the vendor saw no request");
  assert.equal(await r.client.flush(), 0, "no row is queued");
});

test("direct: a fetched prompt names its version on the direct row; a fallback prompt names none", async () => {
  const r = rig();
  await r.client.resolve({ operation: "support.reply" });
  const fetched = await r.client.prompts.get(name);
  r.state.up = false;
  const fallback = await r.client.prompts.get("support/other", { fallback: "Default." });
  const messages: Message[] = [{ role: "user", content: "Hi" }];
  assert.equal((await r.client.call({ operation: "support.reply", messages, prompt: fetched })).via, "direct");
  await r.client.call({ operation: "support.reply", messages, prompt: fallback });
  await r.client.call({ operation: "support.reply", messages });
  r.state.up = true;
  assert.equal(await r.client.flush(), 0);
  const rows = r.posts().flatMap((s) => s.body.calls);
  assert.deepEqual(rows.map((row) => [row.prompt_name, row.prompt_version]), [[name, 1], [undefined, undefined], [undefined, undefined]]);
});

test("direct: a binding the cached config holds no prompt for is not_found: nothing is sent and no row is queued", async () => {
  for (const [binding, ref] of [
    [{ name, version: 2 }, `${name}@v2`],
    [{ name, label: "staging" }, `${name}@staging`],
    [{ name }, `${name}@production`],
  ] as const) {
    const r = rig({ config: { ...config, settings: { ...config.settings, prompt: binding } } });
    await r.client.resolve({ operation: "support.reply" });
    r.state.up = false;
    const ask = { operation: "support.reply", messages: [{ role: "user" as const, content: "Hi" }], variables: { product: "Widget" } };
    await assert.rejects(r.client.call(ask), isError("not_found", 0, (e) => e.message.includes(`binds prompt ${ref}, which bobr could not serve`)));
    await assert.rejects(collect(r.client.stream(ask)), isError("not_found", 0));
    assert.equal(r.vendor().length, 0, "the vendor saw no request");
    r.state.up = true;
    assert.equal(await r.client.flush(), 0);
    assert.equal(r.posts().length, 0, "no row is queued");
  }
});
