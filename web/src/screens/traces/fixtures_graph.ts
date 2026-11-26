// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The agent graphs the Graph tab's tests answer GET /admin/v1/traces/<trace_id>/graph with: the
// support-bot run of fixtures.ts ($T) and loop-bot's loop trace, aggregated and expanded, and a wide
// graph for the layout and the truncated note. Only tests load this file: fixtures mode takes only
// fixtures.ts.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { AGENT_SPANS, AGENT_TRACE } from './fixtures';
import type { TraceDetail, TraceSpan } from './traces';

export type TraceGraph = components['schemas']['TraceGraph'];
export type GraphNode = components['schemas']['GraphNode'];
export type GraphEdge = components['schemas']['GraphEdge'];

const T0 = Date.parse('2026-01-01T00:00:00Z');
const at = (ms: number) => new Date(T0 + ms).toISOString();

// gnode is a node of one run, 0 elsewhere; over sets the rest.
export function gnode(id: string, over: Partial<GraphNode> = {}): GraphNode {
  return {
    id, type: 'tool', name: id, count: 1, errors: 0, total_ms: 0, p95_ms: 0, cost_usd: 0, input_tokens: 0, output_tokens: 0,
    subtree_cost_usd: 0, first_started_at: at(0), max_in_parent: 1, max_in_a_row: 1, loop: false, span_ids: [id], ...over,
  };
}

export function gedge(from: string, to: string, kind: GraphEdge['kind'] = 'calls', over: Partial<GraphEdge> = {}): GraphEdge {
  return { from, to, kind, count: 1, back: false, failing: false, ...over };
}

// $T aggregated: the root called five steps; S2 to S6 ran one after the other; the refund failed.
export const AGENT_ROOT = 'agent:invoke_agent support-bot';
export const AGENT_REFUND = 'tool:execute_tool refund';
const AGENT_STEPS: [string, Partial<GraphNode>][] = [
  [AGENT_ROOT, { type: 'agent', name: 'invoke_agent support-bot', total_ms: 2000, p95_ms: 2000, subtree_cost_usd: 0.0106,
    first_started_at: at(0), span_ids: ['b7ad6b7169203331'] }],
  ['generation:chat', { type: 'generation', name: 'chat', total_ms: 800, p95_ms: 800, cost_usd: 0.0012, input_tokens: 820,
    output_tokens: 64, subtree_cost_usd: 0.0012, first_started_at: at(100), span_ids: ['00f067aa0ba90201'] }],
  ['tool:execute_tool lookup_order', { type: 'tool', name: 'execute_tool lookup_order', total_ms: 150, p95_ms: 150,
    first_started_at: at(950), span_ids: ['00f067aa0ba90202'] }],
  ['retriever:retrieval', { type: 'retriever', name: 'retrieval', total_ms: 200, p95_ms: 200, first_started_at: at(1100),
    span_ids: ['00f067aa0ba90203'] }],
  [AGENT_REFUND, { type: 'tool', name: 'execute_tool refund', errors: 1, total_ms: 100, p95_ms: 100, first_started_at: at(1300),
    span_ids: ['00f067aa0ba90204'] }],
  ['generation:support.reply', { type: 'generation', name: 'support.reply', total_ms: 500, p95_ms: 500, cost_usd: 0.0094,
    input_tokens: 1480, output_tokens: 212, subtree_cost_usd: 0.0094, first_started_at: at(1450), span_ids: ['00f067aa0ba90205'] }],
];
const agentIds = AGENT_STEPS.map(([id]) => id);

export const graphAgentRun: TraceGraph = {
  trace_id: AGENT_TRACE, mode: 'aggregated', folded: 0, truncated: false,
  nodes: AGENT_STEPS.map(([id, over]) => gnode(id, over)),
  edges: [
    ...agentIds.slice(1).map((id) => gedge(AGENT_ROOT, id, 'calls', { failing: id === AGENT_REFUND })),
    ...agentIds.slice(1, -1).map((id, i) => gedge(id, agentIds[i + 2], 'next')),
  ],
};

// $T expanded: the same nodes, each named by its run's span id.
const runOf = new Map(graphAgentRun.nodes.map((n) => [n.id, n.span_ids[0]]));
export const graphAgentRunExpanded: TraceGraph = {
  ...graphAgentRun, mode: 'expanded',
  nodes: graphAgentRun.nodes.map((n) => ({ ...n, id: n.span_ids[0] })),
  edges: graphAgentRun.edges.map((e) => ({ ...e, from: runOf.get(e.from)!, to: runOf.get(e.to)! })),
};

// The loop trace: loop-bot called a model and looked an order up twelve times in a row.
export const LOOP_TRACE = '4bf92f3577b34da6a3ce929d0e0e4736';
export const LOOP_ROOT = 'agent:invoke_agent loop-bot';
export const LOOP_CHAT = 'generation:chat';
export const LOOP_LOOKUP = 'tool:execute_tool lookup_order';
const LOOP_ROOT_SPAN = '5c3e9a7d1b2f4060';
// run k (1 to 24) is the k-th step under the root: odd ones chat, even ones lookup_order.
export const loopRun = (k: number) => `00f067aa0bb9${k.toString(16).padStart(4, '0')}`;
const RUNS = 12;
const chatRuns = Array.from({ length: RUNS }, (_, i) => loopRun(2 * i + 1));
const lookupRuns = Array.from({ length: RUNS }, (_, i) => loopRun(2 * i + 2));
const startOf = (k: number) => 100 + Math.floor((k - 1) / 2) * 2000 + (k % 2 ? 0 : 850);
const isChat = (k: number) => k % 2 === 1;

export const graphLoop: TraceGraph = {
  trace_id: LOOP_TRACE, mode: 'aggregated', folded: 0, truncated: false,
  nodes: [
    gnode(LOOP_ROOT, { type: 'agent', name: 'invoke_agent loop-bot', total_ms: 24_000, p95_ms: 24_000, subtree_cost_usd: 0.0144,
      span_ids: [LOOP_ROOT_SPAN] }),
    gnode(LOOP_CHAT, { type: 'generation', name: 'chat', count: RUNS, total_ms: 9600, p95_ms: 800, cost_usd: 0.0144, input_tokens: 9840,
      output_tokens: 768, subtree_cost_usd: 0.0144, first_started_at: at(100), max_in_parent: RUNS, max_in_a_row: 1, loop: true,
      span_ids: chatRuns }),
    gnode(LOOP_LOOKUP, { type: 'tool', name: 'execute_tool lookup_order', count: RUNS, total_ms: 1800, p95_ms: 150,
      first_started_at: at(950), max_in_parent: RUNS, max_in_a_row: 1, loop: true, span_ids: lookupRuns }),
  ],
  edges: [
    gedge(LOOP_ROOT, LOOP_CHAT, 'calls', { count: RUNS }),
    gedge(LOOP_ROOT, LOOP_LOOKUP, 'calls', { count: RUNS }),
    gedge(LOOP_CHAT, LOOP_LOOKUP, 'next', { count: RUNS }),
    gedge(LOOP_LOOKUP, LOOP_CHAT, 'next', { count: RUNS - 1, back: true }),
  ],
};

// graphLoopExpanded is the loop trace with a node per run: the root and its 24 runs, each called by
// the root and each followed by the next.
export function graphLoopExpanded(): TraceGraph {
  const runs = Array.from({ length: 2 * RUNS }, (_, i) => i + 1);
  return {
    trace_id: LOOP_TRACE, mode: 'expanded', folded: 0, truncated: false,
    nodes: [
      gnode(LOOP_ROOT_SPAN, { type: 'agent', name: 'invoke_agent loop-bot', total_ms: 24_000, p95_ms: 24_000, subtree_cost_usd: 0.0144 }),
      ...runs.map((k) => gnode(loopRun(k), isChat(k)
        ? { type: 'generation', name: 'chat', total_ms: 800, p95_ms: 800, cost_usd: 0.0012, subtree_cost_usd: 0.0012, first_started_at: at(startOf(k)) }
        : { type: 'tool', name: 'execute_tool lookup_order', total_ms: 150, p95_ms: 150, first_started_at: at(startOf(k)) })),
    ],
    edges: [
      ...runs.map((k) => gedge(LOOP_ROOT_SPAN, loopRun(k))),
      ...runs.slice(1).map((k) => gedge(loopRun(k - 1), loopRun(k), 'next')),
    ],
  };
}

// graphWide is a root and n single-run tool nodes it called, expanded.
export function graphWide(n: number, traceId = AGENT_TRACE): TraceGraph {
  const tools = Array.from({ length: n }, (_, i) => gnode(`00f067aa0bc${i.toString(16).padStart(5, '0')}`,
    { name: `execute_tool step_${i + 1}`, total_ms: 10, p95_ms: 10, first_started_at: at(100 + i) }));
  return {
    trace_id: traceId, mode: 'expanded', folded: 0, truncated: false,
    nodes: [gnode('00f067aa0bc00fff', { type: 'agent', name: 'invoke_agent support-bot', total_ms: 2000, p95_ms: 2000 }), ...tools],
    edges: tools.map((t) => gedge('00f067aa0bc00fff', t.id)),
  };
}

// LOOP_DETAIL is the loop trace's detail, so the trace view opens on it.
const [S1, S2, S3] = AGENT_SPANS;
const loopSpan = (k: number): TraceSpan => {
  const base = isChat(k) ? S2 : S3;
  const start = startOf(k);
  return {
    ...base, id: `019b7681-0000-7000-8000-${k.toString(16).padStart(12, '0')}`, trace_id: LOOP_TRACE, span_id: loopRun(k),
    parent_span_id: LOOP_ROOT_SPAN, started_at: at(start), ended_at: at(start + base.latency_ms), call_id: undefined,
  };
};
const loopSpans: TraceSpan[] = [
  { ...S1, trace_id: LOOP_TRACE, span_id: LOOP_ROOT_SPAN, name: 'invoke_agent loop-bot', agent: 'loop-bot', user_id: undefined,
    session_id: undefined, tags: [], ended_at: at(24_000), latency_ms: 24_000 },
  ...Array.from({ length: 2 * RUNS }, (_, i) => loopSpan(i + 1)),
];
export const LOOP_DETAIL: TraceDetail = {
  trace: {
    trace_id: LOOP_TRACE, name: 'invoke_agent loop-bot', root_span_id: LOOP_ROOT_SPAN, started_at: at(0), ended_at: at(24_000),
    duration_ms: 24_000, status: 'ok', errors: 0, spans: loopSpans.length, calls: RUNS, cost_usd: 0.0144, input_tokens: 9840,
    cache_read_tokens: 0, cache_write_tokens: 0, reasoning_tokens: 0, output_tokens: 768, unpriced_calls: 0, tags: [], metadata: {},
    operations: [], models: ['small-1'], names: [], tools: ['lookup_order'], agents: ['loop-bot'], failed_steps: [], truncated: false,
    sensitive: false, updated_at: at(600_000), stale: false,
  },
  spans: loopSpans,
  calls: [],
  steps: [
    { type: 'agent', name: 'invoke_agent loop-bot', count: 1, errors: 0, p95_ms: 24_000, total_ms: 24_000, cost_usd: 0.0144 },
    { type: 'generation', name: 'chat', count: RUNS, errors: 0, p95_ms: 800, total_ms: 9600, cost_usd: 0.0144 },
    { type: 'tool', name: 'execute_tool lookup_order', count: RUNS, errors: 0, p95_ms: 150, total_ms: 1800, cost_usd: 0 },
  ],
  failing: [],
};

// graphFixtures answers both traces' graphs by mode, and the loop trace's detail. Put them before
// fixtures.ts's routes.
export const graphFixtures: FixtureRoute[] = [
  { method: 'GET', path: `/admin/v1/traces/${LOOP_TRACE}`, reply: () => ({ body: LOOP_DETAIL }) },
  {
    method: 'GET',
    path: /^\/admin\/v1\/traces\/([0-9a-f]{32})\/graph$/,
    reply: (req, m) => {
      const expanded = req.query.get('mode') === 'expanded';
      if (m![1] === AGENT_TRACE) return { body: expanded ? graphAgentRunExpanded : graphAgentRun };
      if (m![1] === LOOP_TRACE) return { body: expanded ? graphLoopExpanded() : graphLoop };
      return { status: 404, body: { error: { code: 'not_found', message: `trace ${m![1]} is not stored` } } };
    },
  },
];
