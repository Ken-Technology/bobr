// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { BobrError } from "./errors.js";
import type { Prompt } from "./prompts.js";

// The thinking level a call asks for. "max" is sent as reasoning_effort "xhigh".
export type Thinking = "none" | "minimal" | "low" | "medium" | "high" | "max";

export interface BobrOptions {
  url?: string; // default: process.env.BOBR_URL, else "http://127.0.0.1:8080"
  key?: string; // default: process.env.BOBR_KEY
  vendorKeys?: Record<string, string>; // vendor name -> key the app holds; default {}
  timeoutMs?: number; // default 60000
  resolveTtlMs?: number; // default 300000
  configPath?: string; // default none: the config cache lives in memory only (R12)
  fetch?: typeof fetch; // default globalThis.fetch; tests pass a fake
  cacheDir?: string; // default none: prompts are cached in memory only (P4)
  promptTtlMs?: number; // default 60000: how long a fetched prompt is served with no request (P2)
}

export interface Message {
  role: "system" | "user" | "assistant";
  content: string;
}

export interface CallRequest {
  operation: string;
  messages: Message[];
  model?: string;
  maxTokens?: number;
  temperature?: number;
  thinking?: Thinking;
  tenant?: string;
  entity?: string;
  unit?: string;
  session?: string;
  run?: string; // sent as X-Bobr-Run: the eval run or climb the call belongs to
  variant?: string; // sent as X-Bobr-Variant: run this variant instead of drawing one
  traceparent?: string; // sent as traceparent: the W3C trace context of the caller's span
  tracestate?: string; // sent as tracestate with a traceparent: the W3C trace state of the caller's span
  cache?: CacheOptions; // sent as X-Bobr-Cache-Control: steers the gateway's response cache for this call
  signal?: AbortSignal; // aborting rejects with the signal's reason, never falls back
  pick?: string; // sent as X-Bobr-Pick: a model from the operation's allow-list
  privacy?: PrivacyNeed; // sent as X-Bobr-Privacy
  variables?: Variables; // sent as bobr_variables: the values of the operation's bound prompt (P7)
  prompt?: Prompt; // a fetched prompt the app rendered itself, sent as X-Bobr-Prompt: <name>@<version> (P7)
}

// What a call requires of the vendor that serves it. No vendor that meets it is a refusal (privacy_unmet), never a
// fallback. Sent as X-Bobr-Privacy: zdr, no-training, then region=<label> for each region in the order given.
export interface PrivacyNeed {
  zdr?: boolean; // zero data retention
  noTraining?: boolean; // the vendor never trains on the prompt
  regions?: string[]; // the regions the vendor may process it in: each 1 to 64 of a-z, 0-9 and -, starting with a letter or digit
}

// Per-call response cache controls, sent as X-Bobr-Cache-Control on calls through the gateway.
export interface CacheOptions {
  noCache?: boolean; // skip the stored answer and store the fresh one
  noStore?: boolean; // do not store this answer
  maxAgeSeconds?: number; // accept only a stored answer younger than this; a whole number from 0 to 31536000
}

// What the gateway's response cache did. status is "off" when the gateway did not say (a direct call).
export interface CacheResult {
  status: string; // off, hit, miss, partial, bypass, refresh, or a value added later
  reason: string;
  ageSeconds: number;
}

// Six disjoint token counts: a token is in exactly one of them (R10).
export interface Usage {
  inputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  cacheWriteLongTokens: number;
  reasoningTokens: number;
  outputTokens: number;
}

// Every field is always set: "" and 0 for what is unknown.
export interface CallResult {
  text: string;
  finishReason: string;
  usage: Usage;
  callId: string;
  vendor: string;
  model: string;
  variant: string;
  costUsd: number | null; // null when bobr sent no cost (a stream)
  fellBack: boolean;
  via: "gateway" | "direct";
  traceId: string; // bobr's X-Bobr-Trace-Id ("" when absent); on a direct call, the trace_id of its row
  payer: string; // operator or tenant, from X-Bobr-Payer; "" on a stream and a direct call
  privacy: string; // the requirement met, from X-Bobr-Privacy; "" for none
  cache: CacheResult; // what the response cache did: X-Bobr-Cache, its reason and age; off on a direct call
  budget: BudgetMark | null; // how a budget acted on the call, from X-Bobr-Budget (R17); null when no budget did, and on a direct call
}

// How a budget acted on a call: X-Bobr-Budget, parsed (R17).
export interface BudgetMark {
  name: string;
  bucket: string; // "" when the header has none
  used: number; // share of the limit used
  remaining: number; // in the budget's metric
  resets: number | null; // Unix seconds; null for a total window
  action: string; // "rerouted" | "switched" | "over" | "blocked", read as a plain string (R14)
}

// A stream yields text events as they arrive, then exactly one event with result and no text.
export interface StreamEvent {
  text?: string;
  result?: CallResult;
}

// What to resolve. With no variant, bobr answers the operation's stable variant (fallback=true), the
// config an outage runs; a resolve never draws a unit's A/B arm.
export interface ResolveQuery {
  operation: string;
  model?: string;
  tenant?: string;
  entity?: string;
  variant?: string;
  pick?: string; // sent as pick=: the config of a call that picks this model
  privacy?: PrivacyNeed; // sent as privacy= in its header form: the config of a call with this requirement
}

// What to check: one call of the operation, with the tenant and entity it would carry (R17).
export interface BudgetCheckQuery {
  operation: string;
  tenant?: string;
  entity?: string;
}

// One bucket a checked call would add to, in bobr's JSON (core.BudgetCheckRow).
export interface BudgetCheckBucket {
  budget: string;
  bucket: string;
  metric: string;
  limit: number;
  spent: number;
  remaining: number;
  hard: boolean;
  [k: string]: unknown; // other fields bobr sends, kept as sent
}

// How the budgets would treat one call now, as GET /admin/v1/budget-check sends it (core.BudgetCheck).
export interface BudgetCheck {
  would_admit: boolean;
  switch_to?: string; // the cheaper model the call would run on, when a switch applies
  budgets: BudgetCheckBucket[];
  [k: string]: unknown;
}

// bobr's JSON, snake_case, as GET /admin/v1/resolve sends it (core.Resolved).
export interface Resolved {
  operation: string;
  group: string;
  variant: string;
  type: string;
  sensitive: boolean;
  settings: {
    model?: string;
    thinking?: Thinking;
    max_tokens?: number;
    temperature?: number;
    vendors?: string[];
    [k: string]: unknown;
  };
  model_name: string;
  model_version: number;
  model: {
    types?: string[];
    price?: Price;
    route: { vendors: { vendor: string; vendor_model: string; price?: Price; [k: string]: unknown }[] }[];
    [k: string]: unknown;
  };
  config_hash: string;
  vendors?: Record<string, VendorEndpoint>;
  experiment?: string;
  no_direct_fallback?: boolean; // true: never call a vendor directly for this config, even while the gateway is down
  prompt?: ResolvedPrompt; // the bound prompt, expanded: a direct call renders it (P8)
}

// USD per million tokens, and per unit for work not billed by token (core.Price).
export interface Price {
  input?: number;
  cache_read?: number;
  cache_write?: number;
  cache_write_long?: number;
  reasoning?: number;
  output?: number;
  per_unit?: number;
  [k: string]: unknown;
}

// Where a vendor's API is and how to call it (core.VendorEndpoint). It never holds a key.
export interface VendorEndpoint {
  adapter: string;
  base_url: string;
  key_header?: string;
  max_tokens_field?: string;
}

// One ledger row in bobr's JSON (core.CallRow). report fills id, call_id and external_id when absent.
export type LedgerRow = Record<string, unknown> & { id?: string; call_id?: string; external_id?: string };

export interface ReportResult {
  inserted: number;
  skipped: number;
}

// Evaluation and OCR (R18). Each answer kind has its own typed fields, so no type here is a union of kinds.
// Every string bobr sends (a kind, a unit kind) is a plain string, and a field bobr adds later is ignored (R14).

// The operation and the scope of an evaluation or OCR call, sent as R2's headers. model goes in the body.
export interface CallScope {
  operation: string;
  model?: string;
  tenant?: string;
  entity?: string;
  unit?: string;
  session?: string;
  run?: string;
  variant?: string;
  traceparent?: string;
  signal?: AbortSignal; // aborting rejects with the signal's reason
}

// A part of an item: text, or an image as a URL or a data URI (sent as image_url).
export interface EvalPart {
  type: string;
  text?: string;
  imageUrl?: string;
}

// One item to judge, with exactly one of text, json and parts.
export interface EvalItem {
  id: string;
  text?: string;
  json?: unknown;
  parts?: EvalPart[];
}

// One question every item is judged on: kind boolean, choice (with options) or score (with levels, lowest first).
export interface EvalQuestion {
  id: string;
  kind: string;
  instructions: string;
  options?: string[];
  levels?: string[];
  criteria?: string;
}

export interface EvalRequest extends CallScope {
  items: EvalItem[];
  questions: EvalQuestion[];
  context?: string; // text every question shares
  allowAbstain?: boolean; // sent as allow_abstain: an answer may abstain
  extra?: unknown; // passed to the vendor as it is
}

// One verdict on one question. boolean: boolean and probability (P(true)). choice: choice, probabilities over the
// options and confidence (P(chosen)). score: score (the expected level index, 0 is the first), level (the most
// likely) and probabilities over the levels.
export interface EvalAnswer {
  question: string;
  kind: string; // boolean, choice or score; read as a plain string (R14)
  boolean?: boolean;
  probability?: number;
  choice?: string;
  probabilities?: Record<string, number>;
  confidence?: number;
  score?: number;
  level?: string;
  abstained: boolean;
  reason?: string;
}

export interface EvalVerdict {
  item: string;
  answers: EvalAnswer[];
}

// Units of work not billed by token, in the price's unit kind.
export interface UnitUsage {
  units: number;
  unitKind: string;
  unitsCounted: boolean; // bobr counted the units itself because the vendor reported none
}

// An evaluation's usage: the six token counts of a judge that runs through a chat model (0 when it ran none), and
// the units of one billed per unit.
export interface EvalUsage extends Usage, UnitUsage {}

// The call fields bobr's headers give (R2).
export interface CallInfo {
  callId: string;
  vendor: string;
  model: string;
  variant: string;
  costUsd: number | null; // null when bobr sent no cost
  fellBack: boolean;
  via: "gateway";
}

export interface EvalResult extends CallInfo {
  id: string; // the call id
  verdicts: EvalVerdict[];
  usage: EvalUsage;
}

// The document to read: type document_url or image_url, with a URL or a data URI in the field of that name.
export interface OcrDocument {
  type: string;
  documentUrl?: string;
  imageUrl?: string;
  documentName?: string;
}

export interface OcrRequest extends CallScope {
  document: OcrDocument;
  pages?: number[]; // 0-based page indexes; none means every page
  includeImageBase64?: boolean;
}

export interface OcrPage {
  index: number;
  markdown: string;
  images: Record<string, unknown>[]; // the vendor's image objects, as bobr sent them; with includeImageBase64 they carry the images
}

export interface OcrResult extends CallInfo {
  pages: OcrPage[];
  pagesProcessed: number;
}

// OutcomeInput is one business result for a unit. Name exactly one subject: unit, tenant, entity or callId.
export interface OutcomeInput {
  name: string;
  unit?: string;
  tenant?: string;
  entity?: string;
  callId?: string;      // X-Bobr-Call-Id of a call; bobr copies that call's unit, tenant and entity
  value?: number;       // default 1 on the server
  at?: string | Date;   // when it happened; default: when bobr receives it
  externalId?: string;  // a repeat with the same id is stored once
}

// OutcomeResult is what bobr stored. error is set, and both counts are 0, when the outcome was not stored.
export interface OutcomeResult {
  inserted: number;
  duplicates: number;
  error?: BobrError;
}

// Score is one score as bobr stored it, in bobr's snake_case JSON, passed through as bobr sent it (R14).
export interface Score {
  id: string;
  call_id?: string;
  name: string;
  value?: number;
  choice?: string;
  state: string;        // scored, unscored, grader_error or a value added later
  source: string;       // feedback for an app's score; code, judge, human, imported or a value added later
  comment?: string;     // absent when bobr dropped it: the call may be sensitive, or had no rows yet
  external_id?: string;
  created_at: string;   // RFC 3339
  [field: string]: unknown;
}

// ScoreInput is one score on a call: a value or a choice, not both (R20).
export interface ScoreInput {
  name: string;
  value?: number;
  choice?: string;
  comment?: string;     // sealed at rest; never logged
  externalId?: string;  // a repeat with the same id replaces the score
}

// ScoreTarget is what a score is on (R20): a call, a trace (or one of its spans with spanId), or a session. Set one of
// callId, traceId and sessionId.
export interface ScoreTarget { callId?: string; traceId?: string; spanId?: string; sessionId?: string }

// ScoreResult is the score as bobr stored it, or the error that kept it from being stored.
export type ScoreResult = { ok: true; score: Score } | { ok: false; error: BobrError };

// DeleteScoreResult says the score was withdrawn, or holds the error that kept it.
export type DeleteScoreResult = { ok: true } | { ok: false; error: BobrError };

// A variable's value: a string, or a number or boolean written as JSON writes it.
export type VariableValue = string | number | boolean;
export type Variables = Record<string, VariableValue>;

// One message of a chat prompt, or a placeholder for the caller's messages.
export interface PromptMessage { role?: string; content?: string; placeholder?: string; [k: string]: unknown }

// One variable a prompt declares. With no required key it is required.
export interface PromptVariable { name: string; required?: boolean; default?: string; description?: string; [k: string]: unknown }

// One prompt version with its includes expanded, as GET /v1/prompts/{name} sends it (core.ResolvedPrompt).
export interface ResolvedPrompt {
  name: string; version: number; label?: string; type: string; text?: string; messages?: PromptMessage[];
  variables: PromptVariable[]; includes?: { name: string; version: number }[]; hash: string; [k: string]: unknown;
}

// What bobr.prompts.get asks for: a label (default production) or a version, never both, and the text or messages
// to use while bobr is down and nothing is cached.
export interface GetPromptOptions { label?: string; version?: number; fallback?: string | Message[] }

export interface PreloadOptions { label?: string } // default "production"
