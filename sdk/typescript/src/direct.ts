// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The fallback of R8: the call made straight to the operation's first vendor when the gateway is
// down, its cost (R9) and the ledger row it queues (R11).
import { BobrError, NoAnswer, sendable, type Sender } from "./errors.js";
import { chatBody, isObject, readJson, readResult, readUsage } from "./openai.js";
import { privacyHeader } from "./tenancy.js";
import type { CallRequest, CallResult, LedgerRow, Price, Resolved, Usage, VendorEndpoint } from "./types.js";
import { uuidv7 } from "./uuid.js";

// DirectPlan is what a direct call needs, taken from the cached config.
export interface DirectPlan {
  config: Resolved;
  vendor: string; // the first vendor's name
  vendorModel: string; // the route vendor's id for the model
  price?: Price; // the route vendor's price, else the model's
  endpoint: VendorEndpoint;
  key: string; // the app's key for the vendor
}

function own<T>(m: unknown, k: string): T | undefined {
  return isObject(m) && Object.hasOwn(m, k) ? (m[k] as T) : undefined;
}

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function num(v: unknown): number | undefined {
  return typeof v === "number" && Number.isFinite(v) ? v : undefined;
}

// keyAllowed is R8's rule for where a vendor key may go: an https URL, or http to this machine.
export function keyAllowed(url: string): boolean {
  const u = new URL(url);
  if (u.protocol === "https:") return true;
  const h = u.hostname; // an IPv6 host keeps its brackets; an IPv4 host is in dotted form
  return h === "localhost" || h === "[::1]" || /^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(h);
}

// traceIds are the trace id and span id of a valid version-00 traceparent (R11): neither id all zeros.
export function traceIds(traceparent: string | undefined): { traceId: string; spanId: string } | undefined {
  const m = /^00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}$/.exec(traceparent ?? "");
  return m && /[1-9a-f]/.test(m[1]) && /[1-9a-f]/.test(m[2]) ? { traceId: m[1], spanId: m[2] } : undefined;
}

// traceId is R11's trace_id: the trace id of a valid version-00 traceparent, else the call id
// without dashes.
export function traceId(traceparent: string | undefined, callId: string): string {
  return traceIds(traceparent)?.traceId ?? callId.replaceAll("-", "");
}

// planDirect is R8, steps 1 to 4. Each refusal is gateway_unreachable, with why the gateway is down
// and why the SDK cannot call the vendor.
export function planDirect(config: Resolved | undefined, vendorKeys: Record<string, string>, req: CallRequest, why: string): DirectPlan {
  const refuse = (what: string) => new BobrError("gateway_unreachable", `${why}, and ${what}`, 0);
  const op = JSON.stringify(req.operation);
  if (!config) {
    const scope = [
      req.tenant && `tenant ${JSON.stringify(req.tenant)}`, req.entity && `entity ${JSON.stringify(req.entity)}`,
      req.variant && `variant ${JSON.stringify(req.variant)}`, req.pick && `pick ${JSON.stringify(req.pick)}`,
      privacyHeader(req.privacy) && `privacy ${JSON.stringify(privacyHeader(req.privacy))}`,
    ].filter(Boolean);
    throw refuse(`no config is cached for operation ${op}${scope.length ? ` (${scope.join(", ")})` : ""}`);
  }
  if (config.no_direct_fallback) throw refuse(`the cached config of operation ${op} says no_direct_fallback: it never goes to a vendor directly`);
  const rv: unknown = config.model?.route?.[0]?.vendors?.[0];
  const vendor = str(own(rv, "vendor"));
  if (!vendor) throw refuse(`the cached config of operation ${op} has no route`);
  const endpoint = own<VendorEndpoint>(config.vendors, vendor);
  if (!isObject(endpoint) || !str(endpoint.base_url)) throw refuse(`the cached config names no endpoint for vendor ${vendor}`);
  if (!sendable(endpoint.base_url)) throw refuse(`the cached config's endpoint for vendor ${vendor} is not a valid http or https URL`);
  if (!keyAllowed(endpoint.base_url)) {
    throw refuse(`the SDK sends a vendor key only over https or to a loopback address, and the endpoint of vendor ${vendor} is ${new URL(endpoint.base_url).origin}`);
  }
  if (endpoint.adapter !== "openai") {
    throw refuse(`this SDK cannot call the ${str(endpoint.adapter) || "unnamed"} adapter of vendor ${vendor} directly`);
  }
  const key = str(own(vendorKeys, vendor));
  if (!key) throw refuse(`the app holds no key for vendor ${vendor}`);
  const vendorPrice = own<Price>(rv, "price");
  return {
    config,
    vendor,
    vendorModel: str(own(rv, "vendor_model")),
    price: isObject(vendorPrice) ? vendorPrice : config.model.price,
    endpoint,
    key,
  };
}

const priceFields = ["input", "cache_read", "cache_write", "cache_write_long", "reasoning", "output", "per_unit"] as const;

export type CostSource = "price_table" | "estimate" | "none";

// cost is R9: the gateway's pricing rules, in USD rounded to 9 decimal places.
export function cost(u: Usage, price: Price | undefined): { usd: number; source: CostSource } {
  const p = (k: (typeof priceFields)[number]) => num(price?.[k]) ?? 0;
  const tokens = u.inputTokens + u.cacheReadTokens + u.cacheWriteTokens + u.cacheWriteLongTokens + u.reasoningTokens + u.outputTokens;
  if (tokens === 0 || priceFields.every((k) => p(k) === 0)) return { usd: 0, source: "none" };
  if (priceFields.every((k) => k === "per_unit" || p(k) === 0)) return { usd: 0, source: "estimate" };
  let source: CostSource = "price_table";
  // rate is the class's own rate, or fallback when that is 0; a cache class with tokens that falls
  // back, or any class with tokens and no rate, makes the cost an estimate.
  const rate = (ownRate: number, fallback: number, n: number, cache: boolean) => {
    if (ownRate === 0 && n !== 0 && cache) source = "estimate";
    const r = ownRate === 0 ? fallback : ownRate;
    if (r === 0 && n !== 0) source = "estimate";
    return r;
  };
  const writeRate = rate(p("cache_write"), p("input"), u.cacheWriteTokens, true);
  const usd =
    u.inputTokens * rate(p("input"), 0, u.inputTokens, false) +
    u.cacheReadTokens * rate(p("cache_read"), p("input"), u.cacheReadTokens, true) +
    u.cacheWriteTokens * writeRate +
    u.cacheWriteLongTokens * rate(p("cache_write_long"), writeRate, u.cacheWriteLongTokens, true) +
    u.reasoningTokens * rate(p("reasoning"), p("output"), u.reasoningTokens, false) +
    u.outputTokens * rate(p("output"), 0, u.outputTokens, false);
  return { usd: Math.round((usd / 1e6) * 1e9) / 1e9, source };
}

// wireUsage is a Usage in bobr's JSON.
export function wireUsage(u: Usage): Record<string, number> {
  return {
    input_tokens: u.inputTokens,
    cache_read_tokens: u.cacheReadTokens,
    cache_write_tokens: u.cacheWriteTokens,
    cache_write_long_tokens: u.cacheWriteLongTokens,
    reasoning_tokens: u.reasoningTokens,
    output_tokens: u.outputTokens,
  };
}

// errorKind is the row's error kind for a vendor's failed answer (R11).
function errorKind(status: number, code: unknown): string {
  if (status === 429) return "rate_limit";
  if (status === 401 || status === 403) return "auth";
  if (status === 404) return "unavailable";
  if (status === 400 && code === "context_length_exceeded") return "context_length";
  if (status >= 400 && status < 500) return "bad_request";
  return "server_error";
}

// callDirect is R8, steps 5 to 7: it sends the call and returns the result or the error, and the
// ledger row of the attempt, which the caller queues either way.
export async function callDirect(plan: DirectPlan, req: CallRequest, send: Sender): Promise<{ result?: CallResult; error?: unknown; row: LedgerRow }> {
  const { config, endpoint } = plan;
  const s = isObject(config.settings) ? config.settings : {};
  const body = chatBody(req, {
    model: plan.vendorModel || str(config.model_name),
    maxTokens: num(s.max_tokens),
    maxTokensField: str(endpoint.max_tokens_field),
    temperature: num(s.temperature),
    thinking: str(s.thinking),
  });
  const headers: Record<string, string> = { "Content-Type": "application/json", Accept: "application/json" };
  if (endpoint.key_header) headers[endpoint.key_header] = plan.key;
  else headers.Authorization = `Bearer ${plan.key}`;

  const start = Date.now();
  const id = uuidv7(start);
  const row: LedgerRow = {
    id, call_id: id, attempt: 1, started_at: new Date(start).toISOString(),
    operation: req.operation, group: config.group, variant: config.variant, type: "chat",
    model: config.model_name, model_version: config.model_version, vendor: plan.vendor, vendor_model: body.model,
    status: "error", usage: wireUsage(readUsage(undefined)), cost_usd: 0, cost_source: "none", latency_ms: 0,
    cache_status: "off", tenant: req.tenant ?? "", entity: req.entity ?? "", unit_key: req.unit ?? "",
    config_hash: config.config_hash, external_id: id, trusted: false, source: "ingest",
    trace_id: traceId(req.traceparent, id), ...(req.run ? { run: req.run } : {}), ...(req.variant ? { variant_forced: true } : {}),
  };
  const parent = traceIds(req.traceparent)?.spanId;
  if (parent) row.parent_span_id = parent;
  if (req.session) row.session_id = req.session;
  // The prompt version the call ran with: the bound prompt the direct call rendered (P8), else a fetched one (P7).
  const prompt = isObject(config.prompt) ? config.prompt : req.prompt && !req.prompt.isFallback ? req.prompt : undefined;
  if (prompt) Object.assign(row, { prompt_name: prompt.name, prompt_version: prompt.version });
  const fail = (error: unknown, kind: string, status = 0) => {
    row.error_kind = kind;
    if (status) row.http_status = status;
    row.latency_ms = Date.now() - start;
    return { error, row };
  };

  let res: Response | NoAnswer;
  try {
    res = await send(`${endpoint.base_url.replace(/\/+$/, "")}/chat/completions`, { method: "POST", headers, body: JSON.stringify(body) });
  } catch (e) {
    return fail(e, "server_error"); // the timeout, or the caller's abort
  }
  if (res instanceof NoAnswer) {
    return fail(new BobrError("vendor_error", `vendor ${plan.vendor} did not answer: ${res.why()}`, 0), "server_error");
  }
  const json = await readJson(res);
  if (res.status !== 200 || !isObject(json)) {
    const err = isObject(json) && isObject(json.error) ? json.error : {};
    const detail = str(err.message) ? `: ${str(err.message)}` : "";
    const error = new BobrError("vendor_error", `vendor ${plan.vendor} answered ${res.status} ${res.statusText}`.trim() + detail, res.status);
    return fail(error, errorKind(res.status, err.code), res.status);
  }
  const result = readResult(json, new Headers(), "direct");
  const c = cost(result.usage, plan.price);
  Object.assign(result, {
    callId: id, vendor: plan.vendor, model: str(config.model_name), variant: str(config.variant), costUsd: c.usd, fellBack: false,
    traceId: row.trace_id, payer: "", privacy: "", budget: null, // no bobr answer, so no budget mark
  });
  Object.assign(row, {
    status: "ok", finish_reason: result.finishReason, usage: wireUsage(result.usage),
    cost_usd: c.usd, cost_source: c.source, latency_ms: Date.now() - start,
  });
  return { result, row };
}
