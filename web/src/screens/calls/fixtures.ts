// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented calls for `pnpm demo`: the newest two hours of the demo's ledger (src/fixtures/ledger.ts), written by
// hand, on the routes and prices of the registry's demo data (src/screens/registry/fixtures.ts). About 40 calls:
// every seventh fell back after a failed first attempt, and one of them failed for good, its model having no other
// vendor; two more calls failed on every vendor of their route, and one answer hit the token limit. support.reply
// requires zero retention, so its calls are sensitive and kept no text; the support.classify calls
// kept theirs, and one capture was cut to the size limit. support.reply and agents.plan stream, so
// their answers have a time to first chunk; support.classify and search.embed use the response cache,
// and a few of their calls were cache hits. Every call has a trace id, and calls of one app request
// share one. Seven more rows were ingested from the OTLP spans of apps that call their vendors directly, one of
// them the model call the demo's agent run made itself.
// Every gateway call names its caller, as the demo's table names it for its operation (src/fixtures/demo.ts): the
// shop's checkout-web sends the support calls, and support-bot the agent's planning and its searches.
// Between them run the other agents' calls of the same two hours, about one a minute (AGENT_CALLS): the coding
// agents' planning and code searches, shop-search's searches, ops-agent's notes and scores, so the newest page of
// the list names many operations and callers.
// GET /admin/v1/calls lists the whole ledger, newest first: these rows, then the history the ledger makes for any
// earlier time, and the rows other fixtures registered there (a trace's model calls, a batch job's calls). It
// answers q, the filter grammar, with a small parser of its own, and job_id.
// The quickstart's wait asks for the first call of a key it just made; its third such read answers one (firstCallOf).
// Only fixtures mode loads this file.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { CallRow, CaptureText, Usage } from '../../api/types';
import { callerOf, opNamed, TENANT_KEYS } from '../../fixtures/demo';
import { emptyDemo } from '../../fixtures/empty';
import {
  BORN, buildCall, calls as hasCalls, type Failure, FALLBACKS, fieldOf, fixedRows, ingestedRow, ledgerNow, NONE, page, priced, RATE_LIMIT,
  rowsOfCall, rowsOfTrace, SERVER_ERROR, setFixed, TIMEOUT, TOO_LONG, touch,
} from '../../fixtures/ledger';
import type { FixtureRoute } from '../../fixtures/transport';

// The operations in the order the newest calls cycle through them: support.reply twice in six.
const OPS = ['support.reply', 'search.embed', 'support.classify', 'search.rerank', 'agents.plan', 'support.reply'].map(opNamed);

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
// The newest call ends the ledger: the moment the page loaded.
const NOW = BORN;

const uuid = (n: number) => `0194a3c0-5e1d-7a00-8000-${n.toString(16).padStart(12, '0')}`;
const iso = (ms: number) => new Date(ms).toISOString();
const orderOf = (i: number) => 1040 + i * 3;

// failuresOf is call i's failed attempts, in route order: when there are as many as route entries,
// the call failed.
function failuresOf(i: number): Failure[] {
  if (FAILED[i]) return FAILED[i];
  if (RATE_LIMITED.includes(i)) return [RATE_LIMIT];
  return i % 7 === 2 ? [FALLBACKS[Math.floor(i / 7) % FALLBACKS.length]] : [];
}

// traceOf is call i's trace id: 32 hex digits, the same for calls 4 and 5, 14 and 15 and so on, as
// for two calls of one app request. Call 23's is the agent run the traces fixtures store, which holds
// that one call and the run's own model call; the traces fixtures answer every other one as bobr answers a
// trace of calls only.
const traceOf = (i: number) => `4bf92f3577b34da6a3ce${(i % 10 === 5 ? i - 1 : i).toString(16).padStart(12, '0')}`;

// makeCall is call i's rows in attempt order; call 0 is the newest. support.reply runs the experiment
// reply-thinking: about one call in five on low-thinking, which thinks less. A call that needed a vendor more
// than once, or failed, missed the response cache; one in three of the others was a hit.
function makeCall(i: number): CallRow[] {
  const o = OPS[i % OPS.length];
  const reply = o.op === 'support.reply';
  const failures = failuresOf(i).slice(0, o.route.length);
  return buildCall({
    n: i, op: o, id: (n) => uuid(i * 16 + 1 + n), t: NOW - (i * 180 + ((i * 37) % 120) + 20) * 1000, caller: callerOf(o), traceId: traceOf(i),
    failures, cache: !o.cached ? 'off' : failures.length === 0 && Math.floor(i / 6) % 3 === 1 ? 'hit' : 'miss',
    low: reply && i % 4 === 1, ...(reply && { tenant: i % 3 ? 'tenant-a' : 'tenant-b', entity: `ticket-${5200 + i}` }),
    ...(i === TENANT_PAID && { tenantKey: TENANT_KEYS[0].id }), ...(i === STALE_PICK && { picked: 'small-1' }),
    cutOff: i === CUT_OFF, callerLow: i === CALLER_LOW,
  });
}

// captureOf is the text a support.classify call kept: bobr's canonical request and response as JSON. i is the
// call's number.
function captureOf(i: number, rows: CallRow[]): (CaptureText & { truncated: boolean }) | undefined {
  const last = rows[rows.length - 1];
  if (!last?.has_capture) return undefined;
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
const INGESTED: CallRow[] = INGEST.map(([op, type, model, minutesAgo, trace, failure], n) => ingestedRow({
  id: uuid(0xa000 + n), op, type, model, t: NOW - minutesAgo * 60000 - n * 1000, traceId: `0af7651916cd43dd8448eb211c80319${trace.toString(16)}`, n, failure,
}));

const CALLS: CallRow[][] = Array.from({ length: COUNT }, (_, i) => makeCall(i));

// AGENT_OPS is who calls what among the other agents' calls, in the order they cycle through: each a caller the
// demo's table names for the operation. One call in twelve is a person's, planning a change herself.
const AGENT_OPS: [op: string, caller: string][] = [
  ['agents.plan', 'pr-reviewer'], ['search.embed', 'ide-assist'], ['search.rerank', 'shop-search'], ['billing.note', 'ops-agent'],
  ['agents.plan', 'ide-assist'], ['search.embed', 'shop-search'], ['lead.fit', 'ops-agent'], ['search.rerank', 'pr-reviewer'],
  ['support.draft', 'support-bot'], ['agents.plan', 'pr-reviewer'], ['search.embed', 'shop-search'], ['agents.plan', 'dee@example.com'],
];
const AGENT_COUNT = 108;
// One prompt was longer than its model takes, and the route stopped there; one call failed on every vendor.
const AGENT_TOO_LONG = 31;
const AGENT_FAILED = 58;

// agentCall is call j of the other agents, in attempt order; call 0 is the newest. Every ninth needed a second
// attempt: the same vendor tried again where the route has no other, and every other time where it has one, else
// the next vendor. A third of the searches' embeddings were cache hits.
function agentCall(j: number): CallRow[] {
  const [name, caller] = AGENT_OPS[j % AGENT_OPS.length];
  const o = opNamed(name);
  const second = j % 9 === 4;
  const failures = j === AGENT_TOO_LONG ? [TOO_LONG] : j === AGENT_FAILED ? [SERVER_ERROR, TIMEOUT, RATE_LIMIT].slice(0, o.route.length)
    : second ? [FALLBACKS[Math.floor(j / 9) % 2]] : [];
  return buildCall({
    n: 400 + j, op: o, id: (n) => uuid(0x4000 + j * 16 + 1 + n), t: NOW - (j * 65 + ((j * 29) % 40) + 50) * 1000, caller,
    traceId: `4bf92f3577b34da6a3cec0de${j.toString(16).padStart(8, '0')}`, failures,
    ...(j === AGENT_TOO_LONG && { stopped: true }), ...(second && (o.route.length === 1 || j % 18 === 4) && { retried: true }),
    cache: !o.cached ? 'off' : failures.length === 0 && j % 3 === 2 ? 'hit' : 'miss',
  });
}
const AGENT_CALLS: CallRow[] = Array.from({ length: AGENT_COUNT }, (_, j) => agentCall(j)).flat();

// AGENT_CALL_AT is when call 23 started: the gateway call of the agent run the traces fixtures store, 1,460 ms
// into the run. AGENT_RUN_CALL is the run's own model call, 100 ms in, which support-bot made at its vendor
// itself: bobr ingested it from the run's span, so it is a row of the ledger too, under the run's trace.
const AGENT_CALL_AT = Date.parse(CALLS[23][0].started_at!);
const AGENT_RUN_CALL = ingestedRow({
  id: '019b7680-0064-7000-8000-000000000002', op: 'support-bot.chat', type: 'chat', model: 'small-1', traceId: CALLS[23][0].trace_id!, n: 0,
  t: Math.floor((AGENT_CALL_AT - 1460) / 1000) * 1000 + 100, usage: { ...NONE, input_tokens: 820, output_tokens: 64 }, ms: 800,
});
// The run's span says what its call cost.
AGENT_RUN_CALL.cost_usd = 0.0012;

// These rows are the ledger's newest two hours, and nothing else happens in the project while the page lives.
const HOUR = 3_600_000;
setFixed('calls', [...CALLS.flat(), ...AGENT_CALLS, ...INGESTED, AGENT_RUN_CALL], [NOW - 2 * HOUR, NOW + 12 * HOUR]);

// numberOf is the number a call's id holds: i for call i of the rows above, the minute for a call of the history.
const numberOf = (id: string) => Math.floor(parseInt(id.slice(-12), 16) / 16);

// callVendor is the vendor of a call's last attempt, or undefined when there is no such call. The prompt
// cache's demo explanations name it.
export const callVendor = (id: string): string | undefined => rowsOfCall(id).at(-1)?.vendor;
// callRowsOf is every row, gateway or ingested, with the trace id: what GET /admin/v1/traces/{trace_id}
// reads from the ledger. The traces fixtures build the traces no stored span answers from them.
export const callRowsOf = (traceId: string): CallRow[] => rowsOfTrace(traceId);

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
const ARRIVED: CallRow[] = [];
const CALLER_TERM = /(?:^|\s)caller:([a-z0-9][a-z0-9._-]*)(?=\s|$)/;
// A status term of q, as a card writes the attempts that failed: "-status:ok".
const STATUS_TERM = /(?:^|\s)-?status:/;

function firstCallOf(q: URLSearchParams): void {
  // A read that asks for a status is not the quickstart's: an agent's card reads its caller's newest failed call,
  // the kit's by the status parameter (ui/EntityLink.tsx) and the Agents list's by a term of q, "-status:ok"
  // (agents/columns.tsx, LastFailure). The term is told apart whatever number of rows its card asks for.
  const text = q.get('q') ?? '';
  const caller = q.get('limit') === '1' && !q.get('status') && !STATUS_TERM.test(text) ? CALLER_TERM.exec(text)?.[1] : undefined;
  if (!caller || hasCalls(caller)) return;
  const reads = (asked.get(caller) ?? 0) + 1;
  asked.set(caller, reads);
  if (reads < ARRIVES_ON) return;
  const o = opNamed('agents.plan');
  const [vendor, vendorModel, tier] = o.route[0];
  const id = uuid(0xb000 + ARRIVED.length);
  const u: Usage = { ...NONE, input_tokens: 12, output_tokens: 9 };
  const sent: CallRow = {
    id, call_id: id, project: 'demo', type: o.type, attempt: 1, started_at: iso(Date.now()), source: 'gateway', trusted: true, cache_status: 'off',
    payer: 'operator', caller, status: 'ok', finish_reason: 'stop', usage: u, latency_ms: 812,
  };
  const row: CallRow = emptyDemo() ? sent : {
    ...sent, operation: o.op, group: o.group, model: o.model, model_version: 3, variant: 'default',
    vendor, vendor_model: vendorModel, tier, sensitive: true, ...priced(o.model, u),
  };
  // The call joins the ledger, which now reaches the moment it arrived.
  ARRIVED.push(row);
  setFixed('calls.arrived', ARRIVED);
  touch(Date.parse(row.started_at!));
}

// The terms of q that name what to look for outright: the callers of a caller term with no prefix, and the ids of
// a trace term. A list that asks for one of these reads only the rows that can match.
const NAMED_CALLERS = /(?:^|\s)caller:([^\s"*]+)(?=\s|$)/;
const NAMED_TRACES = /(?:^|\s)trace_id:([0-9a-f,]+)(?=\s|$)/;

// listCalls answers GET /admin/v1/calls from the ledger: newest first, with the API's filters and q, limit and
// cursor.
function listCalls(req: ApiRequest) {
  const q = req.query;
  firstCallOf(q);
  const now = ledgerNow();
  const tests: ((r: CallRow) => boolean)[] = [];
  for (const k of EXACT) {
    const v = q.get(k);
    if (v) tests.push((r) => r[k] === v);
  }
  const where = whereOf(q.get('q') ?? '');
  if (typeof where === 'string') return invalid(where);
  tests.push(where);
  const time = badTime(q);
  if (time) return invalid(time);
  const tier = q.get('tier');
  if (tier) tests.push((r) => r.tier === Number(tier));
  const since = q.get('since') ? Date.parse(q.get('since')!) : undefined;
  const until = q.get('until') ? Date.parse(q.get('until')!) : undefined;
  const job = q.get('job_id');
  const traces = NAMED_TRACES.exec(q.get('q') ?? '')?.[1].split(',');
  const callers = NAMED_CALLERS.exec(q.get('q') ?? '')?.[1].split(',');
  const only = job ? fixedRows((r) => r.job_id === job, now) : traces ? traces.flatMap((id) => rowsOfTrace(id, now))
    : callers && !callers.some(hasCalls) ? [] : undefined;
  const limit = Math.min(Number(q.get('limit') || 50), 500);
  const out = page({ since, until, now, limit, cursor: q.get('cursor') ?? '', test: (r) => tests.every((t) => t(r)), only });
  return { body: { calls: out.rows, next_cursor: out.next } };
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
      const rows = rowsOfCall(decodeURIComponent(m![1]).toLowerCase());
      return rows.length ? { body: { call_id: rows[0].call_id, attempts: rows } } : notFound('no call with this id');
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/calls\/([^/]+)\/capture$/,
    reply: (_req, m) => {
      const id = decodeURIComponent(m![1]).toLowerCase();
      const c = captureOf(numberOf(id), rowsOfCall(id));
      return c ? { body: c } : notFound('no capture for this call');
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/calls\/([^/]+)\/scores$/,
    reply: (_req, m) => (decodeURIComponent(m![1]).toLowerCase() === SCORED ? { body: SCORES } : notFound('no scores on this call')),
  },
];
