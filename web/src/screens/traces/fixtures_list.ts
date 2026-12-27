// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented trace summaries, sessions and users for the trace list, the sessions and the users pages:
// thirty agent runs of support-bot and shop-search over the last day, by user-7 and user-8, in the
// sessions sess-42 and sess-50, every fifth one failed, and sess-99 with one call outside any trace. A failed
// run recovered (its root went on after the refund failed), but for one, which is named apart from its root span
// and failed itself. sess-50 also has a failed call outside any trace.
// The newest is the agent run fixtures.ts stores in full; it builds every other row's trace from its
// row. Only fixtures mode and tests load this file.
import type { CallRow } from '../../api/types';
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
// to the second.
export const AGENT_TRACE = '4bf92f3577b34da6a3ce000000000017';
export const AGENT_START = Math.floor((Math.min(...callRowsOf(AGENT_TRACE).map((r) => Date.parse(r.started_at!))) - 1460) / 1000) * 1000;

// OWN_FAILED is the one failed run of the demo that failed itself: the trace is named shop.search by its app, its
// root span is invoke_agent shop-search, and that span failed after the refund under it did. Its row says Error
// by the summary's root status; by the names alone it would read as recovered.
const OWN_FAILED = 10;

// The demo's traces, newest first, 45 minutes apart from the agent run, so all thirty fall in the last
// day. Each opens as the agent run's spans (fixtures.ts): six with the failed refund, five without it.
// The newest is the agent run itself, with its totals. A failed run's root went on after the refund, so the
// run recovered; OWN_FAILED's root failed too.
export const TRACES: TraceSummary[] = Array.from({ length: 30 }, (_, i) => {
  const failed = i % 5 === 0;
  const own = i === OWN_FAILED;
  const anon = i % 7 === 6;
  const agent = i % 3 === 1 ? 'shop-search' : 'support-bot';
  return summary(i + 1, {
    name: own ? 'shop.search' : `invoke_agent ${agent}`, agents: [agent],
    started_at: iso(AGENT_START - i * 45 * 60_000), duration_ms: 800 + ((i * 337) % 5000),
    status: failed ? 'error' : 'ok', errors: failed ? (own ? 2 : 1) : 0,
    failed_steps: failed ? ['execute_tool refund', ...(own ? [`invoke_agent ${agent}`] : [])] : [],
    root_status: own ? 'error' : 'ok', ...(failed && { first_failed_step: 'execute_tool refund' }),
    spans: failed ? 6 : 5, calls: 2, tools: failed ? ['lookup_order', 'refund'] : ['lookup_order'], cost_usd: 0.0012 * (1 + ((i * 7) % 11)),
    input_tokens: 400 + 37 * i, cache_read_tokens: i % 3 ? 0 : 256, output_tokens: 120 + 11 * i,
    user_id: anon ? undefined : i % 2 ? 'user-8' : 'user-7',
    session_id: anon ? undefined : i === 0 || i === 2 ? 'sess-42' : i % 2 ? 'sess-50' : undefined,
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

const CALL: CallRow = {
  id: '019b7680-0064-7000-8000-0000000000a1', call_id: '019b7680-0064-7000-8000-0000000000a1', attempt: 1,
  started_at: iso(AGENT_START - 3 * HOUR), operation: 'support.reply', model: 'small-1', vendor: 'fake-a', status: 'ok', cost_usd: 0.0021,
};

// FAILED_CALL is sess-50's call outside any trace: fake-a refused it with a rate limit and nothing answered.
const FAILED_CALL: CallRow = {
  id: '019b7680-0064-7000-8000-0000000000b1', call_id: '019b7680-0064-7000-8000-0000000000b1', attempt: 1,
  started_at: iso(AGENT_START - 2 * HOUR), operation: 'support.reply', model: 'small-1', vendor: 'fake-a', status: 'error',
  error_kind: 'rate_limit', cost_usd: 0,
};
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

const USERS: UserSummary[] = ['user-7', 'user-8'].map((id) => {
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
  { method: 'GET', path: '/admin/v1/users', reply: (req) => page(USERS.filter((u) => inWindow(u.last_at, req.query)), req.query, 'users') },
  {
    method: 'GET',
    path: /^\/admin\/v1\/users\/([^/]+)$/,
    reply: (_req, m) => {
      const u = USERS.find((x) => x.user_id === decodeURIComponent(m![1]));
      return u ? { body: { user: u, sessions: SESSIONS.filter((s) => s.user_id === u.user_id) } } : notFound(`user ${decodeURIComponent(m![1])} is not stored`);
    },
  },
];
