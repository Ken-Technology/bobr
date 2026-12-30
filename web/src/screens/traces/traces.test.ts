// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { CallRow } from '../../api/types';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { fixtures as callFixtures } from '../calls/fixtures';
import { AGENT_CALL, AGENT_DETAIL, AGENT_SPANS, AGENT_TRACE, at, FEEDBACK_TRACE, fixtures } from './fixtures';
import { TRACES } from './fixtures_list';
import { failedIn, summaryStatus } from './list';
import { traceStatus } from './TraceBody';
import { buildTree, type CallNode, FOLD, providerOf, splitPrompt, TRACE_ID, type TraceDetail, type TraceSpan, type TreeItem, treeRows, vendorNamed, vendorOf } from './traces';

describe('treeRows', () => {
  it('puts the root at depth 0 and its children at 1', () => {
    expect(treeRows(AGENT_SPANS).map((r) => [r.span.name, r.depth])).toEqual([
      ['invoke_agent support-bot', 0],
      ['chat', 1],
      ['execute_tool lookup_order', 1],
      ['retrieval', 1],
      ['execute_tool refund', 1],
      ['chat', 1],
    ]);
  });

  it('nests a grandchild, and hangs a span whose parent is missing under the root', () => {
    const [root, child] = AGENT_SPANS;
    const grandchild = { ...AGENT_SPANS[2], span_id: '00f067aa0ba90299', parent_span_id: child.span_id };
    const orphan = { ...AGENT_SPANS[3], parent_span_id: 'ffffffffffffffff' };
    expect(treeRows([root, child, grandchild, orphan]).map((r) => r.depth)).toEqual([0, 1, 2, 1]);
    expect(treeRows([])).toEqual([]);
  });

  it('knows a trace id', () => {
    expect(TRACE_ID.test('0af7651916cd43dd8448eb211c80319c')).toBe(true);
    expect(TRACE_ID.test('0AF7651916CD43DD8448EB211C80319C')).toBe(false);
    expect(TRACE_ID.test('0'.repeat(32))).toBe(false);
    expect(TRACE_ID.test('0af7651916cd43dd')).toBe(false);
  });
});

// label is a tree row in short: its kind, name and depth, and the call merged into it.
function label(item: TreeItem): string {
  if (item.kind === 'more') return `more ${item.hidden} under ${item.parent} at ${item.depth}`;
  if (item.kind === 'call') return `call ${item.node.node_id} at ${item.depth}`;
  return `${item.span.span_id} at ${item.depth}${item.call ? ` with ${item.call.node_id}` : ''}`;
}

const tree = (spans: TraceSpan[], calls: CallNode[], open = new Set<string>()) =>
  buildTree({ ...AGENT_DETAIL, spans, calls } satisfies TraceDetail, open).map(label);

const [S1, S2, S3, S4, S5, S6] = AGENT_SPANS;
const node = (id: string, parent: string, startedAt = AGENT_CALL.started_at as string): CallNode =>
  ({ ...AGENT_CALL, node_id: id, parent_span_id: parent, started_at: startedAt });

describe('buildTree', () => {
  it('buildTree merges a gateway span with its one call node', () => {
    const rows = buildTree(AGENT_DETAIL, new Set());
    expect(rows.map(label)).toEqual([
      `${S1.span_id} at 0`, `${S2.span_id} at 1`, `${S3.span_id} at 1`, `${S4.span_id} at 1`, `${S5.span_id} at 1`,
      `${S6.span_id} at 1 with ${AGENT_CALL.node_id}`,
    ]);
    expect(rows.filter((r) => r.kind === 'call')).toEqual([]);
  });

  it('buildTree keeps a gateway span with two call nodes apart', () => {
    const second = node('9e1d4c2b7a6f0007', S6.span_id, at(1700));
    expect(tree(AGENT_SPANS, [second, AGENT_CALL]).slice(5)).toEqual([
      `${S6.span_id} at 1`, `call ${AGENT_CALL.node_id} at 2`, `call ${second.node_id} at 2`,
    ]);
    // A gateway span with no call node is drawn as any span.
    expect(tree(AGENT_SPANS, []).slice(5)).toEqual([`${S6.span_id} at 1`]);
    // So is one whose one call node has a span beside it.
    const child = { ...S3, span_id: '00f067aa0ba90299', parent_span_id: S6.span_id };
    expect(tree([...AGENT_SPANS, child], [AGENT_CALL]).slice(5)).toEqual([
      `${S6.span_id} at 1`, `${child.span_id} at 2`, `call ${AGENT_CALL.node_id} at 2`,
    ]);
  });

  it('buildTree puts an orphan call node under the root', () => {
    const orphan = node('9e1d4c2b7a6f0008', 'ffffffffffffffff', at(50));
    expect(tree([S1, S2], [orphan])).toEqual([`${S1.span_id} at 0`, `call ${orphan.node_id} at 1`, `${S2.span_id} at 1`]);
    // An orphan span goes there too, and several roots are each at depth 0.
    const lost = { ...S3, parent_span_id: 'ffffffffffffffff' };
    const root2 = { ...S4, parent_span_id: '' };
    expect(tree([S1, root2, lost], [])).toEqual([`${S1.span_id} at 0`, `${lost.span_id} at 1`, `${root2.span_id} at 0`]);
    // With no spans, a call node is a root.
    expect(tree([], [orphan])).toEqual([`call ${orphan.node_id} at 0`]);
    expect(tree([], [])).toEqual([]);
  });

  it('buildTree orders children by start time', () => {
    const late = { ...S2, started_at: at(1990) };
    const tie = { ...S4, span_id: '00f067aa0ba90200', started_at: S3.started_at };
    const early = node('9e1d4c2b7a6f0009', S1.span_id, at(10));
    expect(tree([S1, late, S5, S3, tie], [early])).toEqual([
      `${S1.span_id} at 0`, `call ${early.node_id} at 1`, `${tie.span_id} at 1`, `${S3.span_id} at 1`, `${S5.span_id} at 1`,
      `${late.span_id} at 1`,
    ]);
  });

  it('buildTree folds past 200 children', () => {
    expect(FOLD).toBe(200);
    const kids = Array.from({ length: 205 }, (_, i) => ({
      ...S3, span_id: `00f067aa0b${i.toString(16).padStart(6, '0')}`, started_at: new Date(Date.parse(S3.started_at) + i).toISOString(),
    }));
    const folded = tree([S1, ...kids], []);
    expect(folded).toHaveLength(1 + 200 + 1);
    expect(folded[200]).toBe(`${kids[199].span_id} at 1`);
    expect(folded[201]).toBe(`more 5 under ${S1.span_id} at 1`);
    const opened = tree([S1, ...kids], [], new Set([S1.span_id]));
    expect(opened).toHaveLength(1 + 205);
    expect(opened.some((r) => r.startsWith('more'))).toBe(false);
  });

  it('buildTree walks a 10,000-deep chain', () => {
    const t0 = Date.parse(S1.started_at);
    const chain = Array.from({ length: 10_000 }, (_, i) => ({
      ...S3, span_id: `a${i.toString(16).padStart(15, '0')}`, parent_span_id: i ? `a${(i - 1).toString(16).padStart(15, '0')}` : '',
      started_at: new Date(t0 + i).toISOString(),
    }));
    const rows = buildTree({ spans: chain, calls: [] }, new Set());
    expect(rows).toHaveLength(10_000);
    expect(rows.map((r) => r.depth)).toEqual(chain.map((_, i) => i));
  });

  it('buildTree hangs spans in a parent cycle under the root', () => {
    const a = { ...S3, span_id: '00f067aa0ba902a1', parent_span_id: '00f067aa0ba902b1' };
    const b = { ...S4, span_id: '00f067aa0ba902b1', parent_span_id: a.span_id };
    expect(tree([S1, S2, b, a], [])).toEqual([`${S1.span_id} at 0`, `${S2.span_id} at 1`, `${a.span_id} at 1`, `${b.span_id} at 2`]);
    // With nothing but the cycle, the earliest span is the root.
    expect(tree([b, a], [])).toEqual([`${a.span_id} at 0`, `${b.span_id} at 1`]);
  });

  it('buildTree picks a span whose parent is not stored as the root, not an earlier child', () => {
    // The parent's own parent was not sent, and its child's clock runs early.
    const parent = { ...S1, parent_span_id: 'ffffffffffffffff' };
    const child = { ...S2, started_at: at(-1000) };
    expect(tree([parent, child], [])).toEqual([`${S1.span_id} at 0`, `${S2.span_id} at 1`]);
  });

  it('providerOf is the vendor a span names: bobr\'s own attribute first, then the instrumentation\'s', () => {
    const span = (attributes?: Record<string, string>) => ({ attributes });
    expect(providerOf(span())).toBeUndefined();
    expect(providerOf(span({ 'gen_ai.operation.name': 'chat' }))).toBeUndefined();
    expect(providerOf(span({ 'gen_ai.system': 'fakesdk' }))).toBe('fakesdk');
    expect(providerOf(span({ 'gen_ai.system': 'fakesdk', 'gen_ai.provider.name': 'cloud.fake' }))).toBe('cloud.fake');
    expect(providerOf(span({ 'gen_ai.provider.name': 'fake-a', 'bobr.vendor': 'fake-b' }))).toBe('fake-b');
    expect(providerOf(span({ 'gen_ai.provider.name': '  ', 'llm.provider': 'fake-a' }))).toBe('fake-a'); // an empty name is none
  });

  it('vendorNamed is the registry\'s vendor for that name, as the server finds it for the ledger row', () => {
    const vendors = [
      { name: 'fake-a', spec: { adapter: 'fake' } }, { name: 'fake-b', spec: { adapter: 'fake' } },
      { name: 'cloud-east', spec: { adapter: 'other', otel_provider: 'cloud.fake' } }, { name: 'plain', spec: { adapter: 'plainsdk' } },
    ];
    expect(vendorNamed('fake-a', vendors)).toBe('fake-a'); // by its name
    expect(vendorNamed('Fake-B', vendors)).toBe('fake-b'); // in any case
    expect(vendorNamed('cloud.fake', vendors)).toBe('cloud-east'); // by the name its spans carry
    expect(vendorNamed('plainsdk.chat', vendors)).toBe('plain'); // by its adapter, the part before the dot
    expect(vendorNamed('other', vendors)).toBe('other'); // cloud-east names another provider, so its adapter is not read
    expect(vendorNamed('fake', vendors)).toBe('fake'); // two vendors carry it and neither is named so: as written
    expect(vendorNamed('nobody', vendors)).toBe('nobody');
    expect(vendorNamed('fake-a', undefined)).toBe('fake-a'); // the registry could not be read
  });

  it('vendorOf is the registry\'s one vendor for that name, and none when the name leaves a choice or means no vendor', () => {
    const vendors = [
      { name: 'fake-a', spec: { adapter: 'fake' } }, { name: 'fake-b', spec: { adapter: 'fake' } },
      { name: 'cloud-east', spec: { adapter: 'other', otel_provider: 'cloud.fake' } }, { name: 'plain', spec: { adapter: 'plainsdk' } },
      { name: 'shared', spec: { adapter: 'shared' } }, { name: 'shared-west', spec: { adapter: 'shared' } },
    ];
    expect(vendorOf('fake-a', vendors)).toBe('fake-a');
    expect(vendorOf('Fake-B', vendors)).toBe('fake-b');
    expect(vendorOf('cloud.fake', vendors)).toBe('cloud-east');
    expect(vendorOf('plainsdk.chat', vendors)).toBe('plain');
    expect(vendorOf('fake', vendors)).toBeUndefined(); // two vendors carry it
    // Two carry it and one is named so: the server chooses by the model's route, and may store the other.
    expect(vendorOf('shared', vendors)).toBeUndefined();
    expect(vendorNamed('shared', vendors)).toBe('shared');
    expect(vendorOf('other', vendors)).toBeUndefined();
    expect(vendorOf('nobody', vendors)).toBeUndefined();
    expect(vendorOf('fake-a', undefined)).toBeUndefined(); // the registry could not be read
  });

  it("the demo's model steps name a vendor: the vendor of the step's ledger row, or the call node's last attempt", async () => {
    for (const t of TRACES) {
      const { body: d } = await get<TraceDetail>(fixtures, `/admin/v1/traces/${t.trace_id}`);
      const models = d.spans.filter((s) => s.type === 'generation');
      expect(models.length, t.trace_id).toBeGreaterThan(0);
      for (const s of models) {
        if (s.via_gateway) expect(d.calls.find((n) => n.parent_span_id === s.span_id)!.attempts.at(-1)!.vendor, s.name).toBeTruthy();
        else {
          const call = await get<{ attempts: CallRow[] }>(callFixtures, `/admin/v1/calls/${s.call_id}`);
          expect(call.status, `${t.trace_id} ${s.name}`).toBe(200);
          expect(providerOf(s), `${t.trace_id} ${s.name}`).toBe(call.body.attempts.at(-1)!.vendor);
        }
      }
    }
  });

  it('splitPrompt splits at the last @', () => {
    expect(splitPrompt('support/reply@3')).toEqual({ name: 'support/reply', version: '3' });
    expect(splitPrompt('team@x/reply@12')).toEqual({ name: 'team@x/reply', version: '12' });
    expect(splitPrompt('')).toBeUndefined();
    expect(splitPrompt(undefined)).toBeUndefined();
    expect(splitPrompt('no-version')).toBeUndefined();
  });
});

// get asks the demo's fixtures for path, as the app would.
async function get<T>(routes: FixtureRoute[], path: string, query = ''): Promise<{ status: number; body: T }> {
  const r = await fixtureTransport(routes)({ method: 'GET', path, query: new URLSearchParams(query), headers: {} });
  return { status: r.status, body: JSON.parse(r.body) as T };
}

describe('demo fixtures', () => {
  it('every trace the list serves opens as its row says, with its span texts and its graph', async () => {
    for (const t of TRACES) {
      const { status, body: d } = await get<TraceDetail>(fixtures, `/admin/v1/traces/${t.trace_id}`);
      expect(status).toBe(200);
      expect(d.trace).toEqual(t);
      expect(d.spans).toHaveLength(t.spans);
      expect(d.spans.filter((s) => s.status === 'error')).toHaveLength(t.errors);
      const [root, ...rest] = d.spans;
      // The root span is named by its agent; a trace its app named otherwise says so on the root.
      const rootName = `invoke_agent ${t.agents[0]}`;
      expect(root).toMatchObject({ span_id: t.root_span_id, name: rootName, latency_ms: t.duration_ms, cost_usd: t.cost_usd, service: t.agents[0] });
      expect(root.trace_name).toBe(t.name === rootName ? undefined : t.name);
      // The row and the opened trace say one status, and the row's chip is the step the opened trace names first.
      expect(summaryStatus(t), t.name).toBe(traceStatus(d).value);
      expect(failedIn(t)?.step).toBe(d.failing[0]?.name);
      expect(t.root_status).toBe(root.status === 'error' ? 'error' : 'ok');
      expect(Date.parse(root.started_at)).toBe(Date.parse(t.started_at));
      expect(rest.reduce((sum, s) => sum + s.cost_usd, 0)).toBeCloseTo(t.cost_usd, 9);
      for (const s of d.spans) expect((await get(fixtures, `/admin/v1/traces/${t.trace_id}/spans/${s.span_id}`)).status).toBe(200);
      for (const mode of ['aggregated', 'expanded']) {
        const g = await get<{ nodes: { span_ids: string[] }[] }>(fixtures, `/admin/v1/traces/${t.trace_id}/graph`, `mode=${mode}`);
        expect(g.body.nodes.flatMap((n) => n.span_ids).sort()).toEqual(d.spans.map((s) => s.span_id).sort());
      }
    }
    expect((await get(fixtures, '/admin/v1/traces/1af7651916cd43dd8448eb211c80319c')).status).toBe(404);
    expect((await get(fixtures, '/admin/v1/traces/1af7651916cd43dd8448eb211c80319c/graph')).status).toBe(404);
  });

  it('the agent run is the trace of the call the calls fixtures serve for its gateway step', async () => {
    const { body: call } = await get<{ attempts: CallRow[] }>(callFixtures, `/admin/v1/calls/${AGENT_CALL.call_id}`);
    const last = call.attempts.at(-1)!;
    expect(last.trace_id).toBe(AGENT_TRACE);
    expect(AGENT_CALL.attempts.map((a) => [a.row_id, a.tier, a.vendor, a.vendor_model, a.status, a.latency_ms, a.cost_usd]))
      .toEqual(call.attempts.map((r) => [r.id, r.tier, r.vendor, r.vendor_model, r.status, r.latency_ms, r.cost_usd]));
    expect([AGENT_CALL.prompt, AGENT_CALL.latency_ms, AGENT_CALL.ttft_ms, AGENT_CALL.cache_status])
      .toEqual([`${last.prompt_name}@${last.prompt_version}`, last.latency_ms, last.ttft_ms, last.cache_status]);
    // The run starts on the second, so its call node may start up to a second before the call does.
    expect(Date.parse(call.attempts[0].started_at!) - Date.parse(AGENT_CALL.started_at)).toBeGreaterThanOrEqual(0);
    expect(Date.parse(call.attempts[0].started_at!) - Date.parse(AGENT_CALL.started_at)).toBeLessThan(2000);
  });

  // A call's panel links to its trace in bobr: every trace id a call carries opens, as bobr opens a
  // trace from its ledger rows, and a trace with a sensitive row is sensitive, the agent run included.
  it("every call's trace opens, with each of its calls, and is sensitive when a call is", async () => {
    // The newest two hours: a longer list could end between the two rows of one trace.
    const { body } = await get<{ calls: CallRow[] }>(callFixtures, '/admin/v1/calls', `limit=500&since=${new Date(Date.now() - 2 * 3_600_000).toISOString()}`);
    const byTrace = new Map<string, CallRow[]>();
    for (const r of body.calls) byTrace.set(r.trace_id!, [...(byTrace.get(r.trace_id!) ?? []), r]);
    expect(byTrace.size).toBeGreaterThan(30);
    for (const [id, rows] of byTrace) {
      const { status, body: d } = await get<TraceDetail>(fixtures, `/admin/v1/traces/${id}`);
      expect(status).toBe(200);
      expect(d.trace.sensitive).toBe(rows.some((r) => r.sensitive));
      // A gateway call is a call node, an ingested row its model-call span.
      const shown = [...d.calls.map((n) => n.call_id), ...d.spans.map((s) => s.call_id).filter((c): c is string => !!c)];
      for (const r of rows) expect(shown).toContain(r.call_id);
      const g = await get<{ nodes: { span_ids: string[] }[] }>(fixtures, `/admin/v1/traces/${id}/graph`, 'mode=expanded');
      expect(g.status).toBe(200);
      if (id === AGENT_TRACE) continue; // a stored run: its summary is the list's row
      expect(d.trace.calls).toBe(new Set(rows.map((r) => r.call_id)).size);
      expect(d.trace.cost_usd).toBeCloseTo(rows.reduce((a, r) => a + (r.cost_usd ?? 0), 0), 9);
      expect(g.body.nodes).toHaveLength(d.spans.length + d.calls.length);
    }
    // The agent run's rows: its gateway call, and the model call it made itself, which its span names.
    expect(byTrace.get(AGENT_TRACE)!.filter((r) => r.source === 'gateway').every((r) => r.call_id === AGENT_CALL.call_id)).toBe(true);
    expect(byTrace.get(AGENT_TRACE)!.filter((r) => r.source !== 'gateway').map((r) => r.call_id)).toEqual([AGENT_SPANS[1].call_id]);
    expect(AGENT_DETAIL.trace.sensitive).toBe(true);
  });

  it("the demo's scores and comment are on a failed trace that is not sensitive", async () => {
    const { body: d } = await get<TraceDetail>(fixtures, `/admin/v1/traces/${FEEDBACK_TRACE}`);
    expect([d.trace.sensitive, d.trace.status]).toEqual([false, 'error']);
    const { body: scores } = await get<{ scores: { span_id?: string }[] }>(fixtures, `/admin/v1/traces/${FEEDBACK_TRACE}/scores`);
    const { body: comments } = await get<{ comments: { span_id?: string }[] }>(fixtures, '/admin/v1/comments', `trace=${FEEDBACK_TRACE}`);
    expect([scores.scores.length, comments.comments.length]).toEqual([2, 1]);
    for (const x of [...scores.scores, ...comments.comments]) {
      if (x.span_id) expect(d.spans.map((s) => s.span_id)).toContain(x.span_id);
    }
    expect((await get<{ comments: unknown[] }>(fixtures, '/admin/v1/comments', `trace=${AGENT_TRACE}`)).body.comments).toEqual([]);
  });
});
