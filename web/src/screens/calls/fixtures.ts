// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented calls for `pnpm demo`: about 40 calls over the last two hours, on the routes and prices
// of the registry's demo data (src/screens/registry/fixtures.ts). Every seventh call fell back after
// a failed first attempt, and one of them failed for good, its model having no other vendor; two
// more calls failed on every vendor of their route, and one answer hit the token limit. The support
// calls kept their text; one capture was cut to the size limit. Only fixtures mode loads this file.
import type { ApiRequest } from '../../api/client';
import type { CallRow, CaptureText, Usage } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';

type ErrorKind = NonNullable<CallRow['error_kind']>;

// A route entry: the vendor, its name for the model, and the tier (0 is the first).
type Entry = [vendor: string, vendorModel: string, tier: number];

interface Op { op: string; group: string; type: 'chat' | 'embedding' | 'rerank'; model: string; ms: number; route: Entry[]; sensitive?: boolean }

// Each operation's route, in the order the gateway tries it: its model's route in the registry, less
// what the operation rules out. support.reply needs zero retention, which fake-c does not offer;
// agents.plan sets its vendors to fake-c, then fake-a, one per tier.
const LARGE: Entry[] = [['fake-a', 'fake-a/large-1', 0], ['fake-b', 'large-1-b', 0]];
const OPS: Op[] = [
  { op: 'support.reply', group: 'support', type: 'chat', model: 'large-1', ms: 1500, route: LARGE },
  { op: 'search.embed', group: 'search', type: 'embedding', model: 'embed-1', ms: 90, route: [['fake-a', 'fake-a/embed-1', 0]] },
  { op: 'support.classify', group: 'support', type: 'chat', model: 'small-1', ms: 380, route: [['fake-b', 'small-1-b', 0], ['fake-a', 'fake-a/small-1', 1]] },
  { op: 'search.rerank', group: 'search', type: 'rerank', model: 'small-2', ms: 210, route: [['fake-a', 'fake-a/small-2', 0], ['fake-b', 'small-2-b', 0]] },
  { op: 'agents.plan', group: 'agents', type: 'chat', model: 'large-1', ms: 4800, route: [['fake-c', 'c-large-1', 0], ['fake-a', 'fake-a/large-1', 1]], sensitive: true },
  { op: 'support.reply', group: 'support', type: 'chat', model: 'large-1', ms: 1500, route: LARGE },
];

// Each model's price in the registry, in dollars per million tokens.
interface Price { input: number; cache_read?: number; cache_write?: number; reasoning?: number; output?: number }
const PRICES: Record<string, Price> = {
  'large-1': { input: 3, cache_write: 3.75, output: 15 },
  'small-1': { input: 0.2, cache_read: 0.05, output: 0.8 },
  'small-2': { input: 0.4, output: 1.6, reasoning: 2 },
  'embed-1': { input: 0.02 },
};

interface Failure { kind: ErrorKind; http?: number; ms: number; message: string }

const RATE_LIMIT: Failure = { kind: 'rate_limit', http: 429, ms: 180, message: 'Too many requests. Try again in 2 seconds.' };
const SERVER_ERROR: Failure = { kind: 'server_error', http: 503, ms: 420, message: 'The service is overloaded.' };
const EMPTY: Failure = { kind: 'empty_output', http: 200, ms: 900, message: '' };
const TIMEOUT: Failure = { kind: 'timeout', ms: 30000, message: '' };
const FALLBACKS = [RATE_LIMIT, SERVER_ERROR, EMPTY];

// Two calls failed on every vendor of their route.
const FAILED: Record<number, Failure[]> = { 12: [TIMEOUT, RATE_LIMIT], 28: [SERVER_ERROR, TIMEOUT] };

// Tenancy: three support.reply calls required zero retention (so their text was never kept), one ran
// on its tenant's own key, and one ran large-1 though its stored pick was small-2 (a stale pick).
const ZERO_RETENTION = new Set([11, 17, 23]);
const TENANT_PAID = 5;
const STALE_PICK = 18;
const CUT_OFF = 6;
const TRUNCATED = 30;
const COUNT = 40;
const NOW = Date.now();

const NONE: Usage = { input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0 };

const uuid = (n: number) => `0194a3c0-5e1d-7a00-8000-${n.toString(16).padStart(12, '0')}`;
const iso = (ms: number) => new Date(ms).toISOString();
const orderOf = (i: number) => 1040 + i * 3;

function usage(op: string, i: number): Usage {
  switch (op) {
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

// priced is an attempt's cost as bobr bills it: a cache price of 0 bills at input, and is then an
// estimate; reasoning at 0 bills at output; no usage costs 0 with source none.
function priced(model: string, u: Usage): Pick<CallRow, 'cost_usd' | 'cost_source'> {
  const p = PRICES[model];
  const read = u.cache_read_tokens ?? 0;
  const write = u.cache_write_tokens ?? 0;
  const think = u.reasoning_tokens ?? 0;
  const out = u.output_tokens ?? 0;
  if (!(u.input_tokens ?? 0) && !read && !write && !think && !out) return { cost_usd: 0, cost_source: 'none' };
  const usd = ((u.input_tokens ?? 0) * p.input + read * (p.cache_read || p.input) + write * (p.cache_write || p.input)
    + think * (p.reasoning || p.output || 0) + out * (p.output ?? 0)) / 1e6;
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

// failuresOf is call i's failed attempts, in route order: when there are as many as route entries,
// the call failed.
function failuresOf(i: number): Failure[] {
  if (FAILED[i]) return FAILED[i];
  return i % 7 === 2 ? [FALLBACKS[Math.floor(i / 7) % FALLBACKS.length]] : [];
}

// makeCall is call i's rows in attempt order; call 0 is the newest. Each attempt takes the next entry
// of the operation's route; a call whose route runs out ends on its last failure.
function makeCall(i: number): CallRow[] {
  const o = OPS[i % OPS.length];
  const id = uuid(i * 16 + 1);
  const u = usage(o.op, i);
  const reply = o.op === 'support.reply';
  const base: CallRow = {
    call_id: id, project: 'demo', operation: o.op, group: o.group, type: o.type, model: o.model, model_version: 3,
    variant: reply ? (i % 2 ? 'b' : 'a') : 'default', cache_status: 'off', trusted: true, source: 'gateway',
    ...(reply && { prompt_name: 'reply', prompt_version: i % 2 ? 8 : 7, tenant: i % 3 ? 'tenant-a' : 'tenant-b', entity: `ticket-${5200 + i}` }),
    ...(o.sensitive && { sensitive: true }),
    payer: i === TENANT_PAID ? 'tenant' : 'operator',
    ...(i === TENANT_PAID && { tenant_key_id: 'tk_demo00000000000000000000000' }),
    ...(ZERO_RETENTION.has(i) && { privacy: 'zdr', privacy_met: true, sensitive: true }),
    ...(i === STALE_PICK && { picked: 'small-2' }),
  };
  let t = NOW - (i * 180 + ((i * 37) % 120) + 20) * 1000;
  const rows: CallRow[] = [];
  const failures = failuresOf(i).slice(0, o.route.length);
  const attempts = Math.min(failures.length + 1, o.route.length);

  for (let n = 0; n < attempts; n++) {
    const [vendor, vendorModel, tier] = o.route[n];
    const attempt: CallRow = {
      ...base, id: n ? uuid(i * 16 + 1 + n) : id, attempt: n + 1, started_at: iso(t), vendor, vendor_model: vendorModel, tier,
      ...(n > 0 && { fell_back: true }),
    };
    const f = failures[n];
    if (f) {
      // An empty answer is billed for its input; any other failure has no usage.
      const billed = f.kind === 'empty_output' ? { ...NONE, input_tokens: u.input_tokens } : NONE;
      rows.push({
        ...attempt, status: 'error', error_kind: f.kind, ...(f.http && { http_status: f.http }), ...(f.message && { error_message: f.message }),
        usage: withRaw(vendor, billed), ...priced(o.model, billed), latency_ms: f.ms,
      });
      t += f.ms + 40;
      continue;
    }
    const done = i === CUT_OFF ? { ...u, output_tokens: 512 } : u;
    rows.push({
      ...attempt, status: 'ok', usage: withRaw(vendor, done), ...priced(o.model, done), latency_ms: o.ms + ((i * 97) % Math.ceil(o.ms * 0.6)),
      ...(o.type === 'chat' && { finish_reason: i === CUT_OFF ? 'length' : 'stop' }),
      ...(o.group === 'support' && !ZERO_RETENTION.has(i) && { has_capture: true }),
    });
  }
  return rows;
}

// captureOf is the text a support call kept: bobr's canonical request and response as JSON.
function captureOf(i: number, rows: CallRow[]): (CaptureText & { truncated: boolean }) | undefined {
  const last = rows[rows.length - 1];
  if (!last.has_capture) return undefined;
  const order = orderOf(i);
  const question = `Hi, where is my order ${order}? It was due yesterday.`;
  const answer = (text: string) => JSON.stringify({
    id: `resp-${i}`, vendor_model: last.vendor_model, content: [{ type: 'text', text }], finish_reason: last.finish_reason, usage: last.usage,
  });
  if (last.operation === 'support.classify') {
    return {
      request: JSON.stringify({
        system: [{ type: 'text', text: 'Label the message: billing, shipping or other. Answer with the label only.' }],
        messages: [{ role: 'user', content: [{ type: 'text', text: question }] }],
        max_tokens: 8,
      }),
      response: answer('shipping'),
      truncated: false,
    };
  }
  const tool = `call-${i}`;
  const request = JSON.stringify({
    system: [{ type: 'text', text: 'You answer questions about orders. Be brief and specific, and look an order up before you answer.' }],
    messages: [
      { role: 'user', content: [{ type: 'text', text: question }] },
      {
        role: 'assistant',
        content: [{ type: 'thinking', text: `The customer asks about order ${order}. Look it up first, then say when it arrives.` }],
        tool_calls: [{ id: tool, name: 'lookup_order', arguments: { id: order } }],
      },
      { role: 'tool', tool_call_id: tool, content: [{ type: 'tool_result', tool_call_id: tool, text: JSON.stringify({ id: order, status: 'shipped', shipped: 'yesterday', arrives: 'Thursday' }) }] },
    ],
    max_tokens: 512,
  });
  const reply = i === CUT_OFF
    ? `Order ${order} shipped yesterday and arrives on Thursday. You will get a tracking link by email, and if the parcel is not`
    : `Order ${order} shipped yesterday and arrives on Thursday. You will get a tracking link by email today.`;
  if (i === TRUNCATED) return { request: request.slice(0, 360), response: answer(reply), truncated: true };
  return { request, response: answer(reply), truncated: false };
}

const CALLS: CallRow[][] = Array.from({ length: COUNT }, (_, i) => makeCall(i));
const BY_ID = new Map(CALLS.map((rows) => [rows[0].call_id!, rows]));
const CAPTURES = new Map(CALLS.map((rows, i) => [rows[0].call_id!, captureOf(i, rows)]));
const ROWS = CALLS.flat().sort((a, b) => Date.parse(b.started_at!) - Date.parse(a.started_at!));

const EXACT = ['operation', 'group', 'model', 'vendor', 'status', 'tenant', 'payer'] as const;

// listCalls answers GET /admin/v1/calls: newest first, with the API's filters, limit and cursor (an index).
function listCalls(req: ApiRequest) {
  const q = req.query;
  let rows = ROWS;
  for (const k of EXACT) {
    const v = q.get(k);
    if (v) rows = rows.filter((r) => r[k] === v);
  }
  const tier = q.get('tier');
  if (tier) rows = rows.filter((r) => r.tier === Number(tier));
  const since = q.get('since');
  if (since) rows = rows.filter((r) => Date.parse(r.started_at!) >= Date.parse(since));
  const until = q.get('until');
  if (until) rows = rows.filter((r) => Date.parse(r.started_at!) < Date.parse(until));
  const limit = Math.min(Number(q.get('limit') || 50), 500);
  const from = Number(q.get('cursor') || 0);
  return { body: { calls: rows.slice(from, from + limit), next_cursor: from + limit < rows.length ? String(from + limit) : '' } };
}

const notFound = (message: string) => ({ status: 404, body: { error: { code: 'not_found', message } } });

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/calls', reply: listCalls },
  {
    method: 'GET',
    path: /^\/admin\/v1\/calls\/([^/]+)$/,
    reply: (_req, m) => {
      const rows = BY_ID.get(decodeURIComponent(m![1]).toLowerCase());
      return rows ? { body: { call_id: rows[0].call_id, attempts: rows } } : notFound('no call with this id');
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/calls\/([^/]+)\/capture$/,
    reply: (_req, m) => {
      const c = CAPTURES.get(decodeURIComponent(m![1]).toLowerCase());
      return c ? { body: c } : notFound('no capture for this call');
    },
  },
];
