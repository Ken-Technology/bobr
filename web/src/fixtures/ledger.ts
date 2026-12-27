// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's ledger: every call of the invented project (./demo.ts), one row an attempt, as GET /admin/v1/calls
// answers a row. The call list lists these rows, the spend report and the analytics query add them up, a trace
// holds the rows with its id, and a batch job the rows with its job id, so no two pages can disagree.
//
// The ledger has two parts. The history is made from the table for any slot of any day, three slots a minute:
// about 70 calls an hour through the gateway, more by day than by night and fewer on a weekend, each by a caller
// the table names for its operation while that caller's key lives, and a few rows ingested from the spans of apps
// that call their vendor themselves. The same slot always holds the same calls. The fixed rows are the ones a
// screen's fixtures wrote by hand and registered here: the newest two hours of calls (src/screens/calls/fixtures.ts), the model calls of the
// demo's traces, the calls of its batch jobs. Where fixed rows replace a stretch of time, the history leaves it out.
//
// The ledger stops at ledgerNow(): the moment the page loaded, so two pages opened minutes apart count the same
// calls. Only fixtures mode and tests import this file.
import type { CallRow, Usage } from '../api/types';
import { blockLimit, contextOf, DEMO_OPS, type DemoOp, ENTRY_PRICES, livesFrom, livesUntil, PRICES, TENANT_KEYS, TENANTS } from './demo';

type ErrorKind = NonNullable<CallRow['error_kind']>;

const HOUR = 3_600_000;
const DAY = 24 * HOUR;

// BORN is when the demo's project stops: the moment this file loaded.
export const BORN = Date.now();

// ledgerNow is the time the ledger is read at: BORN for as long as the page lives, or the moment after the last
// call that arrived since (touch), and the clock itself when a test has moved it away from BORN.
let reached = BORN;
export function ledgerNow(): number {
  const since = Date.now() - BORN;
  return since >= 0 && since < 12 * HOUR ? reached : Date.now();
}

// touch moves the ledger's end to just past t: a call arrived then, while the page lived.
export function touch(t: number): void {
  reached = Math.max(reached, t + 1);
}

export interface Failure { kind: ErrorKind; http?: number; ms: number; message: string }

export const RATE_LIMIT: Failure = { kind: 'rate_limit', http: 429, ms: 180, message: 'Too many requests. Try again in 2 seconds.' };
export const SERVER_ERROR: Failure = { kind: 'server_error', http: 503, ms: 420, message: 'The service is overloaded.' };
export const EMPTY: Failure = { kind: 'empty_output', http: 200, ms: 900, message: '' };
export const TIMEOUT: Failure = { kind: 'timeout', ms: 30000, message: '' };
// Two failures no other vendor would answer differently: the route stops at them.
export const BAD_REQUEST: Failure = { kind: 'bad_request', http: 400, ms: 60, message: 'The request names a tool the model does not have.' };
export const TOO_LONG: Failure = { kind: 'context_length', http: 400, ms: 90, message: 'The prompt is longer than the model takes.' };
export const FALLBACKS = [RATE_LIMIT, SERVER_ERROR, EMPTY];

export const NONE: Usage = { input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0 };

const iso = (ms: number) => new Date(ms).toISOString();

// usage is the tokens of call i of an operation.
export function usage(op: string, i: number): Usage {
  switch (op) {
    case 'support.draft':
      return { ...NONE, input_tokens: 900 + ((i * 43) % 500), output_tokens: 140 + ((i * 31) % 120) };
    case 'billing.note':
      return { ...NONE, input_tokens: 1300 + ((i * 71) % 800), cache_read_tokens: i % 2 ? 900 : 0, output_tokens: 90 + ((i * 23) % 80) };
    case 'lead.fit':
      return { ...NONE, input_tokens: 620 + ((i * 19) % 240), output_tokens: 24 };
    case 'support.reply':
      return { ...NONE, input_tokens: 1400 + ((i * 53) % 700), cache_read_tokens: i % 2 ? 1920 : 0, output_tokens: 180 + ((i * 29) % 160), reasoning_tokens: 300 + ((i * 41) % 500) };
    case 'support.classify':
      return { ...NONE, input_tokens: 380 + ((i * 17) % 90), output_tokens: 4 };
    case 'search.embed':
      return { ...NONE, input_tokens: 2400 + ((i * 131) % 2600) };
    case 'search.rerank':
      return { ...NONE, input_tokens: 2100 + ((i * 47) % 600) };
    default:
      return { ...NONE, input_tokens: 4800 + ((i * 61) % 900), cache_read_tokens: 3000, cache_write_tokens: i % 3 ? 0 : 1200, output_tokens: 700 + ((i * 37) % 300), reasoning_tokens: 1400 };
  }
}

// priced is an attempt's cost as bobr bills it: a cache price of 0 bills at input, and is then an estimate;
// reasoning at 0 bills at output; no usage, or a model with no price, costs 0 with source none. With vendor, the
// price is the one that vendor's route entry carries, where it has its own.
export function priced(model: string, u: Usage, vendor?: string): Pick<CallRow, 'cost_usd' | 'cost_source'> {
  const p = (vendor && ENTRY_PRICES[`${model}@${vendor}`]) || PRICES[model];
  const read = u.cache_read_tokens ?? 0;
  const write = u.cache_write_tokens ?? 0;
  const long = u.cache_write_long_tokens ?? 0;
  const think = u.reasoning_tokens ?? 0;
  const out = u.output_tokens ?? 0;
  if (!p || (!(u.input_tokens ?? 0) && !read && !write && !long && !think && !out)) return { cost_usd: 0, cost_source: 'none' };
  const usd = ((u.input_tokens ?? 0) * p.input + read * (p.cache_read || p.input) + write * (p.cache_write || p.input)
    + long * (p.cache_write_long || p.cache_write || p.input) + think * (p.reasoning || p.output || 0) + out * (p.output ?? 0)) / 1e6;
  const estimate = (read > 0 && !p.cache_read) || (write > 0 && !p.cache_write);
  return { cost_usd: Math.round(usd * 1e9) / 1e9, cost_source: estimate ? 'estimate' : 'price_table' };
}

// raw is the usage object a vendor in OpenAI's shape sends.
function raw(u: Usage): Usage['raw'] {
  return {
    prompt_tokens: (u.input_tokens ?? 0) + (u.cache_read_tokens ?? 0),
    completion_tokens: (u.output_tokens ?? 0) + (u.reasoning_tokens ?? 0),
    prompt_tokens_details: { cached_tokens: u.cache_read_tokens ?? 0 },
    completion_tokens_details: { reasoning_tokens: u.reasoning_tokens ?? 0 },
  };
}

function withRaw(vendor: string, u: Usage): Usage {
  return vendor === 'fake-a' && u.input_tokens ? { ...u, raw: raw(u) } : u;
}

// A Plan is one gateway call before its rows are written: which call of which operation, by whom, when, what
// failed on the way and what was particular about it. n is the number its tokens and times vary with.
export interface Plan {
  n: number;
  op: DemoOp;
  id: (attempt: number) => string; // the row id of an attempt, the first being 0: the call's id
  t: number;
  caller: string;
  traceId: string;
  failures: Failure[]; // in attempt order: as many as the call has attempts, and the call failed
  retried?: boolean; // the first route entry was tried again after its failure, before any other
  stopped?: boolean; // the route stopped at the last failure: no other vendor was tried
  cache: NonNullable<CallRow['cache_status']>;
  low?: boolean; // on the low-thinking arm of the experiment
  tenant?: string;
  entity?: string;
  tenantKey?: string; // the tenant's own key that paid
  picked?: string; // the stored pick the operation no longer allows
  cutOff?: boolean; // the answer hit the token limit
  callerLow?: boolean; // the caller asked for low thinking itself
  longWrite?: number; // tokens written to the long cache
}

// buildCall is a planned call's rows in attempt order. Each attempt takes the next entry of the operation's route,
// after a second try of the first entry when the call retried; a call whose route runs out, or stops, ends on its
// last failure. support.reply runs the experiment reply-thinking and its
// prompt's production version, names its tenant and requires zero retention, which makes the call sensitive. The
// chat calls of support.reply ask large-1 for its registry level, medium (low on the low-thinking arm), and
// agents.plan's ask for high. A coding agent's call carries its context: that many times the operation's usual
// tokens, and it takes twice as long.
export function buildCall(p: Plan): CallRow[] {
  const o = p.op;
  const id = p.id(0);
  const reply = o.op === 'support.reply';
  const times = contextOf(o, p.caller);
  const plain = times === 1 ? usage(o.op, p.n) : Object.fromEntries(Object.entries(usage(o.op, p.n)).map(([k, v]) => [k, (v as number) * times])) as Usage;
  const u = { ...plain, ...(p.low && { reasoning_tokens: 120 + ((p.n * 41) % 200) }), ...(p.longWrite && { cache_write_long_tokens: p.longWrite }) };
  const thinking = reply ? (p.low ? 'low' : 'medium') : o.op === 'agents.plan' ? 'high' : undefined;
  const base: CallRow = {
    call_id: id, project: 'demo', operation: o.op, group: o.group, type: o.type, model: o.model, model_version: 3,
    variant: p.low ? 'low-thinking' : 'default', cache_status: 'off', trusted: true, source: 'gateway', trace_id: p.traceId, caller: p.caller,
    ...(o.stream && { stream: true }),
    ...(reply && {
      prompt_name: 'support/reply-system', prompt_version: 1, tenant: p.tenant, entity: p.entity, privacy: 'zdr', privacy_met: true, sensitive: true,
    }),
    ...(o.sensitive && { sensitive: true }),
    ...(thinking && { thinking_asked: thinking, thinking_sent: thinking }),
    ...(p.callerLow && { thinking_caller: 'low' }),
    payer: p.tenantKey ? 'tenant' : 'operator',
    ...(p.tenantKey && { tenant_key_id: p.tenantKey }),
    ...(p.picked && { picked: p.picked }),
  };
  let t = p.t;
  const rows: CallRow[] = [];
  const again = p.retried ? 1 : 0;
  const attempts = p.stopped ? p.failures.length : Math.min(p.failures.length + 1, o.route.length + again);

  for (let n = 0; n < attempts; n++) {
    const [vendor, vendorModel, tier] = o.route[Math.max(0, n - again)];
    const attempt: CallRow = {
      ...base, id: p.id(n), attempt: n + 1, started_at: iso(t), vendor, vendor_model: vendorModel, tier, cache_status: p.cache,
      ...(n > 0 && { fell_back: true }),
    };
    const f = p.failures[n];
    if (f) {
      // An empty answer is billed for its input; any other failure has no usage.
      const billed = f.kind === 'empty_output' ? { ...NONE, input_tokens: u.input_tokens } : NONE;
      rows.push({
        ...attempt, status: 'error', error_kind: f.kind, ...(f.http && { http_status: f.http }), ...(f.message && { error_message: f.message }),
        usage: withRaw(vendor, billed), ...priced(o.model, billed, vendor), latency_ms: f.ms,
      });
      t += f.ms + 40;
      continue;
    }
    // A cache hit asked no vendor: no tokens, no cost, a few milliseconds.
    const hit = p.cache === 'hit';
    const done = hit ? NONE : p.cutOff ? { ...u, output_tokens: 512 } : u;
    const ms = hit ? 4 + (p.n % 5) : (o.ms + ((p.n * 97) % Math.ceil(o.ms * 0.6))) * (times > 1 ? 2 : 1);
    rows.push({
      ...attempt, status: 'ok', usage: withRaw(vendor, done), ...priced(o.model, done, vendor), latency_ms: ms,
      ...(o.stream && { ttft_ms: Math.min(ms, 240 + ((p.n * 67) % 520)) }),
      ...(o.type === 'chat' && { finish_reason: p.cutOff ? 'length' : 'stop' }),
      ...(o.op === 'support.classify' && { has_capture: true }),
    });
  }
  return rows;
}

// ingestedRow is a row ingest took in from the OTLP span of an app that calls its vendor directly: untrusted, in
// the group unsorted, under an operation name the registry does not know, with no caller.
export function ingestedRow(o: { id: string; op: string; type: 'chat' | 'embedding'; model: string; t: number; traceId: string; n: number; failure?: Failure;
  usage?: Usage; ms?: number; vendor?: string }): CallRow {
  const { type, model, n, failure } = o;
  const u = o.usage ?? (failure ? NONE : type === 'chat' ? { ...NONE, input_tokens: 900 + n * 70, output_tokens: 160 + n * 9 } : { ...NONE, input_tokens: 1200 + n * 40 });
  const ms = o.ms ?? (failure ? failure.ms : type === 'chat' ? 1300 + n * 110 : 70 + n * 4);
  const vendor = o.vendor ?? 'fake-a';
  return {
    id: o.id, call_id: o.id, project: 'demo', operation: o.op, group: 'unsorted', type, model, model_version: 0,
    variant: 'default', vendor, vendor_model: `${vendor}/${model}`, tier: 0, attempt: 1, started_at: iso(o.t),
    source: 'otel', trusted: false, cache_status: 'off', payer: 'operator', trace_id: o.traceId,
    usage: u, ...priced(model, u, vendor), latency_ms: ms,
    ...(failure
      ? { status: 'error', error_kind: failure.kind, http_status: failure.http }
      : { status: 'ok', ...(type === 'chat' && { finish_reason: 'stop', stream: true, ttft_ms: 310 + n * 40 }) }),
  };
}

// An Entry is one row of the ledger with what adding it up needs: its start, whether it is the last attempt of its
// call, how many attempts the call took, and how long the whole call took.
export interface Entry { t: number; row: CallRow; last: boolean; attempts: number; callMs: number }

// entriesOf reads the rows of whole calls as entries: the rows of one call share its call_id.
export function entriesOf(rows: CallRow[]): Entry[] {
  const calls = new Map<string, CallRow[]>();
  for (const r of rows) calls.set(r.call_id!, [...(calls.get(r.call_id!) ?? []), r]);
  const out: Entry[] = [];
  for (const group of calls.values()) {
    const sorted = group.slice().sort((a, b) => (a.attempt ?? 0) - (b.attempt ?? 0));
    const first = Date.parse(sorted[0].started_at!);
    const final = sorted[sorted.length - 1];
    const callMs = Date.parse(final.started_at!) + (final.latency_ms ?? 0) - first;
    for (const row of sorted) out.push({ t: Date.parse(row.started_at!), row, last: row === final, attempts: sorted.length, callMs });
  }
  return out;
}

// The fixed rows, by who registered them, and the stretches of time they replace in the history.
const fixed = new Map<string, Entry[]>();
const gaps = new Map<string, [from: number, to: number]>();
let fixedSorted: Entry[] | undefined;
let fixedByHour: Map<number, Entry[]> | undefined;

// setFixed registers owner's hand-written rows, in place of any it registered before. replaces is a stretch of
// time the history leaves to these rows.
export function setFixed(owner: string, rows: CallRow[], replaces?: [from: number, to: number]): void {
  fixed.set(owner, entriesOf(rows));
  if (replaces) gaps.set(owner, replaces);
  fixedSorted = undefined;
  fixedByHour = undefined;
}

// fixedEntries is every registered row, oldest first.
function fixedEntries(): Entry[] {
  fixedSorted ??= [...fixed.values()].flat().sort((a, b) => a.t - b.t);
  return fixedSorted;
}

// fixedIn is the registered rows of the hour h, oldest first.
function fixedIn(h: number): Entry[] {
  if (!fixedByHour) {
    fixedByHour = new Map();
    for (const e of fixedEntries()) {
      const at = Math.floor(e.t / HOUR);
      fixedByHour.set(at, [...(fixedByHour.get(at) ?? []), e]);
    }
  }
  return fixedByHour.get(h) ?? [];
}

const inGap = (t: number) => [...gaps.values()].some(([from, to]) => t >= from && t <= to);

// rnd is a number from 0 up to 1 that slot k always draws for salt.
function rnd(k: number, salt: number): number {
  let x = (k ^ Math.imul(salt, 0x9e3779b1)) >>> 0;
  x = Math.imul(x ^ (x >>> 16), 0x85ebca6b);
  x = Math.imul(x ^ (x >>> 13), 0xc2b2ae35);
  return ((x ^ (x >>> 16)) >>> 0) / 4294967296;
}

// A slot is a third of a minute: it holds at most one gateway call, and at most one app request's ingested rows.
const SLOT = 20_000;
const SLOTS = HOUR / SLOT; // the slots of an hour
const hex12 = (n: number) => n.toString(16).padStart(12, '0');
// The ids of the history's rows and traces hold their slot, so a row or a trace is found by its id alone. They
// stay clear of the hand-written rows' ids.
const GATEWAY_ID = '0194a3c1-5e1d-7a00-8000-';
const OTEL_ID = '0194a3c2-5e1d-7a00-8000-';
const GATEWAY_TRACE = '4bf92f3577b34da6a3ce';
const OTEL_TRACE = '0af7651916cd43dd8448';
const FAR = 0x100000000; // added to a slot in a trace id, past any hand-written trace's number

// busy is the share of an hour's slots that hold a call at t: more by day, fewer on a weekend.
function busy(t: number): number {
  const d = new Date(t);
  const weekend = d.getUTCDay() === 0 || d.getUTCDay() === 6;
  return 0.42 * (1 + 0.6 * Math.sin((2 * Math.PI * (d.getUTCHours() - 9)) / 24)) * (weekend ? 0.62 : 1);
}

// among picks one of the weighted choices by a number from 0 up to 1.
function among<T>(choices: readonly (readonly [T, number])[], at: number): T {
  const total = choices.reduce((a, [, w]) => a + w, 0);
  let left = at * total;
  for (const [value, w] of choices) {
    if ((left -= w) < 0) return value;
  }
  return choices[choices.length - 1][0];
}

const OP_WEIGHTS = DEMO_OPS.map((o) => [o, o.weight] as const);

// pick is who calls what in slot k, or undefined for a slot with no gateway call.
function pick(k: number): { op: DemoOp; caller: string; t: number } | undefined {
  const t = k * SLOT + Math.floor(rnd(k, 10) * (SLOT - 3000));
  if (rnd(k, 1) >= busy(t)) return undefined;
  const op = among(OP_WEIGHTS, rnd(k, 2));
  return { op, caller: among(op.callers.map(([name, share]) => [name, share] as const), rnd(k, 3)), t };
}

// The failures of a call no vendor answered, in attempt order: as many of them as the call has attempts.
const FAILED_OUT: Failure[][] = [[TIMEOUT, RATE_LIMIT, SERVER_ERROR], [SERVER_ERROR, TIMEOUT, RATE_LIMIT], [RATE_LIMIT, SERVER_ERROR, SERVER_ERROR]];

// planOf is the gateway call of slot k, at now: none when the slot holds no call or its caller's key does not live
// then. About one call in forty fails for good: most at a request its vendor refuses as it is, where the route
// stops, the rest on every vendor of its route. One in thirty more is answered on its second attempt, after a
// failed first: by the same vendor tried again, when the route has no other or, two times in five, after a rate
// limit or an overload; else by the next vendor of the route, and one time in four by the one after that, in the
// next tier, where the route has three. A third of the calls an operation caches are hits; a few short answers are
// cut at the token limit. A tenant's key pays its share of the tenant's calls on its vendor
// from the day after it was stored.
function planOf(k: number, now: number): Plan | undefined {
  const who = pick(k);
  if (!who) return undefined;
  const { op, caller, t } = who;
  if (t < livesFrom(caller, now) || t >= livesUntil(caller, now)) return undefined;
  const fails = rnd(k, 6);
  const stopped = fails < 0.017;
  const first = FALLBACKS[Math.floor(rnd(k, 7) * FALLBACKS.length)];
  const retried = fails >= 0.024 && fails < 0.057 && (op.route.length === 1 || (first !== EMPTY && rnd(k, 12) < 0.4));
  const failures = stopped ? [op.type === 'chat' && rnd(k, 7) < 0.5 ? TOO_LONG : BAD_REQUEST]
    : fails < 0.024 ? FAILED_OUT[Math.floor(rnd(k, 7) * FAILED_OUT.length)].slice(0, op.route.length)
      : fails >= 0.057 ? [] : !retried && op.route.length > 2 && rnd(k, 13) < 0.25 ? [first, SERVER_ERROR] : [first];
  const answered = op.route[Math.min(Math.max(0, failures.length - (retried ? 1 : 0)), op.route.length - 1)][0];
  const reply = op.op === 'support.reply';
  const tenant = reply ? among(TENANTS, rnd(k, 4)) : undefined;
  const key = TENANT_KEYS.find((x) => x.tenant === tenant && x.vendor === answered);
  const paid = key && t >= (Math.floor((now - key.days * DAY) / DAY) + 1) * DAY && rnd(k, 11) < key.share;
  return {
    n: k % 100_000, op, t, caller, id: (n) => `${GATEWAY_ID}${hex12(k * 16 + 1 + n)}`, traceId: `${GATEWAY_TRACE}${hex12(FAR + k)}`,
    failures, ...(retried && { retried }), ...(stopped && { stopped }),
    cache: !op.cached ? 'off' : !failures.length && rnd(k, 8) < 0.3 ? 'hit' : 'miss',
    low: reply && rnd(k, 5) < 0.2, tenant, ...(reply && { entity: `ticket-${5200 + (k % 9000)}` }),
    ...(paid && { tenantKey: key.id }),
    cutOff: op.type === 'chat' && contextOf(op, caller) === 1 && rnd(k, 9) < 0.015,
    ...(op.op === 'agents.plan' && k % 5 === 0 && { longWrite: 600 }),
  };
}

// otelOf is the rows ingested in slot k: mostly none. shop-api's chat calls, one in ten of them on a model the
// registry has no price for, a few of them refused, its searches' embeddings, and docs-bot's titles and its
// embedding and answer of one question, which share a trace, the embedding a second first.
function otelOf(k: number): CallRow[] {
  const t = k * SLOT + Math.floor(rnd(k, 22) * (SLOT - 3000));
  if (rnd(k, 20) >= busy(t) * 0.12) return [];
  const kind = rnd(k, 21);
  const row = (n: number, op: string, type: 'chat' | 'embedding', model: string, at: number, failure?: Failure) =>
    ingestedRow({ id: `${OTEL_ID}${hex12(k * 16 + n)}`, op, type, model, t: at, traceId: `${OTEL_TRACE}${hex12(FAR + k)}`, n: k % 6, failure });
  if (kind < 0.3) return [row(0, 'docs-bot.embeddings', 'embedding', 'embed-1', t), row(1, 'docs-bot.answer', 'chat', 'large-1', t + 1000)];
  if (kind < 0.35) return [row(0, 'shop-api.chat', 'chat', 'large-1', t, RATE_LIMIT)];
  if (kind < 0.47) return [row(0, 'shop-api.search', 'embedding', 'embed-1', t)];
  if (kind < 0.57) return [row(0, 'docs-bot.titles', 'chat', 'small-1', t)];
  return [row(0, 'shop-api.chat', 'chat', kind < 0.67 ? 'edge-1' : 'large-1', t)];
}

// blockedAt is when a caller's calls stopped in the month that starts at month: the start of the call that took
// its spend over the quota that blocks it. Infinity while it is under, and for a caller no quota blocks.
const stops = new Map<string, number>();
function blockedAt(caller: string, month: number, now: number): number {
  const limit = blockLimit(caller);
  if (limit === undefined) return Infinity;
  const id = `${caller} ${month} ${Math.floor(now / DAY)}`;
  const known = stops.get(id);
  if (known !== undefined) return known;
  let spent = 0;
  let at = Infinity;
  const end = Date.UTC(new Date(month).getUTCFullYear(), new Date(month).getUTCMonth() + 1, 1);
  for (let k = Math.ceil(month / SLOT); k * SLOT < end && at === Infinity; k++) {
    if (pick(k)?.caller !== caller) continue;
    const p = planOf(k, now);
    if (!p || p.tenantKey) continue;
    spent += buildCall(p).reduce((a, r) => a + (r.cost_usd ?? 0), 0);
    if (spent >= limit) at = p.t;
  }
  stops.set(id, at);
  return at;
}

const monthOf = (t: number) => Date.UTC(new Date(t).getUTCFullYear(), new Date(t).getUTCMonth(), 1);

// The history by hour, as it reads on one day: a key's life is counted in days from now, so another day reads
// another history.
const hours = new Map<number, Entry[]>();
let hoursDay = -1;
const KEPT_HOURS = 1200;

// historyOf is the history's rows of the hour that starts at h * HOUR, oldest first.
function historyOf(h: number, now: number): Entry[] {
  const day = Math.floor(now / DAY);
  if (day !== hoursDay) {
    hours.clear();
    hoursDay = day;
  }
  let out = hours.get(h);
  if (out) return out;
  const rows: CallRow[] = [];
  for (let k = h * SLOTS; k < (h + 1) * SLOTS; k++) {
    const p = planOf(k, now);
    if (p && p.t <= blockedAt(p.caller, monthOf(p.t), now)) rows.push(...buildCall(p));
    rows.push(...otelOf(k));
  }
  out = entriesOf(rows).sort((a, b) => a.t - b.t);
  if (hours.size >= KEPT_HOURS) hours.delete(hours.keys().next().value!);
  hours.set(h, out);
  return out;
}

// hourOf is every row of the hour h that exists at now, oldest first: the history outside the stretches fixed rows
// replace, and the fixed rows.
function hourOf(h: number, now: number): Entry[] {
  const out = historyOf(h, now).filter((e) => e.t < now && !inGap(e.t));
  const own = fixedIn(h).filter((e) => e.t < now);
  return own.length ? [...out, ...own].sort((a, b) => a.t - b.t) : out;
}

// scan visits every row that started in [since, until) and before now.
export function scan(since: number, until: number, now: number, visit: (e: Entry) => void): void {
  const end = Math.min(until, now);
  for (let h = Math.floor(since / HOUR); h * HOUR < end; h++) {
    for (const e of hourOf(h, now)) if (e.t >= since && e.t < end) visit(e);
  }
}

// LOOKBACK is how far back a list with no since reads.
const LOOKBACK = 45 * DAY;

// page is one page of the rows a list asks for, newest first: those test passes that started in [since, until)
// and before now, limit of them from cursor on. next is the cursor of the page after, '' when there is none.
// With only, the rows are looked for among those alone (a job's, a trace's): no hour is read.
export function page(o: { since?: number; until?: number; now: number; limit: number; cursor?: string; test: (r: CallRow) => boolean; only?: CallRow[] }):
  { rows: CallRow[]; next: string } {
  const end = Math.min(o.until ?? Infinity, o.now);
  const start = o.since ?? o.now - LOOKBACK;
  if (o.only) {
    const all = o.only.filter((r) => Date.parse(r.started_at!) >= start && Date.parse(r.started_at!) < end && o.test(r))
      .sort((a, b) => Date.parse(b.started_at!) - Date.parse(a.started_at!));
    const from = Number(o.cursor || 0);
    return { rows: all.slice(from, from + o.limit), next: from + o.limit < all.length ? String(from + o.limit) : '' };
  }
  const [hour, skip] = o.cursor ? o.cursor.split('.').map(Number) : [Math.floor((end - 1) / HOUR), 0];
  const rows: CallRow[] = [];
  for (let h = hour; (h + 1) * HOUR > start; h--) {
    const entries = hourOf(h, o.now);
    for (let i = entries.length - 1 - (h === hour ? skip : 0); i >= 0; i--) {
      const e = entries[i];
      if (e.t < start || e.t >= end || !o.test(e.row)) continue;
      // One more than the page holds says there is a next page, which starts at this row.
      if (rows.length === o.limit) return { rows, next: `${h}.${entries.length - 1 - i}` };
      rows.push(e.row);
    }
  }
  return { rows, next: '' };
}

// slotOf is the slot a history id or trace id holds, or undefined for any other id.
function slotOf(id: string): { k: number; otel: boolean } | undefined {
  for (const [prefix, otel, shift] of [[GATEWAY_ID, false, 0], [OTEL_ID, true, 0], [GATEWAY_TRACE, false, FAR], [OTEL_TRACE, true, FAR]] as const) {
    if (!id.startsWith(prefix) || id.length !== prefix.length + 12) continue;
    const n = parseInt(id.slice(prefix.length), 16) - shift;
    if (Number.isNaN(n) || n < 0) continue;
    return { k: shift ? n : Math.floor(n / 16), otel };
  }
  return undefined;
}

// historyRows is the history's rows of slot k that exist at now. A later attempt of its call may start after the
// slot ends, so a row is the slot's by its id.
function historyRows(k: number, now: number): CallRow[] {
  if (k * SLOT >= now) return [];
  return historyOf(Math.floor(k / SLOTS), now).filter((e) => e.t < now && !inGap(e.t) && slotOf(e.row.id!)?.k === k).map((e) => e.row);
}

// rowsOfCall is a call's rows in attempt order, or none when no call has the id.
export function rowsOfCall(callId: string, now = ledgerNow()): CallRow[] {
  const own = fixedEntries().filter((e) => e.t < now && e.row.call_id === callId).map((e) => e.row);
  const at = own.length ? undefined : slotOf(callId);
  const rows = at ? historyRows(at.k, now).filter((r) => r.call_id === callId) : own;
  return rows.sort((a, b) => (a.attempt ?? 0) - (b.attempt ?? 0));
}

// rowsOfTrace is every row with the trace id, newest first.
export function rowsOfTrace(traceId: string, now = ledgerNow()): CallRow[] {
  const own = fixedEntries().filter((e) => e.t < now && e.row.trace_id === traceId).map((e) => e.row);
  const at = own.length ? undefined : slotOf(traceId);
  const rows = at ? historyRows(at.k, now).filter((r) => r.trace_id === traceId) : own;
  return rows.sort((a, b) => Date.parse(b.started_at!) - Date.parse(a.started_at!));
}

// fixedRows is the registered rows that pass test and exist at now.
export function fixedRows(test: (r: CallRow) => boolean, now = ledgerNow()): CallRow[] {
  return fixedEntries().filter((e) => e.t < now && test(e.row)).map((e) => e.row);
}

// calls is whether caller can have a row at all: a caller of the table, or of a registered row. A list that asks
// for another caller's calls has none, and reads no hour to find that out.
export function calls(caller: string): boolean {
  return DEMO_OPS.some((o) => o.callers.some(([name]) => name === caller)) || fixedEntries().some((e) => e.row.caller === caller);
}

// lastCallOf is the start of caller's newest call at now, looking back as far as a list does, or undefined.
export function lastCallOf(caller: string, now = ledgerNow()): string | undefined {
  if (!calls(caller)) return undefined;
  return page({ now, limit: 1, test: (r) => r.caller === caller }).rows[0]?.started_at;
}

// fieldOf is a row's value for a key of the filter grammar or a dimension of a query, as text.
export function fieldOf(r: CallRow, key: string): string {
  const u = r.usage ?? {};
  switch (key) {
    case 'cost': return String(r.cost_usd ?? 0);
    case 'latency': return String(r.latency_ms ?? 0);
    case 'ttft': return String(r.ttft_ms ?? 0);
    case 'tokens':
      return String((u.input_tokens ?? 0) + (u.cache_read_tokens ?? 0) + (u.cache_write_tokens ?? 0) + (u.cache_write_long_tokens ?? 0)
        + (u.reasoning_tokens ?? 0) + (u.output_tokens ?? 0));
    case 'prompt': return r.prompt_name ? `${r.prompt_name}@${r.prompt_version}` : '';
    case 'tagged': return String(!!r.run);
    case 'stream': case 'trusted': return String(!!r[key]);
    case 'family': return r.family ?? (r.model ?? '').split('-')[0];
    default: return String((r as Record<string, unknown>)[key] ?? '');
  }
}
