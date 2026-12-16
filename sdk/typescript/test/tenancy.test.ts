// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Bobr, BobrError, type BobrOptions, type CallRequest, type StreamEvent } from "../src/index.js";

// Seen is one request the fake fetch got.
type Seen = { method: string; url: string; headers: Headers; body: any };
type Gateway = (url: string, init: RequestInit) => Response | undefined;

const resolved = {
  operation: "support.reply", group: "support", variant: "default", type: "chat", sensitive: false,
  settings: { model: "small-1", max_tokens: 512 },
  model_name: "small-1", model_version: 1,
  model: { types: ["chat"], price: { input: 1, output: 2 }, route: [{ vendors: [{ vendor: "fake-a", vendor_model: "small-1" }] }] },
  config_hash: "",
  vendors: { "fake-a": { adapter: "openai", base_url: "https://vendor.test/v1" } },
};

const completion = {
  choices: [{ message: { role: "assistant", content: "hi there" }, finish_reason: "stop" }],
  usage: { prompt_tokens: 12, completion_tokens: 5 },
};

const bobrHeaders = { "X-Bobr-Call-Id": "c1", "X-Bobr-Vendor": "fake-a", "X-Bobr-Model": "small-1", "X-Bobr-Variant": "default" };

// rig is a client on a fake fetch: bobr at http://bobr.test, the vendor at https://vendor.test. gateway may answer a
// request to bobr; when it answers undefined, the default goes out. state.up false refuses every request to bobr.
function rig(o: { gateway?: Gateway; options?: BobrOptions } = {}) {
  const seen: Seen[] = [];
  const state = { up: true };
  const client = new Bobr({
    url: "http://bobr.test", key: "k", vendorKeys: { "fake-a": "sk-a" }, ...o.options,
    fetch: (async (input: string | URL | Request, init: RequestInit = {}) => {
      const url = String(input);
      seen.push({ method: init.method ?? "GET", url, headers: new Headers(init.headers), body: init.body ? JSON.parse(String(init.body)) : undefined });
      if (!url.startsWith("http://bobr.test")) return Response.json(completion);
      if (!state.up) throw new TypeError("fetch failed");
      const res = o.gateway?.(url, init);
      if (res) return res;
      if (url.includes("/admin/v1/resolve")) return Response.json(resolved);
      if (url.includes("/v1/ledger/calls")) return Response.json({ inserted: 0, skipped: 0 });
      if (new Headers(init.headers).get("accept") === "text/event-stream") return sseAnswer(bobrHeaders);
      return Response.json(completion, { headers: bobrHeaders });
    }) as typeof fetch,
  });
  const to = (prefix: string) => seen.filter((s) => s.url.startsWith(prefix));
  return { client, seen, state, chats: () => to("http://bobr.test/v1/chat/completions"), vendor: () => to("https://vendor.test") };
}

const ask: CallRequest = { operation: "support.reply", messages: [{ role: "user", content: "hi" }] };

function isError(code: string, status: number, more: (e: BobrError) => boolean = () => true) {
  return (e: unknown) => {
    assert.ok(e instanceof BobrError, `not a BobrError: ${e}`);
    assert.equal(e.code, code, e.message);
    assert.equal(e.status, status);
    assert.ok(more(e), `unexpected error: ${JSON.stringify({ ...e, message: e.message })}`);
    return true;
  };
}

async function drain(events: AsyncGenerator<StreamEvent>): Promise<StreamEvent[]> {
  const out: StreamEvent[] = [];
  for await (const ev of events) out.push(ev);
  return out;
}

function sseAnswer(headers: Record<string, string>): Response {
  const body = 'data: {"choices":[{"delta":{"content":"hi"}}]}\n\ndata: [DONE]\n\n';
  return new Response(body, { headers: { "Content-Type": "text/event-stream", ...headers } });
}

test("sends pick and privacy headers", async () => {
  const r = rig();
  await r.client.call({ ...ask, pick: "alt-1", privacy: { zdr: true, noTraining: true, regions: ["eu", "us"] } });
  let sent = r.chats().at(-1)!;
  assert.equal(sent.headers.get("x-bobr-pick"), "alt-1");
  assert.equal(sent.headers.get("x-bobr-privacy"), "zdr, no-training, region=eu, region=us");

  await r.client.call({ ...ask, privacy: {} });
  sent = r.chats().at(-1)!;
  assert.equal(sent.headers.has("x-bobr-privacy"), false);
  assert.equal(sent.headers.has("x-bobr-pick"), false);

  await drain(r.client.stream({ ...ask, pick: "alt-1", privacy: { regions: ["eu-west-1"] } }));
  sent = r.chats().at(-1)!;
  assert.equal(sent.headers.get("x-bobr-pick"), "alt-1");
  assert.equal(sent.headers.get("x-bobr-privacy"), "region=eu-west-1");
});

test("refuses a bad region before sending", async () => {
  const r = rig();
  for (const region of ["eu,zdr", "EU", "-eu", "", "a".repeat(65), "region=eu", "eu\n"]) {
    await assert.rejects(r.client.call({ ...ask, privacy: { regions: [region] } }),
      isError("invalid", 0, (e) => e.message === `privacy region ${JSON.stringify(region)} must be lowercase letters, digits and dashes`));
  }
  await assert.rejects(drain(r.client.stream({ ...ask, privacy: { regions: ["eu,zdr"] } })), isError("invalid", 0));
  await assert.rejects(r.client.resolve({ operation: "support.reply", privacy: { regions: ["eu=1"] } }), isError("invalid", 0));
  assert.equal(r.seen.length, 0);
});

test("reads payer and privacy", async () => {
  let extra: Record<string, string> = { "X-Bobr-Payer": "tenant", "X-Bobr-Privacy": "zdr" };
  const r = rig({
    gateway: (url, init) => {
      if (!url.includes("/v1/chat/completions")) return undefined;
      const h = { ...bobrHeaders, ...extra };
      return new Headers(init.headers).get("accept") === "text/event-stream" ? sseAnswer(h) : Response.json(completion, { headers: h });
    },
  });
  const withThem = await r.client.call(ask);
  assert.equal(withThem.payer, "tenant");
  assert.equal(withThem.privacy, "zdr");

  extra = {};
  const without = await r.client.call(ask);
  assert.equal(without.payer, "");
  assert.equal(without.privacy, "");

  extra = { "X-Bobr-Privacy": "zdr, region=eu" }; // bobr sends no payer on a stream
  const events = await drain(r.client.stream(ask));
  const result = events.at(-1)!.result!;
  assert.equal(result.payer, "");
  assert.equal(result.privacy, "zdr, region=eu");
});

test("final codes are never retryable", async () => {
  let answer: () => Response = () => Response.json({});
  const r = rig({ gateway: (url) => (url.includes("/v1/chat/completions") ? answer() : undefined) });
  const refusal = (status: number, code: string, headers: Record<string, string> = {}) => () =>
    Response.json({ error: { code, message: `bobr said ${code}` } }, { status, headers: { "X-Bobr-Call-Id": "c9", "x-should-retry": "true", ...headers } });

  answer = refusal(502, "tenant_key_rejected", { "Retry-After": "3" });
  await assert.rejects(r.client.call(ask), isError("tenant_key_rejected", 502, (e) => !e.retryable && e.callId === "c9"));
  for (const code of ["privacy_unmet", "pick_not_allowed", "tenant_key_required"]) {
    answer = refusal(400, code);
    await assert.rejects(r.client.call(ask), isError(code, 400, (e) => !e.retryable));
    await assert.rejects(drain(r.client.stream(ask)), isError(code, 400, (e) => !e.retryable));
  }
  answer = refusal(429, "limited", { "Retry-After": "2" });
  await assert.rejects(r.client.call(ask), isError("limited", 429, (e) => e.retryable && e.retryAfterMs === 2000));
  assert.equal(r.chats().length, 8); // one request per call: never retried
  assert.equal(r.vendor().length, 0);
});

test("a final code without a call id is not a fallback", async () => {
  let answer: (() => Response) | undefined;
  const r = rig({ gateway: (url) => (url.includes("/v1/chat/completions") ? answer?.() : undefined) });
  await r.client.resolve({ operation: "support.reply" }); // a config the fallback could use

  answer = () => Response.json({ error: { code: "tenant_key_rejected", message: "the tenant's key was refused" } }, { status: 502 });
  await assert.rejects(r.client.call(ask), isError("tenant_key_rejected", 502, (e) => !e.retryable));
  await assert.rejects(drain(r.client.stream(ask)), isError("tenant_key_rejected", 502));
  answer = () => Response.json({ error: { code: "privacy_unmet", message: "no vendor meets it" } }, { status: 503 });
  await assert.rejects(r.client.call(ask), isError("privacy_unmet", 503));
  assert.equal(r.vendor().length, 0);
  assert.equal(await r.client.flush(), 0); // no direct call, no row

  // A proxy's 502 with a text body is still the gateway being down (R5).
  answer = () => new Response("bad gateway", { status: 502, headers: { "Content-Type": "text/plain" } });
  const res = await r.client.call(ask);
  assert.equal(res.via, "direct");
  assert.equal(res.payer, "");
  assert.equal(res.privacy, "");
  assert.equal(r.vendor().length, 1);
});

test("resolve query and cache key", async () => {
  const picked = { ...resolved, model_name: "alt-1", model: { ...resolved.model, route: [{ vendors: [{ vendor: "fake-a", vendor_model: "alt-1" }] }] } };
  const r = rig({ gateway: (url) => (url.includes("/admin/v1/resolve") && url.includes("pick=alt-1") ? Response.json(picked) : undefined) });
  await r.client.resolve({ operation: "support.reply", pick: "alt-1", privacy: { zdr: true } });
  const q = new URL(r.seen.at(-1)!.url).searchParams;
  assert.equal(q.get("pick"), "alt-1");
  assert.equal(q.get("privacy"), "zdr");
  assert.equal(q.get("fallback"), "true");

  r.state.up = false;
  const direct = await r.client.call({ ...ask, pick: "alt-1", privacy: { zdr: true } });
  assert.equal(direct.via, "direct");
  assert.equal(direct.model, "alt-1");
  assert.equal(r.vendor().at(-1)!.body.model, "alt-1");
  await assert.rejects(r.client.call({ ...ask, pick: "alt-1" }), isError("gateway_unreachable", 0, (e) => e.message.includes('pick "alt-1"')));
  await assert.rejects(r.client.call(ask), isError("gateway_unreachable", 0)); // nothing resolved without a pick
  assert.equal(r.vendor().length, 1);

  // A refresh after a call carries the call's pick and privacy.
  r.state.up = true;
  await r.client.call({ ...ask, pick: "alt-2", privacy: { noTraining: true, regions: ["eu"] } });
  await r.client.flush();
  const refresh = new URL(r.seen.filter((s) => s.url.includes("/admin/v1/resolve")).at(-1)!.url).searchParams;
  assert.equal(refresh.get("pick"), "alt-2");
  assert.equal(refresh.get("privacy"), "no-training, region=eu");
});

test("a config file of four-value keys still serves a call with no pick or privacy", async () => {
  const dir = await mkdtemp(join(tmpdir(), "bobr-tenancy-"));
  try {
    const configPath = join(dir, "bobr-config.json");
    await writeFile(configPath, JSON.stringify({ "support.reply\u0000\u0000\u0000": { resolved, at: Date.now() } }), { mode: 0o600 });
    const r = rig({ options: { configPath } });
    r.state.up = false;
    assert.equal((await r.client.call(ask)).via, "direct");
    await assert.rejects(r.client.call({ ...ask, privacy: { zdr: true } }), isError("gateway_unreachable", 0));
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("tenantKeys.set sends one request and keeps no key", async () => {
  const write = { tenant_key: { id: "tk_1", tenant: "acme corp/eu", vendor: "fake-a", hint: "st-1", verified: "ok", mode: "fallback" }, change: { id: 7 } };
  let answer = () => Response.json(write);
  const r = rig({ gateway: (url) => (url.includes("/admin/v1/tenants/") ? answer() : undefined) });
  const got = await r.client.tenantKeys.set("acme corp/eu", "fake-a",
    { key: "sk-test-1", reason: "onboarding", privacy: { zdr: "account", evidence: "test DPA" } });
  assert.deepEqual(got, write);
  assert.equal(r.seen.length, 1);
  const sent = r.seen[0];
  assert.equal(sent.method, "PUT");
  assert.equal(sent.url, "http://bobr.test/admin/v1/tenants/acme%20corp%2Feu/keys/fake-a");
  assert.deepEqual(sent.body, { key: "sk-test-1", privacy: { zdr: "account", evidence: "test DPA" } });
  assert.equal(sent.headers.get("x-bobr-reason"), "onboarding");
  assert.equal(sent.headers.get("authorization"), "Bearer k");
  assert.equal(sent.headers.get("content-type"), "application/json");

  for (const message of ["vendor fake-a refused this key (401)", "a proxy echoed sk-test-1 back"]) {
    answer = () => Response.json({ error: { code: "invalid", message } }, { status: 400 });
    await assert.rejects(r.client.tenantKeys.set("acme", "fake-a", { key: "sk-test-1", reason: "onboarding" }), (e: unknown) => {
      assert.ok(e instanceof BobrError);
      assert.equal(e.code, "invalid");
      assert.equal(e.status, 400);
      assert.ok(!e.message.includes("sk-test-1"), e.message);
      assert.ok(!JSON.stringify(e).includes("sk-test-1"));
      assert.ok(!String(e.stack).includes("sk-test-1"));
      return true;
    });
  }
  assert.equal(r.seen.length, 3); // one request per write: no resolve, no ledger post, no retry
  assert.ok(!JSON.stringify(r.client).includes("sk-test-1"));
});

test("setMode sends the mode", async () => {
  const write = { tenant_key: { id: "tk_1", tenant: "acme", vendor: "fake-a", hint: "st-1", verified: "ok", mode: "exclusive" }, change: null };
  const r = rig({ gateway: (url) => (url.includes("/admin/v1/tenants/") ? Response.json(write) : undefined) });
  const got = await r.client.tenantKeys.setMode("acme", "fake-a", "exclusive", { reason: "customer asked" });
  assert.deepEqual(got, write);
  assert.equal(got.change, null);
  let sent = r.seen.at(-1)!;
  assert.equal(sent.method, "PATCH");
  assert.equal(sent.url, "http://bobr.test/admin/v1/tenants/acme/keys/fake-a");
  assert.deepEqual(sent.body, { mode: "exclusive" });
  assert.equal(sent.headers.get("x-bobr-reason"), "customer asked");

  await assert.rejects(r.client.tenantKeys.setMode("acme", "fake-a", "required" as any, { reason: "r" }), isError("invalid", 0));
  assert.equal(r.seen.length, 1);

  await r.client.tenantKeys.set("acme", "fake-a", { key: "sk-test-2", mode: "exclusive", reason: "r" });
  assert.deepEqual(r.seen.at(-1)!.body, { key: "sk-test-2", mode: "exclusive" });
  await r.client.tenantKeys.set("acme", "fake-a", { key: "sk-test-3", verify: false, reason: "r" });
  sent = r.seen.at(-1)!;
  assert.deepEqual(sent.body, { key: "sk-test-3", verify: false });
  assert.equal("mode" in sent.body, false);
});

test("a write's note is optional", async () => {
  const r = rig({ gateway: () => Response.json({ tenant_key: {}, change: null }) });
  const blank = { reason: " " };
  await r.client.tenantKeys.set("acme", "fake-a", { key: "sk-test-1", ...blank });
  await r.client.tenantKeys.setMode("acme", "fake-a", "fallback", {});
  await r.client.tenantKeys.revoke("acme", "fake-a", blank);
  await r.client.picks.set({ operation: "support.pickable", tenant: "t2", model: "alt-1" });
  await r.client.picks.delete({ operation: "support.pickable", tenant: "t2", reason: "" });
  await r.client.tenantKeys.revoke("acme", "fake-a", { reason: "\n" });
  assert.equal(r.seen.length, 6);
  for (const s of r.seen) assert.equal(s.headers.has("x-bobr-reason"), false, `${s.method} ${s.url} sent a note`);

  await r.client.tenantKeys.setMode("acme", "fake-a", "fallback", { reason: " customer asked\n" });
  assert.equal(r.seen.at(-1)!.headers.get("x-bobr-reason"), "customer asked");

  await r.client.tenantKeys.revoke("acme", "fake-a", { reason: "offboarding", onBehalfOf: "TICKET-9", dryRun: true });
  const sent = r.seen.at(-1)!;
  assert.equal(sent.method, "DELETE");
  assert.equal(sent.url, "http://bobr.test/admin/v1/tenants/acme/keys/fake-a?dry_run=true");
  assert.equal(sent.headers.get("x-bobr-reason"), "offboarding");
  assert.equal(sent.headers.get("x-bobr-on-behalf-of"), "TICKET-9");
  assert.equal(sent.body, undefined);
  assert.equal(sent.headers.has("content-type"), false);
});

test("reason headers must be printable ASCII", async () => {
  const r = rig({ gateway: () => Response.json({ tenant_key: {}, change: null }) });
  for (const [header, opts] of [
    ["X-Bobr-Reason", { reason: "wünscht" }],
    ["X-Bobr-Reason", { reason: "a\r\nb" }],
    ["X-Bobr-Reason", { reason: "顧客" }],
    ["X-Bobr-On-Behalf-Of", { reason: "r", onBehalfOf: "Zoë" }],
  ] as const) {
    const printable = isError("invalid", 0, (e) => e.message === `${header} must be printable ASCII: it travels as a header`);
    await assert.rejects(r.client.tenantKeys.revoke("acme", "fake-a", opts), printable);
    await assert.rejects(r.client.picks.set({ group: "support", tenant: "t2", model: "alt-1", ...opts }), printable);
  }
  assert.equal(r.seen.length, 0);
});

// A tenant or vendor of "." or ".." is a dot segment: fetch drops it from the path, so ".." would reach another
// route (DELETE /admin/v1/tenants/../keys/<id> is DELETE /admin/v1/keys/<id>, an API key).
test("a tenant or vendor that is empty, . or .. is refused before sending", async () => {
  const r = rig({ gateway: () => Response.json({ tenant_key: {}, change: null, keys: [], next_cursor: "" }) });
  for (const name of ["", ".", ".."]) {
    const tenant = isError("invalid", 0, (e) => e.message === "tenant must not be empty, . or ..");
    const vendor = isError("invalid", 0, (e) => e.message === "vendor must not be empty, . or ..");
    await assert.rejects(r.client.tenantKeys.set(name, "fake-a", { key: "sk-test-1", reason: "r" }), tenant);
    await assert.rejects(r.client.tenantKeys.set("acme", name, { key: "sk-test-1", reason: "r" }), vendor);
    await assert.rejects(r.client.tenantKeys.setMode(name, "fake-a", "fallback", { reason: "r" }), tenant);
    await assert.rejects(r.client.tenantKeys.setMode("acme", name, "fallback", { reason: "r" }), vendor);
    await assert.rejects(r.client.tenantKeys.revoke(name, "fake-a", { reason: "r" }), tenant);
    await assert.rejects(r.client.tenantKeys.revoke("acme", name, { reason: "r" }), vendor);
    if (name !== "") await assert.rejects(r.client.tenantKeys.list(name), tenant); // no tenant lists the project's keys
  }
  assert.equal(r.seen.length, 0);
  // A dot inside a name is no dot segment.
  await r.client.tenantKeys.revoke("...", "fake.a", { reason: "r" });
  assert.equal(r.seen.at(-1)!.url, "http://bobr.test/admin/v1/tenants/.../keys/fake.a");
  await r.client.tenantKeys.list("a/..");
  assert.equal(r.seen.at(-1)!.url, "http://bobr.test/admin/v1/tenants/a%2F../keys");
});

test("lists", async () => {
  const r = rig({ gateway: (url) => Response.json(url.includes("/picks") ? { picks: [], next_cursor: "" } : { keys: [], next_cursor: "n2" }) });
  assert.deepEqual(await r.client.tenantKeys.list(), { keys: [], next_cursor: "n2" });
  assert.equal(r.seen.at(-1)!.url, "http://bobr.test/admin/v1/tenant-keys");
  await r.client.tenantKeys.list("acme", { vendor: "fake-a", limit: 10 });
  assert.equal(r.seen.at(-1)!.url, "http://bobr.test/admin/v1/tenants/acme/keys?vendor=fake-a&limit=10");
  await r.client.tenantKeys.list(undefined, { cursor: "n2" });
  assert.equal(r.seen.at(-1)!.url, "http://bobr.test/admin/v1/tenant-keys?cursor=n2");
  assert.deepEqual(await r.client.picks.list({ tenant: "t2" }), { picks: [], next_cursor: "" });
  assert.equal(r.seen.at(-1)!.url, "http://bobr.test/admin/v1/picks?tenant=t2");
  for (const s of r.seen) {
    assert.equal(s.method, "GET");
    assert.equal(s.headers.has("x-bobr-reason"), false);
  }
});

test("picks write", async () => {
  const r = rig({ gateway: () => Response.json({ pick: { operation: "support.pickable", tenant: "t2", model: "alt-1" }, change: { id: 1 } }) });
  const got = await r.client.picks.set({ operation: "support.pickable", tenant: "t2", model: "alt-1", reason: "r" });
  assert.deepEqual(got, { pick: { operation: "support.pickable", tenant: "t2", model: "alt-1" }, change: { id: 1 } });
  let sent = r.seen.at(-1)!;
  assert.equal(sent.method, "PUT");
  assert.equal(sent.url, "http://bobr.test/admin/v1/picks");
  assert.deepEqual(sent.body, { operation: "support.pickable", tenant: "t2", model: "alt-1" });
  assert.equal(sent.headers.get("x-bobr-reason"), "r");

  await r.client.picks.delete({ group: "support", entity: "e9", reason: "r" });
  sent = r.seen.at(-1)!;
  assert.equal(sent.method, "DELETE");
  assert.equal(sent.url, "http://bobr.test/admin/v1/picks?group=support&entity=e9");

  const before = r.seen.length;
  const exactlyOne = isError("invalid", 0, (e) => e.message === "set exactly one of operation and group");
  await assert.rejects(r.client.picks.set({ operation: "support.pickable", group: "support", tenant: "t2", model: "alt-1", reason: "r" }), exactlyOne);
  await assert.rejects(r.client.picks.set({ tenant: "t2", model: "alt-1", reason: "r" }), exactlyOne);
  await assert.rejects(r.client.picks.delete({ operation: "support.pickable", group: "support", tenant: "t2", reason: "r" }), exactlyOne);
  await assert.rejects(r.client.picks.delete({ tenant: "t2", reason: "r" }), exactlyOne);
  assert.equal(r.seen.length, before);
});

test("admin helpers never fall back", async () => {
  let down = false;
  const r = rig({ gateway: () => (down ? new Response("gateway unavailable", { status: 503, headers: { "Content-Type": "text/plain" } }) : undefined) });
  await r.client.resolve({ operation: "support.reply" }); // a config a call could fall back on
  down = true;
  const before = r.seen.length;
  await assert.rejects(r.client.tenantKeys.list(), isError("http_503", 503, (e) => !e.retryable));
  await assert.rejects(r.client.picks.set({ group: "support", tenant: "t2", model: "alt-1", reason: "r" }), isError("http_503", 503));
  assert.equal(r.seen.length, before + 2);
  assert.equal(r.vendor().length, 0);

  r.state.up = false;
  await assert.rejects(r.client.tenantKeys.revoke("acme", "fake-a", { reason: "r" }), isError("gateway_unreachable", 0));
  assert.equal(r.seen.length, before + 3);
  assert.equal(r.vendor().length, 0);
});
