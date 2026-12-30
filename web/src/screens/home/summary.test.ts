// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { APIKey, ApiObject, SpendReport } from '../../api/types';
import { NONE } from '../../lib/format';
import { parseHash } from '../../shell/route';
import { statusOf } from '../../ui/status';
import { keyState, stateOf } from '../agents/columns';
import type { QueryResult } from '../analytics/analytics';
import type { BudgetList } from '../budgets/budgets';
import { addressOf } from '../dashboards/address';
import { namedOf } from '../dashboards/adhoc';
import { DASHBOARDS, tracePeek } from './links';
import { agentRows, agentStatus, budgetRows, modelOf, operationRows, opsSpec, tileSpec, tilesOf } from './summary';

const NOW = new Date('2026-03-10T12:20:00Z');
const MEASURES = ['cost_usd', 'calls', 'error_rate', 'call_latency_p95_ms'];
const answer = (values: (number | null)[], previous?: (number | null)[]): QueryResult => ({
  columns: MEASURES.map((name) => ({ name, kind: 'measure' })), rows: [],
  totals: { keys: [], values, previous, delta: previous && values.map((v, i) => (v ?? 0) - (previous[i] ?? 0)) },
}) as unknown as QueryResult;
const OPS = ['cost_usd', 'calls', 'error_rate', 'fallback_rate'];
// byOperation is the operations query's answer: one row per operation, [name, cost, calls, error rate, fallback rate].
const byOperation = (rows: [string, number, number, number, number][]): QueryResult => ({
  columns: [{ name: 'operation', kind: 'key' }, ...OPS.map((name) => ({ name, kind: 'measure' }))],
  rows: rows.map(([name, ...values]) => ({ keys: [name], values })), totals: { keys: [], values: [] },
}) as unknown as QueryResult;
const key = (name: string, over: Partial<APIKey> = {}) =>
  ({ id: name, project: 'demo', name, role: 'call', prefix: 'bobr_x', created_at: '2026-03-01T00:00:00Z', ...over }) as APIKey;
const spend = (rows: [string, number, number][]): SpendReport =>
  ({ rows: rows.map(([k, calls, cost_usd]) => ({ key: k, calls, cost_usd })), total: {} }) as unknown as SpendReport;
// A spent hard quota on one caller, as the budgets list holds it.
const spentQuota = (caller: string) => ({ name: `quota.caller.${caller}`, used: 1, state: 'exhausted', spec: { hard: true, limit: 5, match: { caller: [caller] } } });

describe("the tiles' query", () => {
  it('asks the four measures over 24 hours to the end of this hour, against the window before', () => {
    expect(tileSpec(NOW)).toEqual({ grain: 'calls', measures: MEASURES, since: '2026-03-09T13:00:00Z', until: '2026-03-10T13:00:00Z', compare: 'previous' });
  });
});

describe('the tiles', () => {
  it('write each value, what it changed by and the value before: a share for spend and calls, points for a rate, seconds for a time', () => {
    const t = tilesOf(answer([512.4, 3902, 0.018, 4200], [533.75, 3678, 0.012, 4500]));
    expect(t.map((x) => [x.label, x.value, x.delta?.text, x.delta?.tone, x.hint])).toEqual([
      ['Spend', '$512.40', '\u22124.0%', 'neutral', 'vs $533.75'],
      ['Calls', '3,902', '+6.1%', 'neutral', 'vs 3,678'],
      ['Error rate', '1.8%', '+0.6\u00a0pts', 'fail', 'vs 1.2%'],
      ['p95 latency', '4.2\u00a0s', '\u22120.3\u00a0s', 'ok', 'vs 4.5\u00a0s'],
    ]);
    expect(t.map((x) => x.href)).toEqual(MEASURES.map((m) => DASHBOARDS[m]));
  });

  it('never write a change of nothing: a value written as the one before says no change, with no color', () => {
    const t = tilesOf(answer([10, 100, 0.0121, 4520], [10, 100, 0.012, 4500]));
    expect(t.map((x) => [x.delta, x.hint])).toEqual([
      [undefined, 'No change vs $10.00'], [undefined, 'No change vs 100'], [undefined, 'No change vs 1.2%'], [undefined, 'No change vs 4.5\u00a0s'],
    ]);
  });

  it('write a rate\'s and a time\'s change as the one between the two values as they are written', () => {
    // 3.96 s after 3.94 s is 4.0 s after 3.9 s, and 2.66% after 2.64% is 2.7% after 2.6%: a tenth each, in the color
    // of a rise. A spend a cent apart has no change to write, and keeps the earlier value alone.
    const t = tilesOf(answer([100.01, 100, 0.0266, 3960], [100, 100, 0.0264, 3940]));
    expect(t.map((x) => [x.value, x.delta, x.hint])).toEqual([
      ['$100.01', undefined, 'vs $100.00'], ['100', undefined, 'No change vs 100'],
      ['2.7%', { text: '+0.1\u00a0pts', tone: 'fail' }, 'vs 2.6%'], ['4.0\u00a0s', { text: '+0.1\u00a0s', tone: 'fail' }, 'vs 3.9\u00a0s'],
    ]);
  });

  it('compare a rate with a window that had calls and none failed, and spend with nothing when nothing was spent', () => {
    const t = tilesOf(answer([1, 10, 0.1, 800], [0, 20, 0, 900]));
    expect(t.map((x) => [x.delta?.text, x.delta?.tone, x.hint])).toEqual([
      [undefined, undefined, undefined], ['\u221250.0%', 'neutral', 'vs 20'], ['+10.0\u00a0pts', 'fail', 'vs 0%'], ['\u22120.1\u00a0s', 'ok', 'vs 900\u00a0ms'],
    ]);
  });

  it('show no change when the window before had no call', () => {
    const t = tilesOf(answer([1, 10, 0, 800], [0, 0, null, null]));
    expect(t.map((x) => [x.delta, x.hint])).toEqual([[undefined, undefined], [undefined, undefined], [undefined, undefined], [undefined, undefined]]);
    expect(tilesOf(answer([1, 10, 0, 800], [0, 0, 0, 0])).map((x) => x.delta)).toEqual([undefined, undefined, undefined, undefined]);
    expect(tilesOf(answer([1, 10, 0, 800])).map((x) => [x.value, x.delta])).toEqual([['$1.00', undefined], ['10', undefined], ['0%', undefined], ['800\u00a0ms', undefined]]);
  });

  it('are blank, with no link, when the window has no call, and each says so in words', () => {
    const none = answer([0, 0, null, null], [0, 0, null, null]);
    expect(tilesOf(none).map((x) => [x.value, x.hint, x.href])).toEqual(Array.from({ length: 4 }, () => [NONE, 'No calls', undefined]));
    // The caller knows whether the project ever had one, and gives the words.
    expect(tilesOf(none, 'No calls yet').map((x) => [x.value, x.hint, x.href])).toEqual(Array.from({ length: 4 }, () => [NONE, 'No calls yet', undefined]));
  });

  it('are blank and say nothing before the answer is here', () => {
    expect(tilesOf(undefined, 'No calls yet').map((x) => [x.label, x.value, x.hint])).toEqual([
      ['Spend', NONE, undefined], ['Calls', NONE, undefined], ['Error rate', NONE, undefined], ['p95 latency', NONE, undefined]]);
  });

  it('link each measure to its chart by operation, open large over Overview, over 24 hours', () => {
    for (const m of MEASURES) {
      const r = parseHash(DASHBOARDS[m]);
      expect([r.path, addressOf(r.rest, r.query), namedOf(r.query)]).toEqual(['dashboards', { name: 'overview', range: '24h', where: '' }, { measure: m, by: 'operation' }]);
    }
    expect(DASHBOARDS.calls).toBe('#/dashboards?range=24h&measure=calls&by=operation');
  });
});

describe('the agents table', () => {
  const keys = [
    key('support-bot', { client: 'claude-code', last_used_at: '2026-03-10T12:10:00Z' }),
    key('ci-deploy', { role: 'change', client: 'codex' }),
    key('dashboard-reader', { role: 'read', last_used_at: '2026-03-10T09:20:00Z' }),
    key('billing-bot', { client: 'codex', last_used_at: '2026-03-10T12:19:00Z' }),
    key('night-batch', { client: 'cursor', last_used_at: '2026-02-20T12:00:00Z' }),
    key('checkout-web', { last_used_at: '2026-03-10T12:19:00Z' }),
    key('triage-agent', { client: 'cursor', revoked_at: '2026-03-02T00:00:00Z' }),
  ];
  const week = spend([['support-bot', 40, 2.5], ['checkout-web', 900, 30], ['dashboard-reader', 4, 7], ['billing-bot', 12, 1]]);
  const budgets = { budgets: [spentQuota('billing-bot'), { name: 'ci-deploy', used: 1, state: 'exhausted', spec: { hard: true, limit: 50, match: { operation: ['ci.deploy'] } } }] } as unknown as BudgetList;

  it('lists live agents by their week, highest spend first, each with its status and why it is not green', () => {
    // dashboard-reader spent the most and was made for no client: a key with a role, not an agent.
    // The mark's tone is the kit's for that status word.
    expect(agentRows(keys, week, budgets, NOW).map((a) => [a.name, a.client, a.calls, a.cost, a.status, statusOf(a.status).tone, a.label, a.why])).toEqual([
      ['support-bot', 'claude-code', 40, 2.5, 'active', 'ok', 'Active: used 10\u00a0min\u00a0ago', undefined],
      ['billing-bot', 'codex', 12, 1, 'blocked', 'fail', 'Blocked: its quota is used up', { text: 'quota blocked', tone: 'fail' }],
      ['ci-deploy', 'codex', 0, 0, 'unused', 'none', 'Not used yet', undefined],
      ['night-batch', 'cursor', 0, 0, 'stale', 'warn', 'Stale: last used Feb 20', { text: 'stale', tone: 'warn' }],
    ]);
  });

  it("reads an agent's status by the Agents list's rule, so the two pages never disagree", () => {
    for (const k of keys.filter((x) => !x.revoked_at)) {
      for (const blocked of [false, true]) {
        const home = agentStatus(k, blocked, NOW);
        const list = stateOf(k, blocked, NOW);
        expect([home.status, home.label]).toEqual([list.state, list.label]);
      }
      // The list, which reads no budget, has a key blocked by its own spent quota.
      const spent = { share: 1, at_limit: 'block' } as Parameters<typeof keyState>[1];
      expect(keyState(k, spent, NOW).state).toBe(agentStatus(k, true, NOW).status);
      expect(keyState(k, undefined, NOW).label).toBe(agentStatus(k, false, NOW).label);
    }
  });

  it('says active for an agent whose first calls came before its last use is written, as the Agents list does', () => {
    const fresh = spend([['ci-deploy', 1, 0.01]]);
    const row = agentRows(keys, fresh, budgets, NOW).find((a) => a.name === 'ci-deploy')!;
    expect([row.calls, row.status, row.label, row.why]).toEqual([1, 'active', 'Active: made its first call', undefined]);
    const k = keys.find((x) => x.name === 'ci-deploy')!;
    expect(agentStatus(k, false, NOW, 1)).toEqual({ status: 'active', label: stateOf(k, false, NOW, 1).label, why: undefined });
    expect(agentStatus(k, false, NOW).status).toBe('unused');
  });

  it('is empty before the keys are here, and blocks nobody without the budgets', () => {
    expect(agentRows(undefined, undefined, undefined, NOW)).toEqual([]);
    expect(agentRows(keys, week, undefined, NOW).find((a) => a.name === 'billing-bot')!.status).toBe('active');
  });
});

describe('the operations table', () => {
  it("asks the week's five operations by spend, with what their status needs", () => {
    expect(opsSpec(NOW)).toEqual({ grain: 'calls', measures: OPS, by: ['operation'], since: '2026-03-04T00:00:00Z', until: '2026-03-10T13:00:00Z', order: '-cost_usd', limit: 5 });
  });

  it('lists operations by spend without the folded row, each with its status and why it is not green', () => {
    const rows = operationRows(byOperation([
      ['support.classify', 1, 10, 0.004, 0.01], ['support.reply', 9, 5, 0.062, 0.2], ['search.embed', 3, 7, 0.01, 0.12], ['_other', 99, 1, 0.5, 0.5],
    ]));
    expect(rows.map((o) => [o.name, o.calls, o.cost, o.tone, o.label, o.why])).toEqual([
      ['support.reply', 5, 9, 'fail', 'Failing: 6.2% of its calls failed this week', { text: '6.2% errors', tone: 'fail' }],
      ['search.embed', 7, 3, 'warn', 'Falling back: 12% of its calls took more than one attempt', { text: 'fallback', tone: 'warn' }],
      ['support.classify', 10, 1, 'ok', 'Healthy', undefined],
    ]);
    expect(operationRows(undefined)).toEqual([]);
  });

  it('leaves out the calls that name no operation: a refused call with none is no row of the table', () => {
    expect(operationRows(byOperation([['', 0, 3, 1, 0]]))).toEqual([]);
    expect(operationRows(byOperation([['', 0, 3, 1, 0], ['support.reply', 2, 5, 0, 0]])).map((o) => o.name)).toEqual(['support.reply']);
  });
});

describe('the budgets table and the trace link', () => {
  it('lists at most five budgets, the most used first', () => {
    const list = { budgets: ['a', 'b', 'c', 'd', 'e', 'f'].map((name, i) => ({ name, used: i === 3 ? 1.2 : i / 10 })) } as unknown as BudgetList;
    expect(budgetRows(list).map((b) => b.name)).toEqual(['d', 'f', 'e', 'c', 'b']);
  });

  it("reads an operation's model from the narrowest level that sets one, as the Operations list does", () => {
    const object = (name: string, spec: unknown): ApiObject => ({ name, version: 1, spec, updated_at: '2026-12-01T00:00:00Z', updated_by: 'ana@example.com' } as ApiObject);
    const groups = [object('support', { settings: { model: 'small-1' } }), object('search', {})];
    const settings = [object('project', { defaults: { model: 'mid-1' } })];
    const operations = [
      object('own', { group: 'support', type: 'chat', settings: { model: 'large-1' } }),
      object('grouped', { group: 'support', type: 'chat' }),
      object('default', { group: 'search', type: 'chat' }),
      // With exactly one variant every call runs it, so its model is the operation's.
      object('one-variant', { group: 'support', type: 'chat', variants: [{ name: 'default', weight: 1, settings: { model: 'small-2' } }] }),
      object('two-variants', { group: 'support', type: 'chat', variants: [{ name: 'a', weight: 1, settings: { model: 'small-2' } }, { name: 'b', weight: 1 }] }),
    ];
    expect(['own', 'grouped', 'default', 'one-variant', 'two-variants'].map((name) => modelOf(name, operations, groups, settings))).toEqual(
      ['large-1', 'small-1', 'mid-1', 'small-2', 'small-1']);
    // No operation of that name, no list yet, or no level with a model: nothing to name.
    expect(modelOf('gone', operations, groups, settings)).toBeUndefined();
    expect(modelOf('own', undefined, groups, settings)).toBeUndefined();
    expect(modelOf('default', operations, groups, undefined)).toBeUndefined();
  });

  it('opens a trace beside the trace list', () => {
    expect(tracePeek('4bf92f35')).toBe('#/traces?peek=4bf92f35');
  });
});
