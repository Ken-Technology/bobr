// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Prompts: the template language every bobr SDK shares, and bobr.prompts with its memory cache, background
// refresh, disk copy and fallback (rules P1 to P8 of sdk/testcases/README.md). Values are never logged, never
// put in an error message and never scanned for template syntax.
import { createHash } from "node:crypto";
import { readdirSync } from "node:fs";
import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import { BobrError, NoAnswer } from "./errors.js";
import { errorFrom, isObject, readJson } from "./openai.js";
import type { GetPromptOptions, Message, PreloadOptions, PromptMessage, PromptVariable, ResolvedPrompt, Variables } from "./types.js";

// variablePattern is a variable of core.ScanTemplate: "{{", spaces (U+0020 only), a name, spaces, "}}". A "{" where
// none starts is plain text, so "{{{name}}}" is "{" and a variable. An include never matches: bobr expands it.
const variablePattern = /\{\{ *([A-Za-z0-9_]+) *\}\}/g;

// valueText is a value as the template inserts it (rule 4): a string as it is, a boolean as true or false, a
// finite number as JSON writes it (-0 as 0); undefined for any other value.
function valueText(v: unknown): string | undefined {
  if (typeof v === "string") return v;
  if (typeof v === "boolean") return String(v);
  if (typeof v === "number" && Number.isFinite(v)) return JSON.stringify(v);
  return undefined;
}

// badValues is the refusal for values that are not strings, numbers or booleans, in task 04's words: the names
// sorted, never a value.
function badValues(names: string[]): BobrError {
  return new BobrError("invalid", `variables ${names.sort().join(", ")} must be strings, numbers or booleans`, 0);
}

// jsonValue is one variable's value as text (rule 4). An object, an array, null, NaN or an infinity is invalid.
export function jsonValue(name: string, value: unknown): string {
  const s = valueText(value);
  if (s === undefined) throw badValues([name]);
  return s;
}

// filler checks values against the declared variables and the templates (P6), and returns the function that fills
// one template. A value given as undefined is absent. Every bad value is one error; then every missing variable is
// one error, the declared ones in their order, then the undeclared ones in order of first use.
function filler(declared: PromptVariable[], templates: string[], values: Variables = {}): (template: string) => string {
  const given = new Map<string, string>();
  const bad: string[] = [];
  for (const [name, v] of Object.entries(values ?? {})) {
    if (v === undefined) continue;
    const s = valueText(v);
    if (s === undefined) bad.push(name);
    else given.set(name, s);
  }
  if (bad.length > 0) throw badValues(bad);

  const fallbacks = new Map<string, string>(); // what a variable that is not given becomes
  const missing = new Set<string>();
  for (const v of declared) {
    if (!isObject(v) || typeof v.name !== "string" || fallbacks.has(v.name)) continue;
    const def = typeof v.default === "string" ? v.default : "";
    fallbacks.set(v.name, def);
    if (!given.has(v.name) && def === "" && v.required !== false) missing.add(v.name);
  }
  for (const t of templates) {
    for (const m of t.matchAll(variablePattern)) if (!given.has(m[1]) && !fallbacks.has(m[1])) missing.add(m[1]);
  }
  if (missing.size > 0) throw new BobrError("invalid", `missing variables: ${[...missing].join(", ")}`, 0);
  // One pass with a function as the replacement: an inserted value is never scanned again.
  return (template) => template.replace(variablePattern, (_, name: string) => given.get(name) ?? fallbacks.get(name) ?? "");
}

// renderTemplate renders one template with the declared variables and the values (P6).
export function renderTemplate(template: string, declared: PromptVariable[], values: Variables): string {
  return filler(declared, [template], values)(template);
}

// templates is what a prompt renders: a text prompt's text, or the content of each chat message that is not a
// placeholder. Another type is invalid.
function templates(p: ResolvedPrompt): string[] {
  if (p.type === "text") return [typeof p.text === "string" ? p.text : ""];
  if (p.type === "chat") return chatEntries(p).filter((m) => !m.placeholder).map((m) => m.content ?? "");
  throw new BobrError("invalid", `prompt ${p.name} has unknown type ${JSON.stringify(p.type)}`, 0);
}

function chatEntries(p: ResolvedPrompt): PromptMessage[] {
  return Array.isArray(p.messages) ? p.messages.filter(isObject) : [];
}

function declaredOf(p: ResolvedPrompt): PromptVariable[] {
  return Array.isArray(p.variables) ? p.variables : [];
}

// renderPrompt renders a prompt (P6): a text prompt gives its text, a chat prompt its messages with each content
// rendered and its placeholders left out. Missing variables across every message are one error.
export function renderPrompt(p: ResolvedPrompt, values: Variables): string | Message[] {
  const fill = filler(declaredOf(p), templates(p), values);
  if (p.type === "text") return fill(typeof p.text === "string" ? p.text : "");
  return chatEntries(p).filter((m) => !m.placeholder).map((m) => ({ role: m.role ?? "", content: fill(m.content ?? "") }) as Message);
}

// fillMessages is the gateway's fill step on a direct call (P8): the messages sent for a bound prompt. A text
// prompt is one system message first, then the caller's messages. A chat prompt's system messages go first, then
// the caller's leading system and developer messages, then the prompt's other messages, its placeholder messages
// holding the rest of the caller's (after the prompt's when it has none); every other placeholder is dropped.
export function fillMessages(p: ResolvedPrompt, values: Variables, messages: Message[]): Message[] {
  const fill = filler(declaredOf(p), templates(p), values);
  if (p.type === "text") return [{ role: "system", content: fill(typeof p.text === "string" ? p.text : "") }, ...messages];
  const isSystem = (m: Message) => (m.role as string) === "system" || (m.role as string) === "developer";
  let lead = 0;
  while (lead < messages.length && isSystem(messages[lead])) lead++;
  const system: Message[] = [];
  const rest: Message[] = [];
  let placed = false;
  for (const m of chatEntries(p)) {
    if (m.placeholder === "messages") {
      rest.push(...messages.slice(lead));
      placed = true;
    } else if (m.placeholder) {
      // another placeholder: nothing fills it
    } else if (m.role === "system") {
      system.push({ role: "system", content: fill(m.content ?? "") });
    } else {
      rest.push({ role: m.role ?? "", content: fill(m.content ?? "") } as Message);
    }
  }
  if (!placed) rest.push(...messages.slice(lead));
  return [...system, ...messages.slice(0, lead), ...rest];
}

// usedVariables is every variable the templates use, in order of first use, each required (P5).
function usedVariables(ts: string[]): PromptVariable[] {
  const names = new Set<string>();
  for (const t of ts) for (const m of t.matchAll(variablePattern)) names.add(m[1]);
  return [...names].map((name) => ({ name }));
}

// Prompt is a prompt fetched from bobr, or a fallback the app gave while bobr was down (P1, P5).
export class Prompt {
  readonly name: string;
  readonly version: number; // 0 for a fallback
  readonly label: string; // the label asked ("production" when neither label nor version was given), "" for a version
  readonly type: string; // "text" or "chat", kept as a plain string (R14)
  readonly text: string; // a text prompt's template; "" for chat
  readonly messages: PromptMessage[]; // a chat prompt's messages; [] for text
  readonly variables: PromptVariable[]; // bobr's list; for a fallback, every variable it uses, each required
  readonly hash: string; // "" for a fallback
  readonly isFallback: boolean;
  readonly raw?: ResolvedPrompt; // bobr's JSON as sent; undefined for a fallback

  // A Prompt from bobr's JSON, on a copy of it: a caller that changes the prompt never changes the cache. label is
  // the label asked; absent, it is the JSON's own.
  constructor(raw: ResolvedPrompt, label?: string) {
    raw = structuredClone(raw);
    this.raw = raw;
    this.name = typeof raw.name === "string" ? raw.name : "";
    this.version = typeof raw.version === "number" ? raw.version : 0;
    this.label = label ?? (typeof raw.label === "string" ? raw.label : "");
    this.type = typeof raw.type === "string" ? raw.type : "";
    this.text = typeof raw.text === "string" ? raw.text : "";
    this.messages = chatEntries(raw);
    this.variables = declaredOf(raw);
    this.hash = typeof raw.hash === "string" ? raw.hash : "";
    this.isFallback = false;
  }

  // fallback is P5's prompt: name and label as asked ("" when a version was asked), version 0, hash "", text for a
  // string and chat for messages, and every variable the fallback uses, each required.
  static fallback(name: string, label: string, version: number | undefined, fallback: string | Message[]): Prompt {
    const chat = typeof fallback !== "string";
    const messages: PromptMessage[] = chat ? fallback.map((m) => ({ role: m.role, content: m.content })) : [];
    const text = chat ? "" : fallback;
    const raw = { name, version: 0, label: version ? "" : label, type: chat ? "chat" : "text", text, messages, hash: "" };
    const p = new Prompt({ ...raw, variables: usedVariables(chat ? messages.map((m) => m.content ?? "") : [text]) });
    return Object.assign(p, { isFallback: true, raw: undefined });
  }

  // render renders the prompt with the values (P6): text for a text prompt, the messages for a chat prompt with
  // its placeholders left out. A missing variable or a bad value is invalid, and names variables, never values.
  render(variables: Variables = {}): string | Message[] {
    return renderPrompt({ name: this.name, version: this.version, type: this.type, text: this.text, messages: this.messages, variables: this.variables, hash: this.hash }, variables);
  }
}

// What Prompts needs from Bobr. Bobr builds it in its constructor, so this file never imports client.ts.
export interface PromptHost {
  url: string; // bobr's root URL, for messages
  timeoutMs: number; // the client's timeout, which also bounds a whole refresh
  get(pathAndQuery: string, headers: Record<string, string>, signal?: AbortSignal): Promise<Response | NoAnswer>; // Bobr.send with Bobr.headers(false)
  readJsonFile(path: string): unknown;
  replaceFile(path: string, data: string): Promise<void>;
}

interface Entry {
  prompt: ResolvedPrompt;
  etag?: string; // the ETag of the 200 answer, sent as If-None-Match by a refresh
  at: number; // when it was fetched or last revalidated, in Unix milliseconds; 0 for stale
}

// promptETag is the ETag bobr's GET /v1/prompts/{name} sends with p (P3): the first 16 hex characters of the
// SHA-256 of "<version> <hash>", quoted.
export function promptETag(p: ResolvedPrompt): string {
  return `"${createHash("sha256").update(`${p.version} ${p.hash}`).digest("hex").slice(0, 16)}"`;
}

// isPrompt says whether bobr's answer is a prompt: a JSON object with its name, version and hash.
function isPrompt(v: unknown): v is ResolvedPrompt {
  return isObject(v) && typeof v.name === "string" && typeof v.version === "number" && typeof v.hash === "string";
}

// down is R5's "bobr is down" for a prompt fetch (P5): a 502, 503 or 504 without X-Bobr-Call-Id came from a proxy
// in front of bobr. (No answer at all is NoAnswer; a timeout is an error, never down.)
function down(res: Response): boolean {
  return (res.status === 502 || res.status === 503 || res.status === 504) && !res.headers.get("x-bobr-call-id");
}

// Prompts is bobr.prompts: get and preload, with the memory cache of P2, the disk copy of P4 and the fallback of P5.
export class Prompts {
  private readonly entries = new Map<string, Entry>(); // by P2's key: <name>@<label> or <name>@v<N>
  private readonly refreshing = new Map<string, Promise<void>>(); // the refresh in flight, by key

  constructor(private readonly host: PromptHost, private readonly opts: { cacheDir?: string; ttlMs: number }) {
    if (opts.cacheDir) this.load(opts.cacheDir);
  }

  // get returns the prompt name at a label (default production) or a version (P1). A copy younger than the
  // time-to-live sends nothing; an older one is returned at once while one background refresh runs (P2). With
  // nothing cached it fetches and waits. While bobr is down it returns the copy of any age, else the fallback,
  // else throws gateway_unreachable (P5). Any other error answer throws, fallback or not.
  async get(name: string, opts: GetPromptOptions = {}): Promise<Prompt> {
    const { label, version, fallback } = opts;
    if (label && version !== undefined) throw new BobrError("invalid", `prompt ${name}: set label or version, not both`, 0);
    if (version !== undefined && !(Number.isSafeInteger(version) && version >= 1)) {
      throw new BobrError("invalid", `prompt ${name}: version must be a whole number, 1 or more`, 0);
    }
    const asked = version ? "" : label || "production";
    const key = version ? `${name}@v${version}` : `${name}@${asked}`;
    const path = `/v1/prompts/${encodeURIComponent(name)}?${version ? `version=${version}` : new URLSearchParams({ label: asked })}`;

    const entry = this.entries.get(key);
    if (entry) {
      if (Date.now() - entry.at >= this.opts.ttlMs) this.refresh(key, path, entry.etag);
      return new Prompt(entry.prompt, asked);
    }
    const res = await this.host.get(path, {}); // a timeout throws: never down (R5)
    if (res instanceof NoAnswer || down(res)) {
      let why = `bobr at ${this.host.url} did not answer`;
      if (res instanceof NoAnswer) why += ` (${res.why()})`;
      else {
        why = `bobr at ${this.host.url} answered ${res.status} with no X-Bobr-Call-Id`;
        res.body?.cancel().catch(() => {});
      }
      if (fallback != null) return Prompt.fallback(name, asked, version, fallback); // null is no fallback, as undefined is
      throw new BobrError("gateway_unreachable", `${why}, and no copy of prompt ${key} is cached`, 0);
    }
    if (res.status !== 200) throw await errorFrom(res);
    const json = await readJson(res);
    if (!isPrompt(json)) throw new BobrError("bad_response", `bobr's answer for prompt ${key} is not a prompt`, 200);
    await this.store(key, json, res.headers.get("etag") ?? undefined);
    return new Prompt(json, asked);
  }

  // preload fetches every prompt at a label (default production) in one request and stores each under
  // <name>@<label> with the ETag bobr sends for it alone (promptETag, P3). It returns how many it stored. A failure
  // stores nothing.
  async preload(opts: PreloadOptions = {}): Promise<number> {
    const label = opts.label || "production";
    const res = await this.host.get(`/v1/prompts?${new URLSearchParams({ label })}`, {});
    if (res instanceof NoAnswer) throw new BobrError("gateway_unreachable", `bobr at ${this.host.url} did not answer (${res.why()})`, 0);
    if (res.status !== 200) throw await errorFrom(res);
    const json = await readJson(res);
    const list = isObject(json) && Array.isArray(json.prompts) ? json.prompts : undefined;
    if (!list || !list.every(isPrompt)) throw new BobrError("bad_response", "bobr's answer is not a list of prompts", 200);
    await Promise.all(list.map((p) => this.store(`${p.name}@${label}`, p, promptETag(p))));
    return list.length;
  }

  // idle resolves when every refresh in flight is done. It never rejects.
  async idle(): Promise<void> {
    await Promise.all(this.refreshing.values());
  }

  // refresh starts P2's background refresh of key unless one is in flight: one GET with If-None-Match. A 304
  // restarts the copy's time-to-live, a 200 replaces it and its disk copy, and anything else keeps it. The
  // client's timeout bounds it whole, the read of the body included, so idle always returns.
  private refresh(key: string, path: string, etag?: string): void {
    if (this.refreshing.has(key)) return;
    const timer = new AbortController();
    const t = setTimeout(() => timer.abort(), Math.min(this.host.timeoutMs, 2 ** 31 - 1)); // setTimeout's limit
    const run = (async () => {
      const res = await this.host.get(path, etag ? { "If-None-Match": etag } : {}, timer.signal);
      if (res instanceof NoAnswer) return;
      if (res.status === 200) {
        const json = await readJson(res);
        if (isPrompt(json) && !timer.signal.aborted) await this.store(key, json, res.headers.get("etag") ?? undefined);
        return;
      }
      await res.body?.cancel();
      const entry = this.entries.get(key);
      if (res.status === 304 && entry) entry.at = Date.now();
    })()
      .catch(() => {}) // a failed refresh keeps the copy
      .finally(() => {
        clearTimeout(t);
        this.refreshing.delete(key);
      });
    this.refreshing.set(key, run);
  }

  // store keeps a prompt from a 200 answer in memory and, with a cache folder, on disk (P4). A failed write is
  // ignored.
  private async store(key: string, prompt: ResolvedPrompt, etag?: string): Promise<void> {
    const at = Date.now();
    this.entries.set(key, { prompt, etag, at });
    const dir = this.opts.cacheDir;
    if (!dir) return;
    try {
      await mkdir(dir, { recursive: true, mode: 0o700 });
    } catch {
      return;
    }
    const file = { key, etag: etag ?? "", fetched_at: new Date(at).toISOString(), prompt };
    await this.host.replaceFile(join(dir, `${createHash("sha256").update(key).digest("hex")}.json`), JSON.stringify(file));
  }

  // load reads every *.json file of the cache folder into memory (P4), its time-to-live counted from fetched_at; a
  // fetched_at later than now is stale. A missing, unreadable or invalid file is ignored, and so is one other users
  // may touch (readJsonFile).
  private load(dir: string): void {
    let names: string[];
    try {
      names = readdirSync(dir).filter((n) => n.endsWith(".json"));
    } catch {
      return;
    }
    for (const n of names) {
      const f = this.host.readJsonFile(join(dir, n));
      if (!isObject(f) || typeof f.key !== "string" || f.key === "" || !isPrompt(f.prompt) || typeof f.fetched_at !== "string") continue;
      const fetched = Date.parse(f.fetched_at);
      if (!Number.isFinite(fetched)) continue;
      const etag = typeof f.etag === "string" && f.etag !== "" ? f.etag : undefined;
      this.entries.set(f.key, { prompt: f.prompt, etag, at: fetched > Date.now() ? 0 : fetched });
    }
  }
}
