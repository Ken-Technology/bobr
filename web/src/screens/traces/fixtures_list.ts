// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented trace summaries, sessions and users for the trace list, the sessions and the users pages:
// thirty agent runs of four of the demo's agents (support-bot, shop-search, pr-reviewer and ide-assist) over the
// last day, by user-7, user-8 and user-12, in the sessions sess-42, sess-50 and sess-61, every fifth one failed,
// and sess-99 with one call outside any trace. A failed
// run recovered (its root went on after the refund failed), but for one, which is named apart from its root span
// and failed itself. sess-50 also has a failed call outside any trace.
// The newest is the agent run fixtures.ts stores in full; it builds every other row's trace from its
// row. A run's model calls are rows of the demo's ledger (src/fixtures/ledger.ts), as bobr ingests them from the
// run's spans, and so are the sessions' calls outside any trace: the Calls page lists under a trace the calls its
// row counts, at the cost its row says. Only fixtures mode and tests load this file.
import type { CallRow } from '../../api/types';
import { callerOf, opNamed } from '../../fixtures/demo';
import { buildCall, ingestedRow, NONE, RATE_LIMIT, setFixed } from '../../fixtures/ledger';
import type { FixtureRoute } from '../../fixtures/transport';
import { callRowsOf } from '../calls/fixtures';
import type { SessionDetail, SessionSummary, SessionTrace, TraceSummary, UserSummary } from './list';

const HOUR = 3_600_000;
const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');

// summary is a trace summary of support-bot by user-7 in sess-42, n its number, with over on top.
export function summary(n: number, over: Partial<TraceSummary> = {}): TraceSummary {
  const start = Date.parse(over.started_at ?? '2026-11-24T09:00:00Z');
  const ms = over.duration_ms ?? 1200;
  return {
    trace_id: '4bf92f3577b34da6a3ce929d0e0e' + n.toString(16).padStart(4, '0'), name: 'invoke_agent support-bot',
    root_span_id: '00f067aa0ba9' + n.toString(16).padStart(4, '0'), started_at: iso(start), ended_at: iso(start + ms), duration_ms: ms,
    status: 'ok', errors: 0, spans: 4, calls: 2, cost_usd: 0.0042, input_tokens: 900, cache_read_tokens: 256, cache_write_tokens: 0,
    reasoning_tokens: 0, output_tokens: 180, unpriced_calls: 0, user_id: 'user-7', session_id: 'sess-42', tenant: '', environment: '',
    release: '', tags: [], metadata: {}, operations: ['shop-agent.chat'], models: ['small-1'], names: [], tools: ['lookup_order'],
    agents: ['support-bot'], failed_steps: [], truncated: false, sensitive: false, updated_at: iso(start + ms + 60_000), stale: false,
    ...over,
  };
}

// AGENT_TRACE is the agent run fixtures.ts stores in full: the trace of support.reply call 23 of the
// calls fixtures, which the run made through the gateway 1,460 ms in, so the run starts at AGENT_START,
// to the second. The trace's other row is the run's own model call, which started after the run did.
export const AGENT_TRACE = '4bf92f3577b34da6a3ce000000000017';
export const AGENT_START = Math.floor((Math.min(...callRowsOf(AGENT_TRACE).filter((r) => r.source === 'gateway')
  .map((r) => Date.parse(r.started_at!))) - 1460) / 1000) * 1000;

// RUN_MS is how long the agent run took, and MODEL_CALLS when in it its two model calls started and ended: the
// spans fixtures.ts stores. A listed run is the agent run stretched to its own duration.
export const RUN_MS = 3700;
const MODEL_CALLS: [span: number, model: string, from: number, to: number][] = [[2, 'small-1', 100, 900], [6, 'large-1', 1450, 3650]];

// modelCalls are the two model calls run n of agent made at its vendor itself, as bobr ingested them from the
// run's spans: a third of the run's tokens on the small model, the rest and what it read from the cache on the
// large one, each priced from the price table.
function modelCalls(n: number, traceId: string, agent: string, start: number, ms: number,
  tokens: { input: number; read: number; output: number }): CallRow[] {
  const at = (x: number) => start + Math.round((x * ms) / RUN_MS);
  const first = { input_tokens: Math.round(tokens.input / 3), output_tokens: Math.round(tokens.output / 3) };
  const rest = { input_tokens: tokens.input - first.input_tokens, cache_read_tokens: tokens.read, output_tokens: tokens.output - first.output_tokens };
  return MODEL_CALLS.map(([span, model, from, to], i) => {
    const row = ingestedRow({
      id: `019b7681-0000-7000-8000-${(n * 16 + span).toString(16).padStart(12, '0')}`, op: `${agent}.chat`, type: 'chat', model, t: at(from),
      traceId, n: 0, usage: { ...NONE, ...(i ? rest : first) }, ms: at(to) - at(from),
    });
    return { ...row, ttft_ms: Math.min(row.ttft_ms ?? 0, row.latency_ms ?? 0) };
  });
}
const RUN_CALLS = new Map<string, CallRow[]>();
// runCallsOf is the model calls of a listed run other than the agent run, in start order: none for any other trace.
export const runCallsOf = (traceId: string): CallRow[] => RUN_CALLS.get(traceId) ?? [];

// OWN_FAILED is the one failed run of the demo that failed itself: the trace is named shop.search by its app, its
// root span is invoke_agent shop-search, and that span failed after the refund under it did. Its row says Error
// by the summary's root status; by the names alone it would read as recovered.
const OWN_FAILED = 10;

// The demo's traces, newest first, 45 minutes apart from the agent run, so all thirty fall in the last
// day. Each opens as the agent run's spans (fixtures.ts): six with the failed refund, five without it.
// The newest is the agent run itself, with its totals. A failed run's root went on after the refund, so the
// run recovered; OWN_FAILED's root failed too. A run's calls, cost, operations and models are its two model
// calls' (modelCalls).
export const TRACES: TraceSummary[] = Array.from({ length: 30 }, (_, i) => {
  const failed = i % 5 === 0;
  const own = i === OWN_FAILED;
  const anon = i % 7 === 6;
  // Every third run is shop-search's, every sixth pr-reviewer's and every sixth ide-assist's, which user-12 runs
  // in a session of its own; the rest are support-bot's.
  const agent = i % 3 === 1 ? 'shop-search' : i % 6 === 3 ? 'pr-reviewer' : i % 6 === 5 ? 'ide-assist' : 'support-bot';
  const ide = agent === 'ide-assist';
  const id = summary(i + 1).trace_id;
  const [start, ms] = [AGENT_START - i * 45 * 60_000, 800 + ((i * 337) % 5000)];
  const tokens = { input: 400 + 37 * i, read: i % 3 ? 0 : 256, output: 120 + 11 * i };
  const calls = i ? modelCalls(i + 1, id, agent, start, ms, tokens) : [];
  if (i) RUN_CALLS.set(id, calls);
  return summary(i + 1, {
    name: own ? 'shop.search' : `invoke_agent ${agent}`, agents: [agent],
    started_at: iso(start), duration_ms: ms,
    status: failed ? 'error' : 'ok', errors: failed ? (own ? 2 : 1) : 0,
    failed_steps: failed ? ['execute_tool refund', ...(own ? [`invoke_agent ${agent}`] : [])] : [],
    root_status: own ? 'error' : 'ok', ...(failed && { first_failed_step: 'execute_tool refund' }),
    spans: failed ? 6 : 5, calls: 2, tools: failed ? ['lookup_order', 'refund'] : ['lookup_order'],
    cost_usd: Math.round(calls.reduce((a, r) => a + (r.cost_usd ?? 0), 0) * 1e9) / 1e9,
    operations: [`${agent}.chat`], models: ['small-1', 'large-1'],
    input_tokens: tokens.input, cache_read_tokens: tokens.read, output_tokens: tokens.output,
    user_id: anon ? undefined : ide ? 'user-12' : i % 2 ? 'user-8' : 'user-7',
    session_id: anon ? undefined : ide ? 'sess-61' : i === 0 || i === 2 ? 'sess-42' : i % 2 ? 'sess-50' : undefined,
    environment: i % 6 === 3 ? 'staging' : '', tags: i % 4 === 0 ? ['beta'] : [],
    // The agent run's totals are the sums of its spans in fixtures.ts; its summary is still being built.
    // Its gateway call is a support.reply call, which requires zero retention: a sensitive row makes its
    // trace sensitive, so the eval actions and comments are off here and on every other trace.
    ...(i === 0 && {
      trace_id: AGENT_TRACE, root_span_id: 'b7ad6b7169203331', duration_ms: 3700, cost_usd: 0.026967, input_tokens: 2739,
      cache_read_tokens: 1920, reasoning_tokens: 743, output_tokens: 271, operations: ['support-bot.chat', 'support.reply'],
      models: ['small-1', 'large-1'], sensitive: true, stale: true,
    }),
  });
});

// A session's call outside any trace is a support.reply call of the ledger, n the number its tokens vary with,
// as the session's page lists it: the row of its last attempt. Its app sent no spans, so its trace id is no
// listed trace's and opens as bobr builds a trace from ledger rows.
const REPLY = opNamed('support.reply');
function outside(session: string, n: number, t: number, refused: boolean): CallRow[] {
  return buildCall({
    n, op: REPLY, id: (attempt) => `019b7680-0064-7000-8000-${(n * 16 + 1 + attempt).toString(16).padStart(12, '0')}`, t, caller: callerOf(REPLY),
    traceId: `4bf92f3577b34da6a3ce5e55${n.toString(16).padStart(8, '0')}`, failures: refused ? REPLY.route.map(() => RATE_LIMIT) : [], cache: 'miss',
    tenant: 'tenant-a', entity: `ticket-${5100 + n}`,
  }).map((row) => ({ ...row, session_id: session }));
}
const CALL_ROWS = outside('sess-99', 10, AGENT_START - 3 * HOUR, false);
const CALL = CALL_ROWS[CALL_ROWS.length - 1];

// FAILED_CALL is sess-50's call outside any trace: every vendor of its route refused it with a rate limit and
// nothing answered.
const FAILED_ROWS = outside('sess-50', 11, AGENT_START - 2 * HOUR, true);
const FAILED_CALL = FAILED_ROWS[FAILED_ROWS.length - 1];

// The runs' model calls and the sessions' own calls are rows of the demo's ledger.
setFixed('traces', [...RUN_CALLS.values()].flat().concat(CALL_ROWS, FAILED_ROWS));

// The calls outside any trace of the sessions that have some.
const OUTSIDE: Record<string, CallRow[]> = { 'sess-99': [CALL], 'sess-50': [FAILED_CALL] };

const sum = (xs: number[]) => xs.reduce((a, b) => a + b, 0);

// The sessions and users, summed from the traces, sess-99 from its call. A session's calls and errors count its
// calls outside traces too; a user's errors are its traces' only.
const SESSIONS: SessionSummary[] = [...new Set(TRACES.map((t) => t.session_id).filter((s): s is string => !!s))].map((id) => {
  const ts = TRACES.filter((t) => t.session_id === id);
  const outside = Object.hasOwn(OUTSIDE, id) ? OUTSIDE[id] : [];
  return {
    session_id: id, first_at: ts[ts.length - 1].started_at, last_at: ts[0].ended_at, traces: ts.length,
    calls: sum(ts.map((t) => t.calls)) + outside.length, cost_usd: sum(ts.map((t) => t.cost_usd)),
    errors: sum(ts.map((t) => t.errors)) + outside.filter((c) => c.status !== 'ok').length, user_id: ts[0].user_id,
  };
}).concat({
  session_id: 'sess-99', first_at: CALL.started_at!, last_at: CALL.started_at!, traces: 0, calls: 1, cost_usd: CALL.cost_usd!, errors: 0,
  user_id: 'user-7',
}).sort((a, b) => Date.parse(b.last_at) - Date.parse(a.last_at));

const USERS: UserSummary[] = ['user-7', 'user-8', 'user-12'].map((id) => {
  const ts = TRACES.filter((t) => t.user_id === id);
  return {
    user_id: id, traces: ts.length, sessions: SESSIONS.filter((s) => s.user_id === id).length, cost_usd: sum(ts.map((t) => t.cost_usd)),
    errors: sum(ts.map((t) => t.errors)), first_at: ts[ts.length - 1].started_at, last_at: ts[0].ended_at,
  };
});

const TEXT = { input: 'Where is my order 1042? It was due on Monday.', output: 'Order 1042 shipped on Tuesday and arrives tomorrow.' };

// sessionDetail is a session's page: its traces in start order, the first with its text, and its calls.
function sessionDetail(s: SessionSummary): SessionDetail {
  const traces: SessionTrace[] = TRACES.filter((t) => t.session_id === s.session_id).reverse()
    .map((t, i) => ({ ...t, ...(i === 0 ? TEXT : { input: null, output: null }) }));
  return { session: s, traces, calls: Object.hasOwn(OUTSIDE, s.session_id) ? OUTSIDE[s.session_id] : [] };
}

const KEYS = 'name, user, session, tenant, env, release, tag, meta.<key>, status, operation, model, tool, agent, step, failed, type, ' +
  'cost, duration, steps, calls, tokens, trace_id, sensitive';
const FIELDS: Record<string, (t: TraceSummary) => string[]> = {
  name: (t) => [t.name], user: (t) => [t.user_id ?? ''], session: (t) => [t.session_id ?? ''], status: (t) => [t.status],
  env: (t) => [t.environment || 'default'], environment: (t) => [t.environment || 'default'], tag: (t) => t.tags,
  tenant: (t) => [t.tenant ?? ''], release: (t) => [t.release ?? ''], trace_id: (t) => [t.trace_id], sensitive: (t) => [String(t.sensitive)],
  operation: (t) => t.operations, model: (t) => t.models, tool: (t) => t.tools, agent: (t) => t.agents,
  step: (t) => t.names, failed: (t) => t.failed_steps,
};
const NUMBERS: Record<string, (t: TraceSummary) => number> = {
  cost: (t) => t.cost_usd, duration: (t) => t.duration_ms, steps: (t) => t.spans, calls: (t) => t.calls,
  tokens: (t) => t.input_tokens + t.cache_read_tokens + t.cache_write_tokens + t.reasoning_tokens + t.output_tokens,
};
const SEARCH = ['text', 'input', 'output'];
const COMPARE: Record<string, (a: number, b: number) => boolean> = {
  '>': (a, b) => a > b, '>=': (a, b) => a >= b, '<': (a, b) => a < b, '<=': (a, b) => a <= b, '': (a, b) => a === b,
};

// matcher reads the part of the trace filter the toolbar offers: key:value terms on the text keys, with a
// comma list and a trailing *, the number keys with > >= < <=, and a leading - on either. The demo keeps no
// text to search, so text, input and output answer as a project with text search off does. Any other key
// (type, meta.<key>) is the server's 400.
export function matcher(q: string): ((t: TraceSummary) => boolean) | string {
  const tests: ((t: TraceSummary) => boolean)[] = [];
  for (const term of q.match(/(?:[^\s"]+|"[^"]*")+/g) ?? []) {
    const m = /^(-?)([^:]+):(.*)$/.exec(term);
    if (!m) return `cannot read "${term}": a term is key:value`;
    const field = Object.hasOwn(FIELDS, m[2]) ? FIELDS[m[2]] : undefined;
    const num = Object.hasOwn(NUMBERS, m[2]) ? NUMBERS[m[2]] : undefined;
    if (SEARCH.includes(m[2])) return 'full-text search is off for project demo: turn on observability.traces.search_text';
    if (!field && !num) return `unknown key "${m[2]}": the keys are ${KEYS}`;
    const values = m[3].replace(/"/g, '').split(',');
    const cmp = /^(>=|<=|>|<)?(.*)$/.exec(m[3])!;
    const hit = num
      ? (t: TraceSummary) => COMPARE[cmp[1] ?? ''](num(t), Number(cmp[2]))
      : (t: TraceSummary) => values.some((v) => field!(t).some((f) => (v.endsWith('*') ? f.startsWith(v.slice(0, -1)) : f === v)));
    tests.push(m[1] ? (t) => !hit(t) : hit);
  }
  return (t) => tests.every((f) => f(t));
}

const SESSION_KEYS = ['cost', 'environment', 'env', 'tag', 'user'];

// sessionMatcher reads the session filter as the server does: user and cost from the session's line,
// environment and tag from its traces, with a comma list, a trailing * and a leading -. Any other key is
// the server's 400.
export function sessionMatcher(q: string): ((s: SessionSummary) => boolean) | string {
  const tests: ((s: SessionSummary) => boolean)[] = [];
  for (const term of q.match(/(?:[^\s"]+|"[^"]*")+/g) ?? []) {
    const m = /^(-?)([^:]+):(.*)$/.exec(term);
    if (!m) return `cannot read "${term}": a term is key:value`;
    const key = m[2];
    if (!SESSION_KEYS.includes(key)) return `unknown key ${key}`;
    const values = m[3].replace(/"/g, '').split(',');
    const any = (have: string[]) => values.some((v) => have.some((x) => (v.endsWith('*') ? x.startsWith(v.slice(0, -1)) : x === v)));
    const cmp = /^(>=|<=|>|<)?(.*)$/.exec(m[3])!;
    const traces = (s: SessionSummary) => TRACES.filter((t) => t.session_id === s.session_id);
    const hit = key === 'cost' ? (s: SessionSummary) => COMPARE[cmp[1] ?? ''](s.cost_usd, Number(cmp[2]))
      : key === 'user' ? (s: SessionSummary) => any([s.user_id ?? ''])
        : key === 'tag' ? (s: SessionSummary) => any(traces(s).flatMap((t) => t.tags))
          : (s: SessionSummary) => any(traces(s).map((t) => t.environment || 'default'));
    tests.push(m[1] ? (s) => !hit(s) : hit);
  }
  return (s) => tests.every((f) => f(s));
}

const ORDER: Record<string, (a: TraceSummary, b: TraceSummary) => number> = {
  '-started_at': (a, b) => Date.parse(b.started_at) - Date.parse(a.started_at),
  started_at: (a, b) => Date.parse(a.started_at) - Date.parse(b.started_at),
  '-cost_usd': (a, b) => b.cost_usd - a.cost_usd,
  '-duration_ms': (a, b) => b.duration_ms - a.duration_ms,
  '-errors': (a, b) => b.errors - a.errors,
};

// page answers one page of rows: limit rows from the cursor, an offset.
function page<T>(rows: T[], query: URLSearchParams, field: string): { body: unknown } {
  const from = Number(query.get('cursor') ?? 0);
  const to = from + Number(query.get('limit') ?? 50);
  return { body: { [field]: rows.slice(from, to), ...(to < rows.length ? { next_cursor: String(to) } : {}) } };
}

const inWindow = (t: string, query: URLSearchParams) =>
  (!query.get('since') || t >= query.get('since')!) && (!query.get('until') || t < query.get('until')!);
const notFound = (message: string) => ({ status: 404, body: { error: { code: 'not_found', message } } });
// A since or an until is an RFC 3339 time, as the server reads it (internal/api/traces_list.go): a day alone is
// refused in the server's sentence. So the demo shows a refused range as the product does.
const RFC3339 = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;
const badTime = (query: URLSearchParams): string | undefined => {
  const key = ['since', 'until'].find((k) => query.get(k) && !RFC3339.test(query.get(k)!));
  return key && `${key} must be an RFC 3339 time, like 2026-01-02T15:04:05Z`;
};

export const listFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: '/admin/v1/traces',
    reply: (req) => {
      const match = matcher(req.query.get('q') ?? '');
      if (typeof match === 'string') return { status: 400, body: { error: { code: 'invalid', message: match } } };
      const time = badTime(req.query);
      if (time) return { status: 400, body: { error: { code: 'invalid', message: time } } };
      const rows = TRACES.filter((t) => match(t) && inWindow(t.started_at, req.query));
      return page(rows.sort(ORDER[req.query.get('order') ?? ''] ?? ORDER['-started_at']), req.query, 'traces');
    },
  },
  {
    method: 'GET',
    path: '/admin/v1/sessions',
    reply: (req) => {
      const match = sessionMatcher(req.query.get('q') ?? '');
      if (typeof match === 'string') return { status: 400, body: { error: { code: 'invalid', message: match } } };
      const time = badTime(req.query);
      if (time) return { status: 400, body: { error: { code: 'invalid', message: time } } };
      return page(SESSIONS.filter((s) => match(s) && inWindow(s.last_at, req.query)), req.query, 'sessions');
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/sessions\/([^/]+)$/,
    reply: (_req, m) => {
      const s = SESSIONS.find((x) => x.session_id === decodeURIComponent(m![1]));
      return s ? { body: sessionDetail(s) } : notFound(`session ${decodeURIComponent(m![1])} is not stored`);
    },
  },
  {
    method: 'GET',
    path: '/admin/v1/users',
    reply: (req) => {
      const time = badTime(req.query);
      if (time) return { status: 400, body: { error: { code: 'invalid', message: time } } };
      return page(USERS.filter((u) => inWindow(u.last_at, req.query)), req.query, 'users');
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/users\/([^/]+)$/,
    reply: (_req, m) => {
      const u = USERS.find((x) => x.user_id === decodeURIComponent(m![1]));
      return u ? { body: { user: u, sessions: SESSIONS.filter((s) => s.user_id === u.user_id) } } : notFound(`user ${decodeURIComponent(m![1])} is not stored`);
    },
  },
];
