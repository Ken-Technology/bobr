// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented calls for `pnpm demo`: about 40 calls over the last two hours, on the routes and prices
// of the registry's demo data (src/screens/registry/fixtures.ts). Every seventh call fell back after
// a failed first attempt, and one of them failed for good, its model having no other vendor; two
// more calls failed on every vendor of their route, and one answer hit the token limit. support.reply
// requires zero retention, so its calls are sensitive and kept no text; the support.classify calls
// kept theirs, and one capture was cut to the size limit. support.reply and agents.plan stream, so
// their answers have a time to first chunk; support.classify and search.embed use the response cache,
// and a few of their calls were cache hits. Every call has a trace id, and calls of one app request
// share one. Six more rows were ingested from the OTLP spans of apps that call their vendors directly.
// Every gateway call names its caller, a key of the demo's Agents list (src/screens/keys/fixtures.ts): the shop's
// checkout-web sends the support calls, and support-bot the agent's planning and its searches.
// GET /admin/v1/calls answers q, the filter grammar, with a small parser of its own, and job_id: no demo call
// belongs to a batch job, so a job's "Calls of this job" lists none, not every call.
// The quickstart's wait asks for the first call of a key it just made; its third such read answers one (firstCallOf).
// Only fixtures mode loads this file.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { CallRow, CaptureText, Usage } from '../../api/types';
import { emptyDemo } from '../../fixtures/empty';
import type { FixtureRoute } from '../../fixtures/transport';

type ErrorKind = NonNullable<CallRow['error_kind']>;

// A route entry: the vendor, its name for the model, and the tier (0 is the first).
type Entry = [vendor: string, vendorModel: string, tier: number];

interface Op {
  op: string; group: string; type: 'chat' | 'embedding' | 'rerank'; model: string; ms: number; route: Entry[]; sensitive?: boolean;
  stream?: boolean; cached?: boolean;
}

// Each operation's route, in the order the gateway tries it: its model's route in the registry, less
// what the operation rules out. support.reply needs zero retention, which fake-c does not offer;
// agents.plan sets its vendors to fake-c, then fake-a, one per tier.
const LARGE: Entry[] = [['fake-a', 'fake-a/large-1', 0], ['fake-b', 'large-1-b', 0]];
const OPS: Op[] = [
  { op: 'support.reply', group: 'support', type: 'chat', model: 'large-1', ms: 1500, route: LARGE, stream: true },
  { op: 'search.embed', group: 'search', type: 'embedding', model: 'embed-1', ms: 90, route: [['fake-a', 'fake-a/embed-1', 0]], cached: true },
  { op: 'support.classify', group: 'support', type: 'chat', model: 'small-1', ms: 380, route: [['fake-b', 'small-1-b', 0], ['fake-a', 'fake-a/small-1', 1]], cached: true },
  { op: 'search.rerank', group: 'search', type: 'rerank', model: 'small-2', ms: 210, route: [['fake-a', 'fake-a/small-2', 0], ['fake-b', 'small-2-b', 0]] },
  { op: 'agents.plan', group: 'agents', type: 'chat', model: 'large-1', ms: 4800, route: [['fake-c', 'c-large-1', 0], ['fake-a', 'fake-a/large-1', 1]], sensitive: true, stream: true },
  { op: 'support.reply', group: 'support', type: 'chat', model: 'large-1', ms: 1500, route: LARGE, stream: true },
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

// Two more support.classify calls hit fake-b's rate limit in tier 0 and were answered by fake-a in tier 1.
const RATE_LIMITED = [8, 20];

// Tenancy: one support.reply call ran on its tenant's own key, and one ran large-1 though its stored
// pick was small-1, which the operation's picks no longer allow (a stale pick).
const TENANT_PAID = 5;
const STALE_PICK = 18;
const CUT_OFF = 6;
const TRUNCATED = 26;
// Thinking: the chat calls of support.reply ask large-1 for its registry level, medium (low on the
// low-thinking arm), and agents.plan's ask for high. large-1's route entries are sent each of these as
// it is (src/fixtures/thinking.ts). One agents.plan call, which fell back from fake-c to fake-a, asked
// low itself: its operation's high replaced it.
const CALLER_LOW = 16;
const COUNT = 40;
const NOW = Date.now();

const NONE: Usage = { input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0 };

// callerOf is the key that sent an operation's calls, as the analytics demo names them (src/screens/analytics/fixtures.ts).
const callerOf = (o: Op): string => (o.group === 'support' ? 'checkout-web' : 'support-bot');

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
  if (RATE_LIMITED.includes(i)) return [RATE_LIMIT];
  return i % 7 === 2 ? [FALLBACKS[Math.floor(i / 7) % FALLBACKS.length]] : [];
}

// traceOf is call i's trace id: 32 hex digits, the same for calls 4 and 5, 14 and 15 and so on, as
// for two calls of one app request. Call 23's is the agent run the traces fixtures store, which holds
// that one call; the traces fixtures answer every other one as bobr answers a trace of calls only.
const traceOf = (i: number) => `4bf92f3577b34da6a3ce${(i % 10 === 5 ? i - 1 : i).toString(16).padStart(12, '0')}`;

// cacheOf is what the response cache did for call i, on every row of it: a call that needed a vendor
// more than once, or failed, missed; one in three of the others was a hit.
function cacheOf(o: Op, i: number, failed: number): NonNullable<CallRow['cache_status']> {
  if (!o.cached) return 'off';
  return failed === 0 && Math.floor(i / 6) % 3 === 1 ? 'hit' : 'miss';
}

// makeCall is call i's rows in attempt order; call 0 is the newest. Each attempt takes the next entry
// of the operation's route; a call whose route runs out ends on its last failure.
function makeCall(i: number): CallRow[] {
  const o = OPS[i % OPS.length];
  const id = uuid(i * 16 + 1);
  const reply = o.op === 'support.reply';
  // support.reply runs the experiment reply-thinking: about one call in five on low-thinking, which thinks less.
  const low = reply && i % 4 === 1;
  const u = low ? { ...usage(o.op, i), reasoning_tokens: 120 + ((i * 41) % 200) } : usage(o.op, i);
  const thinking = reply ? (low ? 'low' : 'medium') : o.op === 'agents.plan' ? 'high' : undefined;
  const base: CallRow = {
    call_id: id, project: 'demo', operation: o.op, group: o.group, type: o.type, model: o.model, model_version: 3,
    variant: low ? 'low-thinking' : 'default', cache_status: 'off', trusted: true, source: 'gateway', trace_id: traceOf(i), caller: callerOf(o),
    ...(o.stream && { stream: true }),
    // Its prompt's production version, and its zero retention requirement, which makes the call sensitive.
    ...(reply && {
      prompt_name: 'support/reply-system', prompt_version: 1, tenant: i % 3 ? 'tenant-a' : 'tenant-b', entity: `ticket-${5200 + i}`,
      privacy: 'zdr', privacy_met: true, sensitive: true,
    }),
    ...(o.sensitive && { sensitive: true }),
    ...(thinking && { thinking_asked: thinking, thinking_sent: thinking }),
    ...(i === CALLER_LOW && { thinking_caller: 'low' }),
    payer: i === TENANT_PAID ? 'tenant' : 'operator',
    ...(i === TENANT_PAID && { tenant_key_id: 'tk_demo00000000000000000000000' }),
    ...(i === STALE_PICK && { picked: 'small-1' }),
  };
  let t = NOW - (i * 180 + ((i * 37) % 120) + 20) * 1000;
  const rows: CallRow[] = [];
  const failures = failuresOf(i).slice(0, o.route.length);
  const attempts = Math.min(failures.length + 1, o.route.length);
  const cache = cacheOf(o, i, failures.length);

  for (let n = 0; n < attempts; n++) {
    const [vendor, vendorModel, tier] = o.route[n];
    const attempt: CallRow = {
      ...base, id: n ? uuid(i * 16 + 1 + n) : id, attempt: n + 1, started_at: iso(t), vendor, vendor_model: vendorModel, tier, cache_status: cache,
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
    // A cache hit asked no vendor: no tokens, no cost, a few milliseconds.
    const hit = cache === 'hit';
    const done = hit ? NONE : i === CUT_OFF ? { ...u, output_tokens: 512 } : u;
    const ms = hit ? 4 + (i % 5) : o.ms + ((i * 97) % Math.ceil(o.ms * 0.6));
    rows.push({
      ...attempt, status: 'ok', usage: withRaw(vendor, done), ...priced(o.model, done), latency_ms: ms,
      ...(o.stream && { ttft_ms: Math.min(ms, 240 + ((i * 67) % 520)) }),
      ...(o.type === 'chat' && { finish_reason: i === CUT_OFF ? 'length' : 'stop' }),
      ...(o.group === 'support' && !base.sensitive && { has_capture: true }),
    });
  }
  return rows;
}

// captureOf is the text a support.classify call kept: bobr's canonical request and response as JSON.
function captureOf(i: number, rows: CallRow[]): (CaptureText & { truncated: boolean }) | undefined {
  const last = rows[rows.length - 1];
  if (!last.has_capture) return undefined;
  const request = JSON.stringify({
    system: [{ type: 'text', text: 'Label the message: billing, shipping or other. Answer with the label only.' }],
    messages: [{ role: 'user', content: [{ type: 'text', text: `Hi, where is my order ${orderOf(i)}? It was due yesterday.` }] }],
    max_tokens: 8,
  });
  const response = JSON.stringify({
    id: `resp-${i}`, vendor_model: last.vendor_model, content: [{ type: 'text', text: 'shipping' }], finish_reason: last.finish_reason, usage: last.usage,
  });
  if (i === TRUNCATED) return { request: request.slice(0, 150), response, truncated: true };
  return { request, response, truncated: false };
}

// INGESTED are six rows ingest took in from the OTLP spans of two apps that call fake-a directly:
// untrusted, in the group unsorted, under operation names the registry does not know. The docs bot's
// embedding and answer of one question share a trace, the embedding a second first (each row starts a
// second before the one above it).
type Ingested = [op: string, type: 'chat' | 'embedding', model: string, minutesAgo: number, trace: number, failure?: Failure];
const INGEST: Ingested[] = [
  ['shop-api.chat', 'chat', 'large-1', 4, 1],
  ['docs-bot.answer', 'chat', 'large-1', 9, 2],
  ['docs-bot.embeddings', 'embedding', 'embed-1', 9, 2],
  ['shop-api.chat', 'chat', 'large-1', 21, 3],
  ['shop-api.chat', 'chat', 'large-1', 48, 4, RATE_LIMIT],
  ['docs-bot.embeddings', 'embedding', 'embed-1', 75, 5],
];
const INGESTED: CallRow[] = INGEST.map(([op, type, model, minutesAgo, trace, failure], n) => {
  const u = failure ? NONE : type === 'chat' ? { ...NONE, input_tokens: 900 + n * 70, output_tokens: 160 + n * 9 } : { ...NONE, input_tokens: 1200 + n * 40 };
  const ms = failure ? failure.ms : type === 'chat' ? 1300 + n * 110 : 70 + n * 4;
  return {
    id: uuid(0xa000 + n), call_id: uuid(0xa000 + n), project: 'demo', operation: op, group: 'unsorted', type, model, model_version: 0,
    variant: 'default', vendor: 'fake-a', vendor_model: `fake-a/${model}`, tier: 0, attempt: 1, started_at: iso(NOW - minutesAgo * 60000 - n * 1000),
    source: 'otel', trusted: false, cache_status: 'off', payer: 'operator', trace_id: `0af7651916cd43dd8448eb211c80319${trace.toString(16)}`,
    usage: u, ...priced(model, u), latency_ms: ms,
    ...(failure
      ? { status: 'error', error_kind: failure.kind, http_status: failure.http }
      : { status: 'ok', ...(type === 'chat' && { finish_reason: 'stop', stream: true, ttft_ms: 310 + n * 40 }) }),
  };
});

const CALLS: CallRow[][] = Array.from({ length: COUNT }, (_, i) => makeCall(i));
const BY_ID = new Map([...CALLS, ...INGESTED.map((r) => [r])].map((rows) => [rows[0].call_id!, rows]));
// callVendor is the vendor of a call's last attempt, or undefined when there is no such call. The prompt
// cache's demo explanations name it.
export const callVendor = (id: string): string | undefined => BY_ID.get(id)?.at(-1)?.vendor;
const CAPTURES = new Map(CALLS.map((rows, i) => [rows[0].call_id!, captureOf(i, rows)]));
const ROWS = [...CALLS.flat(), ...INGESTED].sort((a, b) => Date.parse(b.started_at!) - Date.parse(a.started_at!));
// callRowsOf is every row, gateway or ingested, with the trace id: what GET /admin/v1/traces/{trace_id}
// reads from the ledger. The traces fixtures build the traces no stored span answers from them.
export const callRowsOf = (traceId: string): CallRow[] => ROWS.filter((r) => r.trace_id === traceId);

const EXACT = ['operation', 'group', 'model', 'vendor', 'status', 'tenant', 'payer', 'source', 'job_id'] as const;

// The filter grammar's keys, as the server's 400 lists them: the dimensions, the filter-only keys,
// and the aliases.
const ALIASES: Record<string, string> = { op: 'operation', error: 'error_kind', cache: 'cache_status' };
const NUMERIC = ['cost', 'latency', 'ttft', 'tokens', 'attempt', 'tier'];
const KEYS = [
  'operation', 'group', 'variant', 'model', 'vendor', 'vendor_model', 'tier', 'attempt', 'status', 'error_kind', 'cache_status', 'thinking_sent',
  'prompt', 'finish_reason', 'stream', 'tenant', 'entity', 'caller', 'source', 'trusted', 'session_id', 'run', 'experiment', 'lane', 'payer',
  'family', 'trace_id', 'call_id', 'model_version', 'tagged', 'cost', 'latency', 'ttft', 'tokens',
];
const KEY_LIST = [...KEYS, ...Object.keys(ALIASES)].sort().join(', ');
const COMPARE: [string, (a: number, b: number) => boolean][] = [
  ['>=', (a, b) => a >= b], ['<=', (a, b) => a <= b], ['>', (a, b) => a > b], ['<', (a, b) => a < b],
];

// fieldOf is a row's value for a key of the grammar, as text.
function fieldOf(r: CallRow, key: string): string {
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
    default: return String((r as Record<string, unknown>)[key] ?? '');
  }
}

// valuesOf splits a term's value on the commas outside quotes, taking the quotes off; an item that
// ends in a "*" outside quotes is a prefix.
function valuesOf(v: string): { text: string; prefix: boolean }[] {
  const out: { text: string; prefix: boolean }[] = [];
  let text = '';
  let quoted = false;
  let escaped = false;
  let star = false;
  const flush = () => out.push({ text: star ? text.slice(0, -1) : text, prefix: star });
  for (const ch of v) {
    if (escaped) [text, escaped, star] = [text + ch, false, false];
    else if (quoted && ch === '\\') escaped = true;
    else if (ch === '"') [quoted, star] = [!quoted, false];
    else if (!quoted && ch === ',') {
      flush();
      [text, star] = ['', false];
    } else [text, star] = [text + ch, !quoted && ch === '*'];
  }
  flush();
  return out;
}

// splitTerms splits q as the server's splitTerms does, on spaces and tabs outside double quotes; a
// term keeps its quotes, and \" inside quotes does not end them. It is the demo's own copy, so the
// demo can catch a splitting bug in the screen's.
function splitTerms(q: string): string[] {
  const out: string[] = [];
  let cur = '';
  let quoted = false;
  let escaped = false;
  for (const ch of q) {
    if (escaped) escaped = false;
    else if (quoted && ch === '\\') escaped = true;
    else if (ch === '"') quoted = !quoted;
    else if (!quoted && (ch === ' ' || ch === '\t')) {
      if (cur) out.push(cur);
      cur = '';
      continue;
    }
    cur += ch;
  }
  if (cur) out.push(cur);
  return out;
}

// whereOf reads q, the filter grammar, as one test of a row (every term ANDed), or the message of
// the server's 400 for a term it cannot read.
function whereOf(q: string): ((r: CallRow) => boolean) | string {
  const tests: ((r: CallRow) => boolean)[] = [];
  for (const t of splitTerms(q)) {
    const negate = t.startsWith('-');
    const body = negate ? t.slice(1) : t;
    const colon = body.indexOf(':');
    if (colon < 0) return `${t} is not key:value`;
    const typed = body.slice(0, colon);
    const key = ALIASES[typed] ?? typed;
    if (!KEYS.includes(key)) return `unknown key ${typed}; the keys are ${KEY_LIST}`;
    const value = body.slice(colon + 1);
    if (!value) return `${typed} needs a value`;
    let test: (r: CallRow) => boolean;
    const cmp = COMPARE.find(([sign]) => value.startsWith(sign));
    if (cmp) {
      if (!NUMERIC.includes(key)) return 'only cost, latency, ttft, tokens, attempt and tier take >, >=, < and <=';
      const n = Number(value.slice(cmp[0].length));
      if (Number.isNaN(n) || value.length === cmp[0].length) return `${typed} takes a number`;
      test = (r) => cmp[1](Number(fieldOf(r, key)), n);
    } else {
      const items = valuesOf(value);
      if (NUMERIC.includes(key) && items.some((it) => it.prefix || it.text === '' || Number.isNaN(Number(it.text)))) return `${typed} takes a number`;
      test = (r) => {
        const v = fieldOf(r, key);
        return items.some((it) => (it.prefix ? v.startsWith(it.text) : NUMERIC.includes(key) ? Number(v) === Number(it.text) : v === it.text));
      };
    }
    tests.push(negate ? (r) => !test(r) : test);
  }
  return (r) => tests.every((test) => test(r));
}

const invalid = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });

// A since or an until is an RFC 3339 time, as the server reads it (internal/api/calls.go): a day alone, or a word,
// is refused in the server's sentence. So the demo shows a refused range as the product does.
const RFC3339 = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;
const badTime = (q: URLSearchParams): string | undefined => {
  const key = ['since', 'until'].find((k) => q.get(k) && !RFC3339.test(q.get(k)!));
  return key && `${key} must be an RFC 3339 time, like 2026-01-02T15:04:05Z`;
};

// The quickstart (src/screens/quickstart) waits for the first call of the key it just made: it reads
// q=caller:<name> with limit=1 every 3 seconds. Nobody runs the snippet in the demo, so the third such read for a
// caller no row has makes a call by that caller arrive, as if the snippet had run: an ok agents.plan call, the
// first chat operation of the demo's registry by name, which is the one the snippet names. The call stays in
// the rows, so its page opens and the list shows it. A list a person filters by caller asks for more than one
// row and counts for nothing. The emptied demo (?fixture=empty) has no operation, no model and no vendor, so the
// call that arrives there names none: it says who sent it, that it went through and how long it took.
const ARRIVES_ON = 3;
const asked = new Map<string, number>();
let arrived = 0;
const CALLER_TERM = /(?:^|\s)caller:([a-z0-9][a-z0-9._-]*)(?=\s|$)/;

function firstCallOf(q: URLSearchParams): void {
  const caller = q.get('limit') === '1' ? CALLER_TERM.exec(q.get('q') ?? '')?.[1] : undefined;
  if (!caller || ROWS.some((r) => r.caller === caller)) return;
  const reads = (asked.get(caller) ?? 0) + 1;
  asked.set(caller, reads);
  if (reads < ARRIVES_ON) return;
  const o = OPS.find((x) => x.op === 'agents.plan')!;
  const [vendor, vendorModel, tier] = o.route[0];
  const id = uuid(0xb000 + arrived++);
  const u: Usage = { ...NONE, input_tokens: 12, output_tokens: 9 };
  const sent: CallRow = {
    id, call_id: id, project: 'demo', type: o.type, attempt: 1, started_at: iso(Date.now()), source: 'gateway', trusted: true, cache_status: 'off',
    payer: 'operator', caller, status: 'ok', finish_reason: 'stop', usage: u, latency_ms: 812,
  };
  const row: CallRow = emptyDemo() ? sent : {
    ...sent, operation: o.op, group: o.group, model: o.model, model_version: 3, variant: 'default',
    vendor, vendor_model: vendorModel, tier, sensitive: true, ...priced(o.model, u),
  };
  ROWS.unshift(row);
  BY_ID.set(id, [row]);
}

// listCalls answers GET /admin/v1/calls: newest first, with the API's filters and q, limit and cursor (an index).
function listCalls(req: ApiRequest) {
  const q = req.query;
  firstCallOf(q);
  let rows = ROWS;
  for (const k of EXACT) {
    const v = q.get(k);
    if (v) rows = rows.filter((r) => r[k] === v);
  }
  const where = whereOf(q.get('q') ?? '');
  if (typeof where === 'string') return invalid(where);
  rows = rows.filter(where);
  const time = badTime(q);
  if (time) return invalid(time);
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

// SCORED is the support.reply call with scores: a judge's choice and the app's feedback. Every other
// call's scores route answers 404.
export const SCORED = CALLS[0][0].call_id!;
const SCORES = {
  scores: [
    {
      id: 'sc-0001', call_id: SCORED, name: 'helpful', source: 'judge', judge: 'helpful', judge_version: 2, state: 'scored',
      choice: 'yes', value: 1, created_at: iso(NOW - 15 * 1000),
    },
    { id: 'sc-0002', call_id: SCORED, name: 'user_rating', source: 'feedback', state: 'scored', value: 0, comment: 'Too short', created_at: iso(NOW - 5 * 1000) },
  ],
} satisfies components['schemas']['ScoreList'];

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
  {
    method: 'GET',
    path: /^\/admin\/v1\/calls\/([^/]+)\/scores$/,
    reply: (_req, m) => (decodeURIComponent(m![1]).toLowerCase() === SCORED ? { body: SCORES } : notFound('no scores on this call')),
  },
];
