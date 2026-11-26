// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The six spans of examples/traces/agent-run.json as the API answers them: an agent run of
// support-bot that called a model, looked up an order, searched the knowledge base, failed a
// refund, and called a model through the gateway. Only fixtures mode and tests load this file.
import type { FixtureRoute } from '../../fixtures/transport';
import { listFixtures } from './fixtures_list';
import type { TraceDetail, TraceSpan } from './traces';

export const AGENT_TRACE = '0af7651916cd43dd8448eb211c80319c';
const ROOT = 'b7ad6b7169203331';
const T0 = Date.parse('2026-01-01T00:00:00Z');
const at = (ms: number) => new Date(T0 + ms).toISOString();

function span(n: number, spanId: string, name: string, type: TraceSpan['type'], startMS: number, endMS: number,
  over: Partial<TraceSpan> = {}): TraceSpan {
  return {
    id: `019b7680-${(n * 100).toString(16).padStart(4, '0')}-7000-8000-00000000000${n}`, trace_id: AGENT_TRACE, span_id: spanId,
    parent_span_id: n === 1 ? '' : ROOT, name, type, kind: 'internal', started_at: at(startMS), ended_at: at(endMS),
    latency_ms: endMS - startMS, status: 'unset', level: 'default', service: 'shop-agent', has_text: false, sensitive: false,
    caller: 'shop-agent', received_at: at(600_000), cost_usd: 0, input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0,
    reasoning_tokens: 0, output_tokens: 0, calls: 0, ...over,
  };
}

export const AGENT_SPANS: TraceSpan[] = [
  span(1, ROOT, 'invoke_agent support-bot', 'agent', 0, 2000),
  span(2, '00f067aa0ba90201', 'chat', 'generation', 100, 900,
    { kind: 'client', operation: 'shop-agent.chat', model: 'small-1', call_id: '019b7680-0064-7000-8000-000000000002' }),
  span(3, '00f067aa0ba90202', 'execute_tool lookup_order', 'tool', 950, 1100),
  span(4, '00f067aa0ba90203', 'retrieval', 'retriever', 1100, 1300),
  span(5, '00f067aa0ba90204', 'execute_tool refund', 'tool', 1300, 1400, { status: 'error', level: 'error' }),
  span(6, '00f067aa0ba90205', 'chat', 'generation', 1450, 1950, { kind: 'client', via_gateway: true }),
];

export const AGENT_DETAIL: TraceDetail = {
  trace: {
    trace_id: AGENT_TRACE, name: 'invoke_agent support-bot', root_span_id: ROOT, started_at: at(0), ended_at: at(2000),
    duration_ms: 2000, status: 'error', errors: 1, spans: 6, calls: 0, cost_usd: 0, input_tokens: 0, cache_read_tokens: 0,
    cache_write_tokens: 0, reasoning_tokens: 0, output_tokens: 0, unpriced_calls: 0, tags: [], metadata: {}, operations: [],
    models: [], names: [], tools: [], agents: [], failed_steps: [], truncated: false, sensitive: false, updated_at: at(600_000),
    stale: true,
  },
  spans: AGENT_SPANS,
  calls: [],
  steps: [],
  failing: [],
};

export const fixtures: FixtureRoute[] = [
  ...listFixtures,
  {
    method: 'GET',
    path: /^\/admin\/v1\/traces\/([0-9a-f]{32})$/,
    reply: (_req, m) => (m![1] === AGENT_TRACE
      ? { body: AGENT_DETAIL }
      : { status: 404, body: { error: { code: 'not_found', message: `trace ${m![1]} is not stored` } } }),
  },
];
