// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The OpenAI chat completions format: the request body, the result of R2, the stream reader of R3,
// the usage of R10 and the error answer of R4.
import { BobrError, FINAL_CODES } from "./errors.js";
import type { BudgetMark, CacheOptions, CacheResult, CallRequest, CallResult, Usage } from "./types.js";

type Json = Record<string, unknown>;

export function isObject(v: unknown): v is Json {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

// The registry's settings a direct call sends in place of the caller's (R8, step 5).
export interface BodyOverrides {
  model: string;
  maxTokens?: number;
  maxTokensField?: string;
  temperature?: number;
  thinking?: string;
}

// chatBody is the request body: the caller's fields (R2), with the registry's in their place when
// overrides are given (R8). A field is sent only when it is set; the thinking level "max" is
// written "xhigh".
export function chatBody(req: CallRequest, o?: BodyOverrides): Json {
  const body: Json = {};
  const model = o?.model || req.model;
  if (model) body.model = model;
  body.messages = req.messages;
  const maxTokens = o?.maxTokens !== undefined && o.maxTokens > 0 ? o.maxTokens : req.maxTokens;
  if (maxTokens !== undefined && maxTokens > 0) body[o?.maxTokensField || "max_tokens"] = maxTokens;
  const temperature = o?.temperature ?? req.temperature;
  if (temperature !== undefined) body.temperature = temperature;
  const thinking = o?.thinking || req.thinking;
  if (thinking) body.reasoning_effort = thinking === "max" ? "xhigh" : thinking;
  return body;
}

// count reads a token count at path, 0 when it is missing or not a number.
function count(v: unknown, ...path: string[]): number {
  for (const p of path) v = isObject(v) ? v[p] : undefined;
  return typeof v === "number" && Number.isFinite(v) ? Math.trunc(v) : 0;
}

// readUsage is R10: an OpenAI usage object as six disjoint counts, none below 0.
export function readUsage(u: unknown): Usage {
  const read = count(u, "prompt_tokens_details", "cached_tokens");
  const write = count(u, "prompt_tokens_details", "cache_write_tokens");
  const reasoning = count(u, "completion_tokens_details", "reasoning_tokens");
  return {
    inputTokens: Math.max(0, count(u, "prompt_tokens") - read - write),
    cacheReadTokens: Math.max(0, read),
    cacheWriteTokens: Math.max(0, write),
    cacheWriteLongTokens: 0, // the OpenAI shape has no field for it: the gateway counts them in cache writes
    reasoningTokens: Math.max(0, reasoning),
    outputTokens: Math.max(0, count(u, "completion_tokens") - reasoning),
  };
}

// contentText is a message content: a string, or the text parts of an array joined.
function contentText(c: unknown): string {
  if (typeof c === "string") return c;
  if (!Array.isArray(c)) return "";
  return c.map((p) => (isObject(p) && typeof p.text === "string" ? p.text : "")).join("");
}

export function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

// cacheControl is the X-Bobr-Cache-Control value of a call's cache options (R2): no-cache, no-store and
// max-age=<n>, in that order, joined by ", ". max-age goes only when it is a whole number from 0 to
// 31536000, as the gateway ignores any other. "" when nothing is set: then no header goes.
export function cacheControl(o?: CacheOptions): string {
  const d: string[] = [];
  if (o?.noCache) d.push("no-cache");
  if (o?.noStore) d.push("no-store");
  const n = o?.maxAgeSeconds;
  if (typeof n === "number" && Number.isInteger(n) && n >= 0 && n <= 31536000) d.push(`max-age=${n}`);
  return d.join(", ");
}

// cacheResult is what the response cache did, from bobr's headers (R2): the status trimmed, or off when
// there is none (a direct call reads empty headers); the reason; the age when it is a whole number of digits.
function cacheResult(h: Headers): CacheResult {
  const age = h.get("x-bobr-cache-age")?.trim() ?? "";
  const n = /^\d+$/.test(age) ? Number(age) : 0;
  return {
    status: h.get("x-bobr-cache")?.trim() || "off",
    reason: h.get("x-bobr-cache-reason") ?? "",
    ageSeconds: Number.isSafeInteger(n) ? n : 0,
  };
}

// headerResult is a result with the fields bobr's headers give (R2) and every other field empty.
export function headerResult(h: Headers, via: CallResult["via"]): CallResult {
  const cost = h.get("x-bobr-cost")?.trim() ?? "";
  const usd = cost === "" ? NaN : Number(cost);
  return {
    text: "",
    finishReason: "",
    usage: readUsage(undefined),
    callId: h.get("x-bobr-call-id") ?? "",
    vendor: h.get("x-bobr-vendor") ?? "",
    model: h.get("x-bobr-model") ?? "",
    variant: h.get("x-bobr-variant") ?? "",
    costUsd: Number.isFinite(usd) ? usd : null,
    fellBack: h.get("x-bobr-fell-back") === "true",
    via,
    traceId: h.get("x-bobr-trace-id") ?? "",
    payer: h.get("x-bobr-payer") ?? "",
    privacy: h.get("x-bobr-privacy") ?? "",
    cache: cacheResult(h),
    budget: parseBudgetHeader(h.get("x-bobr-budget")),
  };
}

// Of R17: a member's key, a bare value (anything printable but a space or a quote), an action token, a number,
// and a whole number of at most 15 digits.
const sfKey = /^[a-z*][a-z0-9_.*-]*$/;
const sfBare = /^[!#-~]+$/;
const sfToken = /^[A-Za-z*][!#$%&'*+.^_`|~0-9A-Za-z:/-]*$/;
const sfNumber = /^-?[0-9]+(\.[0-9]+)?$/;
const sfWhole = /^-?[0-9]{1,15}$/;
// The keys of a BudgetMark: R17 reads only these, and skips any other key whatever follows it.
const budgetKeys = ["name", "bucket", "used", "remaining", "resets", "action"];

// sfMembers splits a header value into its members on the commas outside double quotes, each trimmed of spaces
// and tabs. An empty member or a quote left open does not parse: null.
function sfMembers(v: string): string[] | null {
  const out: string[] = [];
  let start = 0;
  let quoted = false;
  for (let i = 0; i < v.length; i++) {
    if (quoted && v[i] === "\\") i++; // the escaped character
    else if (v[i] === '"') quoted = !quoted;
    else if (!quoted && v[i] === ",") {
      out.push(v.slice(start, i));
      start = i + 1;
    }
  }
  if (quoted) return null;
  out.push(v.slice(start));
  const members = out.map((m) => m.replace(/^[ \t]+|[ \t]+$/g, ""));
  return members.includes("") ? null : members;
}

// sfValue reads a member's value: a string in double quotes, with \" and \\ unescaped and nothing after the
// closing quote, or a bare value (a token or a number). null when it does not parse.
function sfValue(v: string): { s: string; quoted: boolean } | null {
  if (!v.startsWith('"')) return sfBare.test(v) ? { s: v, quoted: false } : null;
  let s = "";
  for (let i = 1; i < v.length; i++) {
    const c = v[i];
    if (c === "\\") {
      if (v[i + 1] !== '"' && v[i + 1] !== "\\") return null;
      s += v[++i];
    } else if (c === '"') {
      return i === v.length - 1 ? { s, quoted: true } : null;
    } else if (c < " " || c > "~") {
      return null;
    } else {
      s += c;
    }
  }
  return null;
}

// parseBudgetHeader is R17: X-Bobr-Budget as a BudgetMark. No header, or one that does not parse, is null, never an
// error: name and bucket are strings, action a token or a string, used and remaining numbers, resets a whole number,
// and a key the SDK does not know is skipped whatever follows it: a flag, parameters or a list (R14).
export function parseBudgetHeader(v: string | null): BudgetMark | null {
  const members = v === null ? null : sfMembers(v);
  if (!members) return null;
  const mark: Partial<BudgetMark> = { bucket: "", resets: null };
  for (const m of members) {
    const key = m.split(/[=;]/, 1)[0]; // up to its value or its first parameter
    if (!sfKey.test(key)) return null;
    if (!budgetKeys.includes(key)) continue;
    const val = m[key.length] === "=" ? sfValue(m.slice(key.length + 1)) : null;
    if (!val) return null;
    switch (key) {
      case "name":
      case "bucket":
        if (!val.quoted) return null;
        mark[key] = val.s;
        break;
      case "action":
        if (!val.quoted && !sfToken.test(val.s)) return null;
        mark.action = val.s;
        break;
      case "used":
      case "remaining":
        if (val.quoted || !sfNumber.test(val.s) || !Number.isFinite(Number(val.s))) return null;
        mark[key] = Number(val.s);
        break;
      case "resets":
        if (val.quoted || !sfWhole.test(val.s)) return null;
        mark.resets = Number(val.s);
        break;
    }
  }
  const { name, bucket, used, remaining, resets, action } = mark;
  if (!name || !action || used === undefined || remaining === undefined) return null;
  return { name, bucket: bucket ?? "", used, remaining, resets: resets ?? null, action };
}

// readResult is R2: a chat completion and the headers it came with.
export function readResult(json: Json, h: Headers, via: CallResult["via"]): CallResult {
  const choice = Array.isArray(json.choices) && isObject(json.choices[0]) ? json.choices[0] : {};
  const message = isObject(choice.message) ? choice.message : {};
  return { ...headerResult(h, via), text: contentText(message.content), finishReason: str(choice.finish_reason), usage: readUsage(json.usage) };
}

// readJson reads a response body as JSON; undefined when it cannot be read or is not JSON.
export async function readJson(res: Response): Promise<unknown> {
  try {
    return JSON.parse(await res.text());
  } catch {
    return undefined;
  }
}

// errorFrom is R4: an answer from bobr that is not a success, as a BobrError.
export async function errorFrom(res: Response): Promise<BobrError> {
  const body = await readJson(res);
  const err = isObject(body) && isObject(body.error) ? body.error : {};
  const retryAfter = res.headers.get("retry-after")?.trim() ?? "";
  const code = str(err.code) || `http_${res.status}`;
  return new BobrError(
    code,
    str(err.message) || `${res.status} ${res.statusText}`.trim(),
    res.status,
    {
      retryAfterMs: /^\d+$/.test(retryAfter) ? Number(retryAfter) * 1000 : 0,
      callId: res.headers.get("x-bobr-call-id") ?? "",
      retryable: !FINAL_CODES.has(code) && res.headers.get("x-should-retry")?.trim() === "true",
    },
  );
}

// transportError is the type and text of the error a body's read threw, then its cause's in parentheses: fetch
// throws "TypeError: terminated" for a connection that broke, and keeps the socket's own error as its cause.
function transportError(e: unknown): string {
  if (!(e instanceof Error)) return String(e);
  const cause = e.cause instanceof Error ? ` (${e.cause.name}: ${e.cause.message})` : "";
  return `${e.name}: ${e.message}${cause}`;
}

// maxLine is the longest stream line sse reads, in characters: the reference driver's 16 MiB.
const maxLine = 16 << 20;

// sse is R3's line reader: it yields each JSON chunk of a data: line as soon as the line is complete,
// returns at data: [DONE], and throws stream_error when the body ends first. A chunk with an error
// object throws its error. When the caller's signal aborts, it throws the signal's reason.
export async function* sse(body: ReadableStream<Uint8Array> | null, callId: string, signal?: AbortSignal): AsyncGenerator<Json, void, undefined> {
  const ended = (why: string) => new BobrError("stream_error", why, 200, { callId });
  if (!body) throw ended("the stream has no body");
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let rest = ""; // the unfinished last line
  try {
    for (;;) {
      let read: ReadableStreamReadResult<Uint8Array>;
      try {
        read = await reader.read();
      } catch (e) {
        if (signal?.aborted) throw signal.reason;
        throw ended(`the stream broke before data: [DONE]: ${transportError(e)}`);
      }
      const lines = (read.done ? decoder.decode() : decoder.decode(read.value, { stream: true })).split("\n");
      lines[0] = rest + lines[0];
      rest = read.done ? "" : (lines.pop() ?? "");
      if (rest.length > maxLine || lines.some((l) => l.length > maxLine)) throw ended("a stream line is longer than 16 MiB");
      for (const raw of lines) {
        const line = raw.endsWith("\r") ? raw.slice(0, -1) : raw;
        if (!line.startsWith("data:")) continue; // blank, a comment, event:, id:, retry:
        const data = line.slice(line.startsWith("data: ") ? 6 : 5);
        if (data === "[DONE]") return;
        let chunk: unknown;
        try {
          chunk = JSON.parse(data);
        } catch {
          continue;
        }
        if (!isObject(chunk)) continue;
        if (isObject(chunk.error)) {
          throw new BobrError(str(chunk.error.code) || "stream_error", str(chunk.error.message), 200, { callId });
        }
        yield chunk;
      }
      if (read.done) throw ended("the stream ended before data: [DONE]");
    }
  } finally {
    reader.cancel().catch(() => {});
  }
}
