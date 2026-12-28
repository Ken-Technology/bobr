// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The six spans of examples/traces/agent-run.json as the API answers them: an agent run of
// support-bot that called a model, looked up an order, searched the knowledge base, failed a
// refund, and called a model through the gateway, which fell back from fake-a to fake-b: call 23 of
// the calls fixtures, whose trace this is, so the step, its call panel and the panel's trace link
// agree. The model call the run made itself names its vendor as an app's instrumentation does
// (gen_ai.provider.name), the vendor of its ledger row. Each span's text answers GET
// .../spans/<span_id>. Every other trace of the list opens as
// these spans fitted to its row (runOf), every other trace id of a call opens as bobr builds a trace
// from its ledger rows (callTrace), and every trace answers its agent graph (graphOf). Only fixtures
// mode and tests load this file.
import type { components } from '../../api/schema';
import type { CallRow } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { callRowsOf } from '../calls/fixtures';
import type { TraceScore } from './Feedback';
import { AGENT_START, AGENT_TRACE, listFixtures, RUN_MS, runCallsOf, summary, TRACES } from './fixtures_list';
import type { TraceSummary } from './list';
import type { CallNode, SpanDetail, TraceDetail, TraceSpan } from './traces';

export { AGENT_TRACE };
type TraceGraph = components['schemas']['TraceGraph'];
type GraphNode = components['schemas']['GraphNode'];
type GraphEdge = components['schemas']['GraphEdge'];

const ROOT = 'b7ad6b7169203331';
// at is the time ms into the agent run.
export const at = (ms: number) => new Date(AGENT_START + ms).toISOString();

function span(n: number, spanId: string, name: string, type: TraceSpan['type'], startMS: number, endMS: number,
  over: Partial<TraceSpan> = {}): TraceSpan {
  return {
    id: `019b7680-${(n * 100).toString(16).padStart(4, '0')}-7000-8000-00000000000${n}`, trace_id: AGENT_TRACE, span_id: spanId,
    parent_span_id: n === 1 ? '' : ROOT, name, type, kind: 'internal', started_at: at(startMS), ended_at: at(endMS),
    latency_ms: endMS - startMS, status: 'unset', level: 'default', service: 'support-bot', has_text: false, sensitive: false,
    caller: 'support-bot', received_at: at(600_000), cost_usd: 0, input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0,
    reasoning_tokens: 0, output_tokens: 0, calls: 0, ...over,
  };
}

// S2 became a ledger row of its own; S6 is the app's client span around call 23, whose two ledger rows
// make the call node below. Each span's cost and tokens are over its subtree.
const S2_COST = { cost_usd: 0.0012, input_tokens: 820, output_tokens: 64, calls: 1 };
const S6_COST = { cost_usd: 0.025767, input_tokens: 1919, cache_read_tokens: 1920, reasoning_tokens: 743, output_tokens: 207, calls: 1 };

export const AGENT_SPANS: TraceSpan[] = [
  span(1, ROOT, 'invoke_agent support-bot', 'agent', 0, RUN_MS, {
    agent: 'support-bot', has_text: true, user_id: 'user-7', session_id: 'sess-42', tags: ['beta'],
    attributes: { 'gen_ai.operation.name': 'invoke_agent', 'gen_ai.agent.name': 'support-bot' },
    cost_usd: 0.026967, input_tokens: 2739, cache_read_tokens: 1920, reasoning_tokens: 743, output_tokens: 271, calls: 2,
  }),
  span(2, '00f067aa0ba90201', 'chat', 'generation', 100, 900,
    { kind: 'client', operation: 'support-bot.chat', model: 'small-1', call_id: '019b7680-0064-7000-8000-000000000002', has_text: true,
      attributes: { 'gen_ai.provider.name': 'fake-a' }, ...S2_COST }),
  span(3, '00f067aa0ba90202', 'execute_tool lookup_order', 'tool', 950, 1100, { tool: 'lookup_order', has_text: true }),
  span(4, '00f067aa0ba90203', 'retrieval', 'retriever', 1100, 1300, { has_text: true }),
  span(5, '00f067aa0ba90204', 'execute_tool refund', 'tool', 1300, 1400, {
    tool: 'refund', status: 'error', level: 'error', error_type: 'PermissionDenied', has_text: true,
    events: [{ name: 'exception', at: at(1390), attributes: { 'exception.type': 'PermissionDenied' } }],
  }),
  span(6, '00f067aa0ba90205', 'chat', 'generation', 1450, 3650, { kind: 'client', via_gateway: true, model: 'large-1', ...S6_COST }),
];

// AGENT_CALL is call 23 of the calls fixtures as the trace's call node: fake-a answered with a rate
// limit and the gateway fell back to fake-b, both in tier 0, as the screen shows it. Its fields are its last
// attempt's; its cost and tokens are over both.
export const AGENT_CALL: CallNode = {
  node_id: '9e1d4c2b7a6f0006', parent_span_id: '00f067aa0ba90205', call_id: '0194a3c0-5e1d-7a00-8000-000000000171',
  operation: 'support.reply', group: 'support', variant: 'default', model: 'large-1', status: 'ok', fell_back: true, cache_status: 'off',
  prompt: 'support/reply-system@1', experiment: '', payer: 'operator', privacy: 'zdr', ...S6_COST, cache_write_tokens: 0,
  latency_ms: 1931, ttft_ms: 741, started_at: at(1460),
  attempts: [
    {
      span_id: '00f067aa0ba90206', row_id: '0194a3c0-5e1d-7a00-8000-000000000171', tier: 0, vendor: 'fake-a', vendor_model: 'fake-a/large-1',
      status: 'error', error_kind: 'rate_limit', latency_ms: 180, cost_usd: 0,
    },
    {
      span_id: '00f067aa0ba90207', row_id: '0194a3c0-5e1d-7a00-8000-000000000172', tier: 0, vendor: 'fake-b', vendor_model: 'large-1-b',
      status: 'ok', latency_ms: 1931, cost_usd: 0.025767,
    },
  ],
};

// stepsOf is the steps table of spans: one line per type and name in order of appearance, its p95 the
// largest run (these traces have no step with 20 runs), its cost over each run's subtree.
function stepsOf(spans: TraceSpan[]): TraceDetail['steps'] {
  const steps = new Map<string, TraceDetail['steps'][number]>();
  for (const s of spans) {
    const st = steps.get(`${s.type}:${s.name}`) ?? { type: s.type, name: s.name, count: 0, errors: 0, p95_ms: 0, total_ms: 0, cost_usd: 0 };
    steps.set(`${s.type}:${s.name}`, {
      ...st, count: st.count + 1, errors: st.errors + (s.status === 'error' ? 1 : 0), p95_ms: Math.max(st.p95_ms, s.latency_ms),
      total_ms: st.total_ms + s.latency_ms, cost_usd: Math.round((st.cost_usd + s.cost_usd) * 1e9) / 1e9,
    });
  }
  return [...steps.values()];
}

export const AGENT_DETAIL: TraceDetail = {
  trace: TRACES.find((t) => t.trace_id === AGENT_TRACE)!,
  spans: AGENT_SPANS,
  calls: [AGENT_CALL],
  steps: stepsOf(AGENT_SPANS),
  failing: [{
    id: '00f067aa0ba90204', kind: 'span', type: 'tool', name: 'execute_tool refund', error_type: 'PermissionDenied', depth: 1,
    error_text: 'refund not allowed for order 1234',
  }],
};

// runOf is a list row's trace: the agent run's spans under the row's id, root span and agent, moved to
// its start and stretched to its duration. Its two model-call steps are the run's two rows of the ledger
// (runCallsOf), which bobr ingested from these spans: each names its row, has the row's cost and tokens, and names
// the row's vendor as its instrumentation wrote it. A
// failed row keeps the failed refund; any other leaves the refund out. The run called no model through the
// gateway, so it has no call node.
// The root span is named by its agent. A row named otherwise is a trace its app named, and the root says
// so (trace_name). A row whose root failed (root_status) has a failed root span, after the refund in the
// steps that failed.
function runOf(t: TraceSummary): TraceDetail {
  const agent = t.agents[0] ?? t.name.replace(/^invoke_agent /, '');
  const rootName = `invoke_agent ${agent}`;
  const rootFailed = t.root_status === 'error';
  const start = Date.parse(t.started_at);
  const time = (iso: string) => new Date(start + Math.round(((Date.parse(iso) - AGENT_START) * t.duration_ms) / RUN_MS)).toISOString();
  const failed = t.status === 'error';
  const root = t.root_span_id ?? '';
  const [first, second] = runCallsOf(t.trace_id).map((r) => ({
    call_id: r.id, operation: r.operation, cost_usd: r.cost_usd ?? 0, input_tokens: r.usage?.input_tokens ?? 0,
    cache_read_tokens: r.usage?.cache_read_tokens ?? 0, output_tokens: r.usage?.output_tokens ?? 0,
    ...(r.vendor && { attributes: { 'gen_ai.provider.name': r.vendor } }),
  }));
  const [s1, s2, s3, s4, s5, s6] = AGENT_SPANS;
  const spans = [
    {
      ...s1, span_id: root, name: rootName, ...(t.name !== rootName && { trace_name: t.name }), agent, user_id: t.user_id,
      session_id: t.session_id, tags: t.tags,
      attributes: { 'gen_ai.operation.name': 'invoke_agent', 'gen_ai.agent.name': agent }, cost_usd: t.cost_usd, input_tokens: t.input_tokens,
      cache_read_tokens: t.cache_read_tokens, reasoning_tokens: t.reasoning_tokens, output_tokens: t.output_tokens,
      ...(rootFailed && { status: 'error' as const, level: 'error' as const, error_type: 'ToolError' }),
    },
    { ...s2, ...first },
    s3, s4, ...(failed ? [s5] : []),
    { ...s6, via_gateway: false, reasoning_tokens: t.reasoning_tokens, ...second },
  ].map((s, i): TraceSpan => ({
    ...s, trace_id: t.trace_id, parent_span_id: i ? root : '', service: agent, caller: agent,
    started_at: time(s.started_at), ended_at: time(s.ended_at), latency_ms: Date.parse(time(s.ended_at)) - Date.parse(time(s.started_at)),
    received_at: new Date(start + 600_000).toISOString(), events: s.events?.map((e) => ({ ...e, at: time(e.at) })),
  }));
  // The steps that failed, the deepest first: the refund, then the root when it failed too.
  const failing: TraceDetail['failing'] = failed ? [
    ...AGENT_DETAIL.failing,
    ...(rootFailed ? [{ id: root, kind: 'span' as const, type: 'agent', name: rootName, error_type: 'ToolError', depth: 0 }] : []),
  ] : [];
  return { trace: t, spans, calls: [], steps: stepsOf(spans), failing };
}

const hex16 = (uuid: string) => uuid.replace(/-/g, '').slice(-16);
const usd = (v: number) => Math.round(v * 1e9) / 1e9;
const startOf = (r: CallRow) => Date.parse(r.started_at!);
const endOf = (r: CallRow) => startOf(r) + (r.latency_ms ?? 0);
type Tokens = Pick<TraceSpan, 'input_tokens' | 'cache_read_tokens' | 'cache_write_tokens' | 'reasoning_tokens' | 'output_tokens'>;
const tokensOf = (rows: CallRow[]): Tokens => {
  const sum = (f: (u: NonNullable<CallRow['usage']>) => number | undefined) => rows.reduce((a, r) => a + (r.usage ? f(r.usage) ?? 0 : 0), 0);
  return {
    input_tokens: sum((u) => u.input_tokens), cache_read_tokens: sum((u) => u.cache_read_tokens),
    cache_write_tokens: sum((u) => (u.cache_write_tokens ?? 0) + (u.cache_write_long_tokens ?? 0)),
    reasoning_tokens: sum((u) => u.reasoning_tokens), output_tokens: sum((u) => u.output_tokens),
  };
};

// nodeOf is one call's rows, in attempt order, as a call node (internal/traces/calls.go): its fields
// its last attempt's, its cost and tokens over every attempt, under no span.
function nodeOf(rows: CallRow[]): CallNode {
  const [first, last] = [rows[0], rows[rows.length - 1]];
  return {
    node_id: `9e1d${hex16(first.call_id!).slice(4)}`, parent_span_id: '', call_id: first.call_id!, operation: last.operation!,
    group: last.group, variant: last.variant, model: last.model, status: last.status!, fell_back: rows.some((r) => r.fell_back),
    cache_status: last.cache_status, payer: last.payer, privacy: last.privacy,
    ...(last.prompt_name && { prompt: `${last.prompt_name}@${last.prompt_version}` }),
    cost_usd: usd(rows.reduce((a, r) => a + (r.cost_usd ?? 0), 0)), ...tokensOf(rows),
    latency_ms: Math.max(...rows.map(endOf)) - startOf(first), ttft_ms: last.ttft_ms, started_at: first.started_at!,
    attempts: rows.map((r) => ({
      span_id: hex16(r.id!), row_id: r.id!, tier: r.tier ?? 0, vendor: r.vendor ?? '', vendor_model: r.vendor_model ?? '', status: r.status!,
      ...(r.error_kind && { error_kind: r.error_kind }), latency_ms: r.latency_ms ?? 0, cost_usd: r.cost_usd ?? 0,
    })),
  };
}

// runOfNode is a call node as the run graphOf and stepsOf count: a generation step named by its operation.
const runOfNode = (n: CallNode): TraceSpan => span(1, n.node_id, n.operation, 'generation', 0, 0, {
  id: n.call_id, trace_id: '', parent_span_id: n.parent_span_id, started_at: n.started_at,
  ended_at: new Date(Date.parse(n.started_at) + n.latency_ms).toISOString(), latency_ms: n.latency_ms,
  status: n.status === 'ok' ? 'unset' : 'error', service: '', caller: '', cost_usd: n.cost_usd, input_tokens: n.input_tokens,
  output_tokens: n.output_tokens, calls: 1,
});

// callTrace is a trace no list row is, as GET /admin/v1/traces/{trace_id} builds it from the calls
// fixtures' rows with its id (internal/api/traces.go). A gateway call whose app sent no spans is a call
// node under no span. A row ingested from an app's OTLP span comes with that span, which bobr also
// keeps: a model-call span that names the row, so the row joins the span and makes no node. Neither is
// a listed trace, so the summary is built on the read and is stale. undefined when no row has the id.
function callTrace(id: string): TraceDetail | undefined {
  const rows = callRowsOf(id).sort((a, b) => startOf(a) - startOf(b) || (a.attempt ?? 0) - (b.attempt ?? 0));
  if (!rows.length) return undefined;
  const spans = rows.filter((r) => r.source === 'otel').map((r): TraceSpan => {
    const app = r.operation!.split('.')[0];
    return span(1, hex16(r.id!), `${r.type === 'embedding' ? 'embeddings' : 'chat'} ${r.model}`, 'generation', 0, 0, {
      id: r.id!, trace_id: id, kind: 'client', started_at: r.started_at!, ended_at: new Date(endOf(r)).toISOString(), latency_ms: r.latency_ms ?? 0,
      ...(r.status !== 'ok' && { status: 'error', level: 'error', error_type: r.error_kind }), service: app, caller: app,
      received_at: new Date(endOf(r) + 2000).toISOString(), operation: r.operation, model: r.model, call_id: r.id,
      cost_usd: r.cost_usd ?? 0, ...tokensOf([r]), calls: 1,
    });
  });
  const ids = [...new Set(rows.filter((r) => r.source !== 'otel').map((r) => r.call_id!))];
  const calls = ids.map((c) => nodeOf(rows.filter((r) => r.call_id === c)));
  const failing: TraceDetail['failing'] = [
    ...spans.filter((s) => s.status === 'error').map((s) => ({ id: s.span_id, kind: 'span' as const, type: s.type, name: s.name, error_type: s.error_type ?? '', depth: 0 })),
    ...calls.filter((n) => n.status !== 'ok').map((n) => {
      const last = rows.filter((r) => r.call_id === n.call_id).at(-1)!;
      return { id: n.node_id, kind: 'call' as const, type: 'generation', name: n.operation, error_type: last.error_kind ?? '', depth: 0,
        ...(!last.sensitive && last.error_message && { error_text: last.error_message }) };
    }),
  ];
  const start = startOf(rows[0]);
  const uniq = (xs: (string | undefined)[]) => [...new Set(xs.filter((x): x is string => !!x))];
  const trace = summary(0, {
    trace_id: id, root_span_id: spans[0]?.span_id, name: spans[0]?.name ?? rows[0].operation!, started_at: rows[0].started_at!,
    duration_ms: Math.max(...rows.map(endOf)) - start, status: failing.length ? 'error' : 'ok', errors: failing.length,
    spans: spans.length, calls: new Set(rows.map((r) => r.call_id)).size, cost_usd: usd(rows.reduce((a, r) => a + (r.cost_usd ?? 0), 0)),
    ...tokensOf(rows), user_id: undefined, session_id: undefined, operations: uniq(rows.map((r) => r.operation)),
    models: uniq(rows.map((r) => r.model)), names: uniq([...spans.map((s) => s.name), ...calls.map((n) => n.operation)]), tools: [], agents: [],
    failed_steps: uniq(failing.map((f) => f.name)), sensitive: rows.some((r) => r.sensitive), updated_at: new Date().toISOString(), stale: true,
  });
  return { trace, spans, calls, steps: stepsOf([...spans, ...calls.map(runOfNode)]), failing };
}

// graphOf is a trace's agent graph as internal/traces/graph.go builds it, for these traces: no
// events, no folds, every call node merged into its span through bobr, which takes the node's
// operation as its name, a call node no span took a run of its own, and no step nested in itself.
// Aggregated, a node is a step ("type:name"); expanded, a run (its span id). A node's cost and tokens
// leave out its children's; its subtree cost keeps them. p95 is the largest run, as in stepsOf.
export function graphOf(d: TraceDetail, mode: TraceGraph['mode']): TraceGraph {
  const took = (n: CallNode) => d.spans.some((s) => s.via_gateway && s.span_id === n.parent_span_id)
    && d.calls.filter((c) => c.parent_span_id === n.parent_span_id).length === 1;
  const runs = [...d.spans, ...d.calls.filter((n) => !took(n)).map(runOfNode)];
  const kids = (id: string) => runs.filter((s) => s.parent_span_id === id);
  const call = (s: TraceSpan) => (s.via_gateway ? d.calls.find((c) => c.parent_span_id === s.span_id) : undefined);
  const name = (s: TraceSpan) => call(s)?.operation ?? s.name;
  const key = (s: TraceSpan) => (mode === 'expanded' ? s.span_id : `${s.type}:${name(s)}`);
  const failed = (s: TraceSpan) => s.status === 'error' || (call(s)?.status ?? 'ok') !== 'ok';
  const below = (s: TraceSpan): boolean => failed(s) || kids(s.span_id).some(below);
  const nodes = new Map<string, GraphNode>();
  for (const s of runs) {
    const under = kids(s.span_id);
    const own = (f: 'cost_usd' | 'input_tokens' | 'output_tokens') => s[f] - under.reduce((a, c) => a + c[f], 0);
    const n = nodes.get(key(s)) ?? {
      id: key(s), type: s.type, name: name(s), count: 0, errors: 0, total_ms: 0, p95_ms: 0, cost_usd: 0, input_tokens: 0, output_tokens: 0,
      subtree_cost_usd: 0, first_started_at: s.started_at, max_in_parent: 0, max_in_a_row: 0, loop: false, span_ids: [],
    };
    nodes.set(key(s), {
      ...n, count: n.count + 1, errors: n.errors + (failed(s) ? 1 : 0), total_ms: n.total_ms + s.latency_ms, p95_ms: Math.max(n.p95_ms, s.latency_ms),
      cost_usd: usd(n.cost_usd + own('cost_usd')), input_tokens: n.input_tokens + own('input_tokens'), output_tokens: n.output_tokens + own('output_tokens'),
      subtree_cost_usd: usd(n.subtree_cost_usd + s.cost_usd), span_ids: [...n.span_ids, s.span_id],
    });
  }
  // Each run's children in start order, and the roots as one group with no calls edges: runs per
  // parent and in a row, a calls edge from the parent, a next edge from the sibling before.
  const edges = new Map<string, GraphEdge>();
  const add = (from: string, to: string, kind: GraphEdge['kind'], back: boolean, failing: boolean) => {
    const e = edges.get(`${from} ${to} ${kind}`) ?? { from, to, kind, count: 0, back: false, failing: false };
    edges.set(`${from} ${to} ${kind}`, { ...e, count: e.count + 1, back: e.back || back, failing: e.failing || failing });
  };
  for (const p of [undefined, ...runs]) {
    const group = kids(p?.span_id ?? '');
    const per = new Map<string, number>();
    const first = new Map<string, number>();
    let run = 0;
    group.forEach((c, j) => {
      const k = key(c);
      const prev = j > 0 ? key(group[j - 1]) : undefined;
      if (!first.has(k)) first.set(k, j);
      per.set(k, (per.get(k) ?? 0) + 1);
      run = prev === k ? run + 1 : 1;
      const n = nodes.get(k)!;
      n.max_in_parent = Math.max(n.max_in_parent, per.get(k)!);
      n.max_in_a_row = Math.max(n.max_in_a_row, run);
      if (p) add(key(p), k, 'calls', false, below(c));
      if (prev !== undefined) add(prev, k, 'next', k === prev || first.get(k)! < first.get(prev)!, false);
    });
  }
  const placed = [...nodes.values()].map((n) => ({ ...n, loop: n.max_in_parent > 9 || n.max_in_a_row > 4 }))
    .sort((a, b) => Date.parse(a.first_started_at) - Date.parse(b.first_started_at) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  const place = new Map(placed.map((n, i) => [n.id, i]));
  return {
    trace_id: d.trace.trace_id, mode, folded: 0, truncated: false, nodes: placed,
    edges: [...edges.values()].sort((a, b) => place.get(a.from)! - place.get(b.from)! || place.get(a.to)! - place.get(b.to)! || (a.kind < b.kind ? -1 : 1)),
  };
}

const QUESTION = 'Where is order 1234? I would like a refund.';
const ANSWER = 'Order 1234 shipped yesterday, so I cannot refund it yet. It arrives tomorrow.';

// The request and response of S2 in bobr's canonical shapes, as the calls screen's capture.ts reads them.
const S2_REQUEST = JSON.stringify({
  system: [{ type: 'text', text: 'You are support-bot. Look orders up before you answer.' }],
  messages: [{ role: 'user', content: [{ type: 'text', text: 'Where is order 1234?' }] }],
});
const S2_RESPONSE = JSON.stringify({ content: [], tool_calls: [{ name: 'lookup_order', arguments: { order_id: '1234' } }], finish_reason: 'tool_calls' });

const text = (input: unknown, output: unknown): Pick<SpanDetail, 'text_format' | 'input' | 'output'> => ({ text_format: 'span', input, output });

const TEXTS: Record<string, Pick<SpanDetail, 'text_format' | 'input' | 'output'>> = {
  [ROOT]: text({ 'input.value': QUESTION }, { 'output.value': ANSWER }),
  '00f067aa0ba90201': { text_format: 'call', input: S2_REQUEST, output: S2_RESPONSE },
  '00f067aa0ba90202': text({ 'gen_ai.tool.call.arguments': { order_id: '1234' } },
    { 'gen_ai.tool.call.result': { order_id: '1234', status: 'shipped', shipped_at: '2025-12-31' } }),
  '00f067aa0ba90203': text({ 'retrieval.query': 'refund policy for shipped orders' }, {
    'retrieval.documents': [
      { id: 'kb-12', score: 0.82, content: 'A shipped order can be refunded once it arrives.' },
      { id: 'kb-31', score: 0.64, content: 'Refunds go back to the card the order was paid with.' },
    ],
  }),
  '00f067aa0ba90205': { text_format: 'none', input: null, output: null },
};

// refundText is S5's text, its exception thrown at time.
const refundText = (time: string) => text({ 'gen_ai.tool.call.arguments': { order_id: '1234' } }, {
  status_message: 'refund not allowed for order 1234',
  exceptions: [{
    type: 'PermissionDenied', message: 'refund not allowed for order 1234', time,
    stacktrace: 'PermissionDenied: refund not allowed for order 1234\n  at refund (tools/refund.py:42)',
  }],
});

// textOf is a span's text: the agent run's, in a row's trace under the row's agent, the refund
// failing when the span's exception event says. A row's root has the row's own span id.
function textOf(s: TraceSpan): Pick<SpanDetail, 'text_format' | 'input' | 'output'> {
  const t = s.span_id === '00f067aa0ba90204' && s.events?.length ? refundText(s.events[0].at) : TEXTS[s.parent_span_id ? s.span_id : ROOT];
  return s.service === 'support-bot' ? t : JSON.parse(JSON.stringify(t).replaceAll('support-bot', s.service ?? ''));
}

const notFound = (message: string) => ({ status: 404, body: { error: { code: 'not_found', message } } });

type TraceComment = components['schemas']['TraceComment'];
type CommentInput = components['schemas']['CommentInput'];

// FEEDBACK_TRACE is the trace the demo's scores and comment are on: the newest failed run after the
// agent run, which is sensitive and so keeps no comment.
export const FEEDBACK_TRACE = TRACES[5].trace_id;

// feedbackFixtures answers trace's scores and comments from lists of their own, so each test starts
// from the same two scores and one comment; `fixtures` keeps one copy for the demo, on FEEDBACK_TRACE.
// trace is a failed trace of the list, with S5. helpfulness is a score on the trace, so S1, the root,
// shows it; correct is feedback on S5. A comment added here is ana@example.com's, the base fixtures' person.
export function feedbackFixtures(trace = AGENT_TRACE): FixtureRoute[] {
  const start = Date.parse(TRACES.find((t) => t.trace_id === trace)!.started_at);
  const after = (ms: number) => new Date(start + ms).toISOString();
  const scores: TraceScore[] = [
    { id: '019b7680-5c00-7000-8000-000000000001', name: 'helpfulness', source: 'imported', state: 'scored', value: 0.9, choice: 'good',
      created_at: after(660_000), trace_id: trace },
    { id: '019b7680-5c00-7000-8000-000000000002', name: 'correct', source: 'feedback', state: 'scored', value: 0,
      comment: 'It said it could refund.', created_at: after(720_000), trace_id: trace, span_id: '00f067aa0ba90204' },
  ];
  const comments: TraceComment[] = [
    { id: '019b7680-c000-7000-8000-000000000001', trace_id: trace, span_id: '00f067aa0ba90204', author: 'ana@example.com',
      text: 'refund tool lacks permission', created_at: after(780_000), can_delete: true },
  ];
  // An added score or comment numbers on from the seeded ones, so no two share an id.
  let n = Math.max(scores.length, comments.length);
  const next = () => `${(++n).toString(16).padStart(12, '0')}`;
  return [
    {
      method: 'GET',
      path: /^\/admin\/v1\/traces\/([0-9a-f]{32})\/scores$/,
      reply: (req, m) => ({ body: { scores: scores.filter((s) => s.trace_id === m![1] && (!req.query.get('span') || s.span_id === req.query.get('span'))) } }),
    },
    {
      method: 'POST',
      path: '/v1/scores',
      reply: (req) => {
        const added = (JSON.parse(req.body ?? '{}') as { scores: Partial<TraceScore>[] }).scores.map((s): TraceScore => ({
          ...s, id: `019b7680-5c00-7000-8000-${next()}`, name: s.name ?? '', source: 'feedback', state: 'scored', created_at: new Date().toISOString(),
        }));
        scores.push(...added);
        return { body: { scores: added } };
      },
    },
    {
      method: 'GET',
      path: '/admin/v1/comments',
      reply: (req) => {
        const trace = req.query.get('trace');
        const span = req.query.get('span');
        return { body: { comments: comments.filter((c) => c.trace_id === trace && (!span || c.span_id === span)) } };
      },
    },
    {
      method: 'POST',
      path: '/admin/v1/comments',
      reply: (req) => {
        const input = JSON.parse(req.body ?? '{}') as CommentInput;
        const length = [...(input.text ?? '')].length;
        if (length < 1 || length > 4000) {
          return { status: 400, body: { error: { code: 'invalid', message: 'text must be 1 to 4,000 characters' } } };
        }
        const c: TraceComment = {
          ...input, id: `019b7680-c000-7000-8000-${next()}`, author: 'ana@example.com', created_at: new Date().toISOString(), can_delete: true,
        };
        comments.push(c);
        return { status: 201, body: c };
      },
    },
    {
      method: 'DELETE',
      path: /^\/admin\/v1\/comments\/([0-9a-f-]{36})$/,
      reply: (_req, m) => {
        const i = comments.findIndex((c) => c.id === m![1]);
        if (i < 0) return notFound(`comment ${m![1]} is not stored`);
        comments.splice(i, 1);
        return { body: { id: m![1], deleted: true } };
      },
    },
  ];
}

// DETAILS holds every trace the list serves: the agent run, and each other row's trace from its row.
// detailOf is one of them, else the trace of the calls with the id, else undefined: not stored.
const DETAILS = new Map(TRACES.map((t) => [t.trace_id, t.trace_id === AGENT_TRACE ? AGENT_DETAIL : runOf(t)]));
const detailOf = (id: string) => DETAILS.get(id) ?? callTrace(id);

export const fixtures: FixtureRoute[] = [
  ...listFixtures,
  ...feedbackFixtures(FEEDBACK_TRACE),
  {
    method: 'GET',
    path: /^\/admin\/v1\/traces\/([0-9a-f]{32})$/,
    reply: (_req, m) => {
      const d = detailOf(m![1]);
      return d ? { body: d } : notFound(`trace ${m![1]} is not stored`);
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/traces\/([0-9a-f]{32})\/graph$/,
    reply: (req, m) => {
      const d = detailOf(m![1]);
      return d ? { body: graphOf(d, req.query.get('mode') === 'expanded' ? 'expanded' : 'aggregated') } : notFound(`trace ${m![1]} is not stored`);
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/traces\/([0-9a-f]{32})\/spans\/([0-9a-f]{16})$/,
    reply: (_req, m) => {
      const s = detailOf(m![1])?.spans.find((x) => x.span_id === m![2]);
      if (!s) return notFound(`span ${m![2]} is not stored`);
      // An ingested model-call span kept no text: its call kept no capture.
      const text = DETAILS.has(m![1]) ? textOf(s) : { text_format: 'none' as const, input: null, output: null };
      return { body: { span: s, ...text, truncated: false, media: [] } satisfies SpanDetail };
    },
  },
];
