// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The six spans of examples/traces/agent-run.json as the API answers them: an agent run of
// support-bot that called a model, looked up an order, searched the knowledge base, failed a
// refund, and called a model through the gateway, which fell back from fake-a to fake-b. Each
// span's text answers GET .../spans/<span_id>. Only fixtures mode and tests load this file.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import type { TraceScore } from './Feedback';
import { listFixtures } from './fixtures_list';
import type { CallNode, SpanDetail, TraceDetail, TraceSpan } from './traces';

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

// S2 became a ledger row of its own; S6 is the app's client span around a call to bobr, whose
// ledger rows make the call node below. Each span's cost and tokens are over its subtree.
const S2_COST = { cost_usd: 0.0012, input_tokens: 820, output_tokens: 64, calls: 1 };
const S6_COST = { cost_usd: 0.0094, input_tokens: 1480, cache_read_tokens: 1024, output_tokens: 212, calls: 1 };

export const AGENT_SPANS: TraceSpan[] = [
  span(1, ROOT, 'invoke_agent support-bot', 'agent', 0, 2000, {
    agent: 'support-bot', has_text: true, user_id: 'user-7', session_id: 'sess-42', tags: ['beta'],
    attributes: { 'gen_ai.operation.name': 'invoke_agent', 'gen_ai.agent.name': 'support-bot' },
    cost_usd: 0.0106, input_tokens: 2300, cache_read_tokens: 1024, output_tokens: 276, calls: 2,
  }),
  span(2, '00f067aa0ba90201', 'chat', 'generation', 100, 900,
    { kind: 'client', operation: 'shop-agent.chat', model: 'small-1', call_id: '019b7680-0064-7000-8000-000000000002', has_text: true, ...S2_COST }),
  span(3, '00f067aa0ba90202', 'execute_tool lookup_order', 'tool', 950, 1100, { tool: 'lookup_order', has_text: true }),
  span(4, '00f067aa0ba90203', 'retrieval', 'retriever', 1100, 1300, { has_text: true }),
  span(5, '00f067aa0ba90204', 'execute_tool refund', 'tool', 1300, 1400, {
    tool: 'refund', status: 'error', level: 'error', error_type: 'PermissionDenied', has_text: true,
    events: [{ name: 'exception', at: at(1390), attributes: { 'exception.type': 'PermissionDenied' } }],
  }),
  span(6, '00f067aa0ba90205', 'chat', 'generation', 1450, 1950, { kind: 'client', via_gateway: true, model: 'large-1', ...S6_COST }),
];

// AGENT_CALL is the gateway call S6 made: support.reply call 23 of the calls fixtures, so its panel
// opens in the demo. fake-a answered with a rate limit, and the gateway fell back to fake-b.
export const AGENT_CALL: CallNode = {
  node_id: '9e1d4c2b7a6f0006', parent_span_id: '00f067aa0ba90205', call_id: '0194a3c0-5e1d-7a00-8000-000000000171',
  operation: 'support.reply', group: 'support', variant: 'default', model: 'large-1', status: 'ok', fell_back: true, cache_status: 'miss',
  prompt: 'support-reply@3', experiment: '', payer: 'operator', privacy: '', ...S6_COST, cache_write_tokens: 0, reasoning_tokens: 0,
  latency_ms: 480, ttft_ms: 210, started_at: at(1460),
  attempts: [
    {
      span_id: '00f067aa0ba90206', row_id: '0194a3c0-5e1d-7a00-8000-000000000171', tier: 0, vendor: 'fake-a', vendor_model: 'fake-a/large-1',
      status: 'error', error_kind: 'rate_limit', latency_ms: 180, cost_usd: 0,
    },
    {
      span_id: '00f067aa0ba90207', row_id: '0194a3c0-5e1d-7a00-8000-000000000172', tier: 1, vendor: 'fake-b', vendor_model: 'large-1-b',
      status: 'ok', latency_ms: 290, cost_usd: 0.0094,
    },
  ],
};

export const AGENT_DETAIL: TraceDetail = {
  trace: {
    trace_id: AGENT_TRACE, name: 'invoke_agent support-bot', root_span_id: ROOT, started_at: at(0), ended_at: at(2000),
    duration_ms: 2000, status: 'error', errors: 1, spans: 6, calls: 2, cost_usd: 0.0106, input_tokens: 2300, cache_read_tokens: 1024,
    cache_write_tokens: 0, reasoning_tokens: 0, output_tokens: 276, unpriced_calls: 0, user_id: 'user-7', session_id: 'sess-42',
    tags: ['beta'], metadata: {}, operations: ['shop-agent.chat', 'support.reply'], models: ['small-1', 'large-1'], names: [],
    tools: ['lookup_order', 'refund'], agents: ['support-bot'], failed_steps: ['execute_tool refund'], truncated: false, sensitive: false,
    updated_at: at(600_000), stale: true,
  },
  spans: AGENT_SPANS,
  calls: [AGENT_CALL],
  steps: [
    { type: 'agent', name: 'invoke_agent support-bot', count: 1, errors: 0, p95_ms: 2000, total_ms: 2000, cost_usd: 0.0106 },
    { type: 'generation', name: 'chat', count: 2, errors: 0, p95_ms: 800, total_ms: 1300, cost_usd: 0.0106 },
    { type: 'tool', name: 'execute_tool lookup_order', count: 1, errors: 0, p95_ms: 150, total_ms: 150, cost_usd: 0 },
    { type: 'retriever', name: 'retrieval', count: 1, errors: 0, p95_ms: 200, total_ms: 200, cost_usd: 0 },
    { type: 'tool', name: 'execute_tool refund', count: 1, errors: 1, p95_ms: 100, total_ms: 100, cost_usd: 0 },
  ],
  failing: [{
    id: '00f067aa0ba90204', kind: 'span', type: 'tool', name: 'execute_tool refund', error_type: 'PermissionDenied', depth: 1,
    error_text: 'refund not allowed for order 1234',
  }],
};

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
  '00f067aa0ba90204': text({ 'gen_ai.tool.call.arguments': { order_id: '1234' } }, {
    status_message: 'refund not allowed for order 1234',
    exceptions: [{
      type: 'PermissionDenied', message: 'refund not allowed for order 1234', time: at(1390),
      stacktrace: 'PermissionDenied: refund not allowed for order 1234\n  at refund (tools/refund.py:42)',
    }],
  }),
  '00f067aa0ba90205': { text_format: 'none', input: null, output: null },
};

const notFound = (message: string) => ({ status: 404, body: { error: { code: 'not_found', message } } });

type TraceComment = components['schemas']['TraceComment'];
type CommentInput = components['schemas']['CommentInput'];

// feedbackFixtures answers the trace's scores and comments from lists of their own, so each test
// starts from the same two scores and one comment; `fixtures` keeps one copy for the demo. helpfulness
// is a score on the trace, so S1, the root, shows it; correct is feedback on S5. A comment added here
// is ana@example.com's, the base fixtures' person.
export function feedbackFixtures(): FixtureRoute[] {
  const scores: TraceScore[] = [
    { id: '019b7680-5c00-7000-8000-000000000001', name: 'helpfulness', source: 'imported', state: 'scored', value: 0.9, choice: 'good',
      created_at: at(660_000), trace_id: AGENT_TRACE },
    { id: '019b7680-5c00-7000-8000-000000000002', name: 'correct', source: 'feedback', state: 'scored', value: 0,
      comment: 'It said it could refund.', created_at: at(720_000), trace_id: AGENT_TRACE, span_id: '00f067aa0ba90204' },
  ];
  const comments: TraceComment[] = [
    { id: '019b7680-c000-7000-8000-000000000001', trace_id: AGENT_TRACE, span_id: '00f067aa0ba90204', author: 'ana@example.com',
      text: 'refund tool lacks permission', created_at: at(780_000) },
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
        const c: TraceComment = { ...input, id: `019b7680-c000-7000-8000-${next()}`, author: 'ana@example.com', created_at: new Date().toISOString() };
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

export const fixtures: FixtureRoute[] = [
  ...listFixtures,
  ...feedbackFixtures(),
  {
    method: 'GET',
    path: /^\/admin\/v1\/traces\/([0-9a-f]{32})$/,
    reply: (_req, m) => (m![1] === AGENT_TRACE ? { body: AGENT_DETAIL } : notFound(`trace ${m![1]} is not stored`)),
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/traces\/([0-9a-f]{32})\/spans\/([0-9a-f]{16})$/,
    reply: (_req, m) => {
      const s = m![1] === AGENT_TRACE ? AGENT_SPANS.find((x) => x.span_id === m![2]) : undefined;
      if (!s) return notFound(`span ${m![2]} is not stored`);
      return { body: { span: s, ...TEXTS[s.span_id], truncated: false, media: [] } satisfies SpanDetail };
    },
  },
];
