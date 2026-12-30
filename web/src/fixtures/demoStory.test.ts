// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo is one invented project: a number two pages show is the same number. Each test asks the routes two pages
// read, as `pnpm demo` answers them (install.ts builds the transport), and compares the answers. Nothing is drawn.
// The emptied demo comes last: its one write stays for as long as the transport lives.
import { afterAll, describe, expect, it } from 'vitest';
import { api } from '../api/client';
import type { APIKey, ApiObject, CallRow, Quota, SpendReport, SpendRow } from '../api/types';
import { callerTerm, errorsSpec, tileSpec, twoWeeksStart } from '../screens/agents/agent';
import type { QueryResult, QuerySpec } from '../screens/analytics/analytics';
import type { Job } from '../screens/batch-jobs/batch';
import type { BudgetStatus } from '../screens/budgets/budgets';
import { tileSpec as homeTiles } from '../screens/home/summary';
import { kindOf, monthStart, OWN_CALLERS, weekStart } from '../screens/keys/spenders';
import { type SessionDetail, type SessionSummary, summaryStatus, type TraceSummary, type UserSummary } from '../screens/traces/list';
import { PERSON } from './demo';
import { demoParts, demoRoutes } from './install';

const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const now = new Date();
const week = weekStart(now);
// The end of the hour now is in: where a query with no until ends.
const hourEnd = new Date(Math.floor(now.getTime() / HOUR) * HOUR + HOUR).toISOString();

const spend = (q: Record<string, string>) => api.get<SpendReport>('/admin/v1/spend', { limit: '1000', ...q });
const query = (spec: QuerySpec) => api.send<QueryResult>('POST', '/admin/v1/query', spec);
// valueOf reads a measure of a row of an answer by its column.
function valueOf(r: QueryResult, values: (number | null)[] | undefined, measure: string): number {
  return values?.[r.columns.filter((c) => c.kind === 'measure').findIndex((c) => c.name === measure)] ?? 0;
}

// listed is every row the Calls list would load for q, page after page.
async function listed(q: Record<string, string>): Promise<CallRow[]> {
  const out: CallRow[] = [];
  for (let cursor = ''; ;) {
    const page = await api.get<{ calls: CallRow[]; next_cursor: string }>('/admin/v1/calls', { limit: '500', ...q, ...(cursor && { cursor }) });
    out.push(...page.calls);
    cursor = page.next_cursor;
    if (!cursor) return out;
  }
}
const callsOf = (rows: CallRow[]) => new Set(rows.map((r) => r.call_id)).size;
const costOf = (rows: { cost_usd?: number }[]) => rows.reduce((a, r) => a + (r.cost_usd ?? 0), 0);
const sum = (xs: number[]) => xs.reduce((a, b) => a + b, 0);

// A query writes dollars to the millionth: its number is the sum of its rows, rounded. A row, the spend report, a
// quota and a budget hold their dollars as they added them up. So a query's number and the same rows added up here
// are one sum when they are no further apart than the rounding leaves them: half a millionth. On some days a sum
// ends exactly on that half, where toBeCloseTo at six places fails, since it asks for less than half; so no
// comparison with a query's dollars counts decimal places. The rest of the tolerance is what adding the same rows in
// another order can move a sum of floats by: an ulp a row at the most, for as many rows as the demo's longest window
// holds (under 2^17), which is the sum times 2^-36. Two sums nobody rounded (a quota's, a job's, a trace's) are
// apart by that alone, far from any half: they stay toBeCloseTo.
const WRITTEN_TO = 1e-6;
function isWritten(added: number, written: number, what: string): void {
  const apart = Math.abs(added - written);
  const most = WRITTEN_TO / 2 + Math.max(1, Math.abs(added)) * 2 ** -36;
  expect(apart <= most, `${what}: ${added} added up, ${written} written, ${apart} apart where ${most} is the most`).toBe(true);
}

describe('the demo is one project on every page', () => {
  it('answers the spend report and a query with the same calls, dollars and errors, grouped or not', async () => {
    const whole = await query({ measures: ['calls', 'cost_usd'], since: week });
    for (const by of ['caller', 'operation', 'vendor', 'model', 'group', 'tenant', 'payer', 'variant']) {
      const report = await spend({ by, since: week });
      const asked = await query({ measures: ['calls', 'cost_usd'], by: [by], since: week, limit: 50 });
      const errors = await query({ measures: ['errors'], by: [by], since: week, limit: 50 });
      expect(report.rows.length, by).toBeGreaterThan(0);
      expect(asked.rows.map((r) => r.keys[0]).sort(), by).toEqual(report.rows.map((r) => r.key).sort());
      for (const row of report.rows) {
        const q = asked.rows.find((r) => r.keys[0] === row.key)!;
        expect(valueOf(asked, q.values, 'calls'), `${by} ${row.key} calls`).toBe(row.calls);
        isWritten(row.cost_usd, valueOf(asked, q.values, 'cost_usd'), `${by} ${row.key} cost`);
        expect(errors.rows.find((r) => r.keys[0] === row.key)?.values[0] ?? 0, `${by} ${row.key} errors`).toBe(row.errors);
      }
      // The same total whatever it is grouped by, and the rows add up to it.
      expect(report.total.calls, by).toBe(valueOf(whole, whole.totals.values, 'calls'));
      isWritten(report.total.cost_usd, valueOf(whole, whole.totals.values, 'cost_usd'), `the total by ${by}`);
      expect(sum(report.rows.map((r) => r.calls)), by).toBe(report.total.calls);
      expect(sum(asked.rows.map((r) => valueOf(asked, r.values, 'calls'))), by).toBe(valueOf(asked, asked.totals.values, 'calls'));
    }
  });

  it("shows an agent's page the numbers its own lists add up to", async () => {
    // Every key that calls: the five agents and the shop's key, and the agent revoked three days ago.
    for (const name of ['support-bot', 'checkout-web', 'pr-reviewer', 'ide-assist', 'shop-search', 'ops-agent', 'triage-agent']) {
      const tiles = await query(tileSpec(name, week));
      const calls = valueOf(tiles, tiles.totals.values, 'calls');
      expect(calls, name).toBeGreaterThan(0);
      // Calls by operation, and Spend by day: this week is the last 7 of its 14 days.
      const ops = await spend({ by: 'operation', caller: name, since: week });
      expect(sum(ops.rows.map((r) => r.calls)), name).toBe(calls);
      const days = await spend({ by: 'caller', caller: name, interval: 'day', since: twoWeeksStart(now) });
      const thisWeek = days.rows.filter((r) => r.day! >= week.slice(0, 10));
      isWritten(costOf(thisWeek), valueOf(tiles, tiles.totals.values, 'cost_usd'), `${name}, spend by day`);
      // The tile's link: the caller's calls of the week on the Calls page.
      const range = { since: week, until: new Date(Math.floor(now.getTime() / DAY) * DAY + DAY).toISOString() };
      const rows = await listed({ q: callerTerm(name), ...range });
      expect(callsOf(rows), name).toBe(calls);
      isWritten(costOf(rows), valueOf(tiles, tiles.totals.values, 'cost_usd'), `${name}, the calls its tile lists`);
      // Errors by vendor, and the failed attempts its total opens.
      const errors = await query(errorsSpec(name, week));
      const failed = await listed({ q: `${callerTerm(name)} -status:ok`, ...range });
      expect(failed.length, name).toBe(valueOf(errors, errors.totals.values, 'errors'));
      expect(sum(errors.rows.map((r) => r.values[0] ?? 0)), name).toBe(failed.length);
      for (const row of errors.rows) expect(failed.filter((r) => r.vendor === row.keys[0]).length, `${name} ${row.keys[0]}`).toBe(row.values[0]);
    }
  });

  it("gives every agent that called this week a week before to compare with, on its page's tiles and its chart", async () => {
    const agents = (await api.get<APIKey[]>('/admin/v1/keys')).filter((k) => kindOf(k) === 'agent').map((k) => k.name);
    const days = await spend({ by: 'caller', interval: 'day', since: twoWeeksStart(now) });
    const of = (name: string, thisWeek: boolean) => days.rows.filter((r) => r.key === name && (r.day! >= week.slice(0, 10)) === thisWeek);
    const callsIn = (rows: SpendRow[]) => sum(rows.map((r) => r.calls));
    const called = agents.filter((name) => callsIn(of(name, true)) > 0);
    expect(called).toContain('support-bot');
    // The chart's days 8 to 14, and the week the tiles compare with: calls in it, and money spent.
    expect(called.filter((name) => callsIn(of(name, false)) === 0 || costOf(of(name, false)) <= 0)).toEqual([]);
    for (const name of called) {
      const tiles = await query(tileSpec(name, week));
      expect(valueOf(tiles, tiles.totals.previous, 'calls'), name).toBeGreaterThan(0);
      expect(valueOf(tiles, tiles.totals.previous, 'cost_usd'), name).toBeGreaterThan(0);
    }
  });

  it("names in an agent's Recent calls only operations its Calls by operation chart names", async () => {
    const keys = await api.get<APIKey[]>('/admin/v1/keys');
    for (const k of keys.filter((x) => !x.revoked_at)) {
      const recent = (await api.get<{ calls: CallRow[] }>('/admin/v1/calls', { q: callerTerm(k.name), limit: '100' })).calls;
      const inWeek = recent.filter((r) => r.started_at! >= week);
      const chart = (await spend({ by: 'operation', caller: k.name, since: week })).rows.filter((r) => r.calls > 0).map((r) => r.key);
      for (const op of new Set(inWeek.map((r) => r.operation))) expect(chart, `${k.name} ${op}`).toContain(op);
      // Every call the list names is this caller's.
      expect(recent.every((r) => r.caller === k.name), k.name).toBe(true);
    }
  });

  it('dates a key no later than its first call, and its last use at its newest call', async () => {
    const keys = await api.get<APIKey[]>('/admin/v1/keys');
    // Sixty days of every caller's spend by day, read once: a key's rows are the ones under its name.
    const since = new Date(now.getTime() - 60 * DAY).toISOString();
    const days = (await spend({ by: 'caller', interval: 'day', since })).rows;
    let withCalls = 0;
    for (const k of keys) {
      const [newest] = (await api.get<{ calls: CallRow[] }>('/admin/v1/calls', { q: callerTerm(k.name), limit: '1' })).calls;
      if (!newest) continue;
      withCalls++;
      expect(k.last_used_at, k.name).toBe(newest.started_at);
      if (k.revoked_at) expect(Date.parse(newest.started_at!), k.name).toBeLessThan(Date.parse(k.revoked_at));
      const first = days.filter((r) => r.key === k.name && r.calls > 0).map((r) => r.day!).sort()[0];
      expect(first >= k.created_at.slice(0, 10), `${k.name} first spent on ${first}, made ${k.created_at}`).toBe(true);
      // None of its calls of those sixty days started before the key was made: the list that ends there is empty.
      const early = await listed({ q: callerTerm(k.name), since, until: k.created_at });
      expect(early.map((r) => r.started_at), `${k.name}, made ${k.created_at}`).toEqual([]);
    }
    // The keys that call: the web checkout, five agents, and the agent revoked since.
    expect(withCalls).toBe(7);
  });

  it('has six agents with traffic of different sizes and clients, one of them revoked, and one that was never used', async () => {
    const keys = await api.get<APIKey[]>('/admin/v1/keys');
    const agents = keys.filter((k) => kindOf(k) === 'agent');
    const since = new Date(now.getTime() - 30 * DAY).toISOString();
    const days = await spend({ by: 'caller', since });
    const sevenDays = await spend({ by: 'caller', since: week });
    const spentBy = (name: string) => days.rows.find((r) => r.key === name)?.cost_usd ?? 0;
    const callsBy = (name: string) => sevenDays.rows.find((r) => r.key === name)?.calls ?? 0;
    const busy = agents.filter((k) => spentBy(k.name) > 0);
    expect(busy.map((k) => k.name).sort()).toEqual(['ide-assist', 'ops-agent', 'pr-reviewer', 'shop-search', 'support-bot', 'triage-agent']);
    // Each called in the last 7 days, the revoked one before its revoke.
    for (const k of busy) expect(callsBy(k.name), k.name).toBeGreaterThan(0);
    expect(busy.filter((k) => k.revoked_at).map((k) => k.name)).toEqual(['triage-agent']);
    // Claude Code, Codex, Cursor, an SDK, and an agent on a plain key.
    expect([...new Set(busy.map((k) => k.client ?? ''))].sort()).toEqual(['', 'claude-code', 'codex', 'cursor', 'openai-sdk']);
    // Their sizes differ: no two spent or called alike, the largest spends a thousand times the smallest, and the
    // one with the most calls is not the one that spent most. Two agents call about as often, shop-search and
    // support-bot, some 1,600 times a week each, and which of them leads changes with the week.
    const bySpend = busy.map((k) => spentBy(k.name)).sort((a, b) => b - a);
    expect(new Set(bySpend.map((v) => v.toFixed(2))).size).toBe(busy.length);
    expect(bySpend[0] / bySpend.at(-1)!).toBeGreaterThan(1000);
    const most = (of: (name: string) => number) => busy.slice().sort((a, b) => of(b.name) - of(a.name))[0].name;
    expect(most(spentBy)).toBe('pr-reviewer');
    expect(['shop-search', 'support-bot']).toContain(most(callsBy));
    // Thirty days of the project cost a few thousand dollars, most of it the two coding agents'.
    expect(days.total.cost_usd).toBeGreaterThan(2000);
    expect(days.total.cost_usd).toBeLessThan(9000);
    expect((spentBy('pr-reviewer') + spentBy('ide-assist')) / days.total.cost_usd).toBeGreaterThan(0.7);
    // One agent was never used: no last use, no call.
    const idle = agents.filter((k) => !k.revoked_at && !k.last_used_at);
    expect(idle.map((k) => k.name)).toEqual(['ci-deploy']);
    expect((await api.get<{ calls: CallRow[] }>('/admin/v1/calls', { q: callerTerm('ci-deploy'), limit: '1' })).calls).toEqual([]);
  });

  it('counts a quota from the spend report, and has one agent near its quota and one over it, as Budgets shows them', async () => {
    const keys = await api.get<APIKey[]>('/admin/v1/keys');
    const { quotas } = await api.get<{ quotas: Quota[] }>('/admin/v1/quotas');
    const { budgets } = await api.get<{ budgets: BudgetStatus[] }>('/admin/v1/budgets');
    const agents = keys.filter((k) => kindOf(k) === 'agent').map((k) => k.name);
    const theirs = quotas.filter((q) => agents.includes(q.caller ?? ''));
    // The two coding agents' limits follow what each spent this month (keys/quotaFixtures.ts), so they are near
    // and over their quotas once each has a call in the month: minutes into one. Until then nobody has spent.
    const spentBy = (caller: string) => theirs.find((q) => q.caller === caller)?.spent_usd ?? 0;
    if (spentBy('ide-assist') > 0 && spentBy('pr-reviewer') > 0) {
      // Over a quota that only tells: nothing stopped the agent. Near one that would block: past its alert line.
      expect(theirs.filter((q) => q.share > 1).map((q) => [q.caller, q.at_limit])).toEqual([['ide-assist', 'alert']]);
      expect(theirs.filter((q) => q.share > q.alert_at && q.share <= 1).map((q) => [q.caller, q.at_limit])).toEqual([['pr-reviewer', 'block']]);
      expect(theirs.filter((q) => q.share <= q.alert_at).map((q) => q.caller)).toEqual(['support-bot']);
      const state = (caller: string) => budgets.find((b) => b.name === quotas.find((q) => q.caller === caller)!.budget)!.state;
      expect([state('pr-reviewer'), state('ide-assist'), state('support-bot')]).toEqual(['alert', 'over', 'ok']);
    }
    for (const q of quotas) {
      const row = budgets.find((b) => b.name === q.budget)!;
      expect(row.spent, q.budget).toBe(q.spent_usd);
      if (q.share > 1) expect(['over', 'exhausted'], q.budget).toContain(row.state);
      const field = q.caller !== undefined ? 'caller' : 'tenant';
      const since = q.window === 'day' ? new Date(Math.floor(now.getTime() / DAY) * DAY).toISOString() : monthStart(now);
      const paid = await spend({ by: field, [field]: (q.caller ?? q.tenant)!, payer: 'operator', since });
      expect(q.spent_usd, q.budget).toBeCloseTo(paid.total.cost_usd, 6);
      // A quota that blocks stopped its caller: nothing was spent past the call that crossed it. So what its calls
      // of the window cost without the newest one is under the limit, whatever that call cost: one call of the
      // person's can cost two thirds of a dollar, which no margin over her 5 dollars allows for.
      if (q.at_limit === 'block' && q.spent_usd >= q.limit_usd) {
        const term = q.caller !== undefined ? callerTerm(q.caller) : `tenant:${q.tenant}`;
        const rows = await listed({ q: `${term} payer:operator`, since });
        expect(costOf(rows), q.budget).toBeCloseTo(q.spent_usd, 6);
        const newest = rows.reduce((a, r) => (r.started_at! > a.started_at! ? r : a));
        expect(costOf(rows.filter((r) => r.call_id !== newest.call_id)), q.budget).toBeLessThan(q.limit_usd);
      }
    }
  });

  it('counts a budget from the calls its scope names, and has a budget in each state', async () => {
    const { budgets } = await api.get<{ budgets: BudgetStatus[] }>('/admin/v1/budgets');
    const own = budgets.filter((b) => !b.name.startsWith('quota.'));
    expect(own.length).toBeGreaterThanOrEqual(5);
    // Under, at its alert mark, over a soft limit, and blocked by a hard one.
    const inState = (s: string, hard: boolean) => budgets.filter((b) => b.state === s && Boolean(b.spec.hard) === hard).map((b) => b.name);
    expect(own.filter((b) => b.state === 'ok').map((b) => b.name)).toContain('fc');
    // The demo sets a budget's limit from what its scope has spent in the window so far (budgets/fixtures.ts,
    // ownLimits), so a monthly budget has its state once the month has spend to set it from. That is minutes
    // into a month for dollars. metered-op counts whole calls, and a limit of whole calls is 130% used from the
    // month's third call on, an hour or two in: before that it has used its limit exactly.
    const spentIn = (name: string) => budgets.find((b) => b.name === name)!.spent;
    if (spentIn('fake-a-monthly') > 0) expect(inState('alert', false)).toContain('fake-a-monthly');
    if (spentIn('quota.caller.ide-assist') > 0) expect(inState('over', false)).toContain('quota.caller.ide-assist');
    if (spentIn('metered-op') >= 3) expect(inState('over', false)).toContain('metered-op');
    // The one blocked budget is the person's hard quota, once she has spent it: from a month's third day on at the
    // latest (ledger.test.ts).
    const hers = (await spend({ by: 'caller', since: monthStart(now) })).rows.find((r) => r.key === PERSON)?.cost_usd ?? 0;
    expect(inState('exhausted', true)).toHaveLength(hers >= 5 ? 1 : 0);
    for (const name of inState('exhausted', true)) expect(name).toMatch(/^quota\.caller\.ana-example-com\./);
    const MEASURES: Record<string, string[]> = { usd: ['cost_usd'], calls: ['calls'], tokens: ['input_tokens', 'output_tokens'] };
    for (const b of own) {
      // A budget counts the calls bobr made itself, not the rows ingest took in.
      const terms = [
        'trusted:true',
        ...Object.entries(b.spec.match ?? {}).filter(([, v]) => v?.length).map(([k, v]) => `${k}:${v!.join(',')}`),
        ...Object.entries(b.spec.exclude ?? {}).filter(([, v]) => v?.length).map(([k, v]) => `-${k}:${v!.join(',')}`),
      ];
      const measures = MEASURES[b.spec.metric ?? 'usd'];
      const split = b.spec.split_by ?? [];
      const r = await query({ measures, by: split, where: terms.join(' '), since: b.window_start, limit: 50 });
      const total = (values: (number | null)[] | undefined) => sum(measures.map((m) => valueOf(r, values, m)));
      isWritten(b.spent, total(r.totals.values), `budget ${b.name}`);
      if (!split.length) continue;
      // A split budget: each bucket its page lists is the split's own row.
      const page = await api.get<{ buckets: { bucket: string; spent: number }[] }>(`/admin/v1/budgets/${b.name}`, { limit: '100' });
      expect(page.buckets.length, b.name).toBe(r.rows.length);
      for (const bucket of page.buckets) {
        const key = bucket.bucket.slice(bucket.bucket.indexOf('=') + 1);
        isWritten(bucket.spent, total(r.rows.find((x) => x.keys[0] === key)?.values), `budget ${b.name}, ${bucket.bucket}`);
      }
    }
  });

  it("lists the calls of each batch job, in number and state as the job's page says", async () => {
    const jobs: Job[] = [];
    for (let cursor = ''; ;) {
      const page = await api.get<{ jobs: Job[]; next_cursor?: string }>('/admin/v1/batch/jobs', cursor ? { cursor } : {});
      jobs.push(...page.jobs);
      cursor = page.next_cursor ?? '';
      if (!cursor) break;
    }
    expect(jobs.length).toBeGreaterThanOrEqual(3);
    for (const job of jobs) {
      const rows = await listed({ job_id: job.id });
      const last = new Map(rows.slice().sort((a, b) => (a.attempt ?? 0) - (b.attempt ?? 0)).map((r) => [r.call_id, r]));
      expect(last.size, job.operation).toBe(job.counts.succeeded + job.counts.failed);
      expect([...last.values()].filter((r) => r.status === 'ok').length, job.operation).toBe(job.counts.succeeded);
      expect(rows.every((r) => r.operation === job.operation && r.job_id === job.id && Object.keys(job.by_lane).includes(r.lane ?? '')), job.operation).toBe(true);
      expect(rows.every((r) => r.caller === job.created_by), job.operation).toBe(true);
      if (job.state === 'completed' && !job.superseded_usd) expect(costOf(rows), job.operation).toBeCloseTo(job.cost_usd, 6);
      // A job's calls are the project's: its spend report counts them under the job's operation.
      const since = new Date(Date.parse(job.created_at) - DAY).toISOString();
      const op = (await spend({ by: 'operation', operation: job.operation, since })).rows.find((r) => r.key === job.operation);
      expect(op?.calls ?? 0, job.operation).toBeGreaterThanOrEqual(last.size);
    }
  });

  it("opens from a chart's total and from a tile the calls it counted", async () => {
    // A chart of calls by operation over the week, and the rows its expand panel lists.
    const chart = await query({ measures: ['calls'], by: ['operation'], since: week, limit: 50 });
    expect(sum(chart.rows.map((r) => r.values[0] ?? 0))).toBe(chart.totals.values[0]);
    for (const row of chart.rows.slice(0, 3)) {
      const rows = await listed({ q: `operation:${row.keys[0]}`, since: week, until: hourEnd });
      expect(callsOf(rows), row.keys[0]).toBe(row.values[0]);
    }
    // Home's tiles: the last 24 hours.
    const spec = homeTiles(now);
    const tiles = await query(spec);
    const day = await listed({ since: spec.since!, until: spec.until! });
    expect(callsOf(day)).toBe(valueOf(tiles, tiles.totals.values, 'calls'));
    isWritten(costOf(day), valueOf(tiles, tiles.totals.values, 'cost_usd'), "Home's cost tile");
    // The same day by caller, as a dashboard grouped by caller draws it.
    const byCaller = await query({ measures: ['calls'], by: ['caller'], since: spec.since, until: spec.until, limit: 50 });
    for (const row of byCaller.rows) expect(callsOf(day.filter((r) => (r.caller ?? '') === row.keys[0])), `caller ${row.keys[0]}`).toBe(row.values[0]);
  });

  it('shows on the first page of Calls at least five operations and three callers, over eight operations in all', async () => {
    const first = (await api.get<{ calls: CallRow[] }>('/admin/v1/calls', { limit: '50' })).calls;
    // The first screen: the newest fifteen calls.
    const newest = [...new Map(first.map((r) => [r.call_id, r])).values()].slice(0, 15);
    expect(new Set(newest.map((r) => r.operation)).size).toBeGreaterThanOrEqual(5);
    expect(new Set(newest.map((r) => r.caller).filter(Boolean)).size).toBeGreaterThanOrEqual(3);
    // The week: at least eight operations through the gateway, on five models and three vendors.
    const count = async (by: string) => (await query({ measures: ['calls'], by: [by], where: 'source:gateway', since: week, limit: 50 })).rows.map((r) => r.keys[0]);
    expect((await count('operation')).length).toBeGreaterThanOrEqual(8);
    expect((await count('model')).sort()).toEqual(['embed-1', 'large-1', 'mid-1', 'small-1', 'small-2']);
    expect((await count('vendor')).sort()).toEqual(['fake-a', 'fake-b', 'fake-c']);
    // Two to four calls in a hundred failed, and some of the rest needed a second attempt.
    const rates = await query({ grain: 'calls', measures: ['calls', 'error_rate'], since: week });
    expect(valueOf(rates, rates.totals.values, 'error_rate')).toBeGreaterThan(0.02);
    expect(valueOf(rates, rates.totals.values, 'error_rate')).toBeLessThan(0.04);
    const day = await listed({ since: new Date(now.getTime() - DAY).toISOString() });
    const again = day.filter((r) => r.status === 'ok' && (r.attempt ?? 1) > 1);
    const firstOf = new Map(day.filter((r) => r.attempt === 1).map((r) => [r.call_id, r.vendor]));
    expect(again.some((r) => firstOf.get(r.call_id) === r.vendor)).toBe(true);
    expect(again.some((r) => firstOf.get(r.call_id) !== r.vendor)).toBe(true);
  });

  it('lists traces of four agents, with users and sessions that repeat, one failed and one recovered among the newest', async () => {
    const { traces } = await api.get<{ traces: TraceSummary[] }>('/admin/v1/traces', { limit: '100' });
    const newest = traces.slice(0, 14);
    const keys = (await api.get<APIKey[]>('/admin/v1/keys')).map((k) => k.name);
    const agents = [...new Set(newest.flatMap((t) => t.agents))];
    expect(agents.sort()).toEqual(['ide-assist', 'pr-reviewer', 'shop-search', 'support-bot']);
    // An agent a trace names is an agent of the project.
    for (const agent of new Set(traces.flatMap((t) => t.agents))) expect(keys, agent).toContain(agent);
    const statuses = newest.map(summaryStatus);
    expect(statuses).toContain('recovered');
    expect(statuses).toContain('error');
    const times = (ids: (string | undefined)[]) => {
      const n = new Map<string, number>();
      for (const id of ids) if (id) n.set(id, (n.get(id) ?? 0) + 1);
      return [...n.values()].filter((v) => v > 1).length;
    };
    expect(times(newest.map((t) => t.user_id))).toBeGreaterThanOrEqual(3);
    expect(times(newest.map((t) => t.session_id))).toBeGreaterThanOrEqual(2);
  });

  it('lists under a trace the calls the Calls page lists for it, and counts traces one way', async () => {
    const { traces } = await api.get<{ traces: TraceSummary[] }>('/admin/v1/traces', { limit: '100' });
    expect(traces.length).toBeGreaterThan(20);
    for (const t of traces.slice(0, 8)) {
      const rows = await listed({ q: `trace_id:${t.trace_id}` });
      expect(callsOf(rows), t.trace_id).toBe(t.calls);
      expect(costOf(rows), t.trace_id).toBeCloseTo(t.cost_usd, 6);
      for (const op of new Set(rows.map((r) => r.operation!))) expect(t.operations, t.trace_id).toContain(op);
      const detail = await api.get<{ trace: TraceSummary }>(`/admin/v1/traces/${t.trace_id}`);
      expect([detail.trace.calls, detail.trace.cost_usd]).toEqual([t.calls, t.cost_usd]);
    }
    // A chart of traces counts what the list lists.
    const since = new Date(now.getTime() - DAY).toISOString();
    const counted = await query({ measures: ['traces'], since, until: hourEnd });
    const inDay = await api.get<{ traces: TraceSummary[] }>('/admin/v1/traces', { limit: '100', since });
    expect(counted.totals.values[0]).toBe(inDay.traces.length);
    // A session and a user count the traces the list filters to them, and a session's own calls open.
    const { sessions } = await api.get<{ sessions: SessionSummary[] }>('/admin/v1/sessions');
    for (const s of sessions) {
      const own = await api.get<{ traces: TraceSummary[] }>('/admin/v1/traces', { limit: '100', q: `session:${s.session_id}` });
      expect(own.traces.length, s.session_id).toBe(s.traces);
      const detail = await api.get<SessionDetail>(`/admin/v1/sessions/${s.session_id}`);
      expect(s.calls, s.session_id).toBe(sum(own.traces.map((t) => t.calls)) + detail.calls.length);
      for (const c of detail.calls) {
        const call = await api.get<{ attempts: CallRow[] }>(`/admin/v1/calls/${c.call_id}`);
        expect(call.attempts[0]).toMatchObject({ operation: c.operation, model: c.model, status: c.status });
      }
    }
    const { users } = await api.get<{ users: UserSummary[] }>('/admin/v1/users');
    for (const u of users) {
      const own = await api.get<{ traces: TraceSummary[] }>('/admin/v1/traces', { limit: '100', q: `user:${u.user_id}` });
      expect(own.traces.length, u.user_id).toBe(u.traces);
    }
  });

  it('names only what the project has: its keys and people, its models, its vendors', async () => {
    const keys = (await api.get<APIKey[]>('/admin/v1/keys')).map((k) => k.name);
    const since = new Date(now.getTime() - 30 * DAY).toISOString();
    const names = async (by: string) => (await spend({ by, since })).rows.map((r: SpendRow) => r.key).filter(Boolean);
    for (const caller of await names('caller')) {
      expect(keys.includes(caller) || OWN_CALLERS.includes(caller) || /^[a-z]+@example\.com$/.test(caller), caller).toBe(true);
    }
    const models = (await api.get<ApiObject[]>('/admin/v1/objects/model')).map((m) => m.name);
    // A call through the gateway runs a model of the registry; an app that calls its vendor itself may run another.
    const byModel = await query({ measures: ['calls'], by: ['model'], where: 'source:gateway', since: since, limit: 50 });
    expect(byModel.rows.length).toBeGreaterThan(2);
    for (const row of byModel.rows) expect(models, row.keys[0]).toContain(row.keys[0]);
    const vendors = (await api.get<ApiObject[]>('/admin/v1/objects/vendor')).map((v) => v.name);
    for (const vendor of await names('vendor')) expect(vendors, vendor).toContain(vendor);
    // A batch job runs an operation of the registry, so its link opens that operation, and so does every call
    // through the gateway, a job's rows among them.
    const operations = (await api.get<ApiObject[]>('/admin/v1/objects/operation')).map((o) => o.name);
    const jobs = (await api.get<{ jobs: Job[] }>('/admin/v1/batch/jobs', { operation: '' })).jobs.map((j) => j.operation);
    expect(jobs.length).toBeGreaterThan(0);
    for (const operation of jobs) expect(operations, `a batch job's operation ${operation}`).toContain(operation);
    const gateway = await query({ measures: ['calls'], by: ['operation'], where: 'source:gateway', since, limit: 50 });
    for (const row of gateway.rows) expect(operations, row.keys[0]).toContain(row.keys[0]);
  });
});

describe('a route of the demo has one owner', () => {
  // A path the route answers: its own, or for a pattern its source with each group filled in.
  const FILLS = ['operation', '1', '0'.repeat(32), '0'.repeat(16), '00000000-0000-0000-0000-000000000000'];
  const GROUP = /\((?:[^()]|\([^()]*\))*\)/g;
  function sample(path: string | RegExp): string {
    if (typeof path === 'string') return path;
    // An optional group (a query a path may end with) is left out; every other group takes a fill it accepts.
    // A lookahead (the kinds a pattern leaves to another fixture) takes no part of the path.
    const plain = path.source.replace(/^\^|\$$/g, '').replace(/\(\?!(?:[^()]|\([^()]*\))*\)/g, '').replace(/\((?:[^()]|\([^()]*\))*\)\?/g, '')
      .replace(/\\\//g, '/');
    return plain.replace(GROUP, (group) => {
      const whole = new RegExp(`^${group}$`);
      return [...FILLS, group.slice(1, -1).split('|')[0]].find((fill) => whole.test(fill)) ?? group;
    }).replace(/\\([.?-])/g, '$1');
  }
  const answers = (path: string | RegExp, at: string) => (typeof path === 'string' ? path === at : path.test(at));

  it('reads a sample path as each pattern would answer it', () => {
    expect(sample('/admin/v1/keys')).toBe('/admin/v1/keys');
    expect(sample(/^\/admin\/v1\/keys\/([^/]+)\/rename$/)).toBe('/admin/v1/keys/operation/rename');
    expect(sample(/^\/admin\/v1\/changes\/(\d+)\/revert$/)).toBe('/admin/v1/changes/1/revert');
  });

  // A folder's own routes answer in the order its file lists them: two of them may answer one path. Two folders
  // may not: which one answered would be the order the folders load in.
  it('answers each path from one owner, whatever order the folders load in', () => {
    expect(demoRoutes.length).toBeGreaterThan(150);
    expect(Object.keys(demoParts)).toEqual(expect.arrayContaining(['alerts', 'analytics', 'calls', 'keys', 'registry', 'base']));
    const twice: string[] = [];
    for (const [owner, routes] of Object.entries(demoParts)) {
      for (const r of routes) {
        const at = sample(r.path);
        expect(answers(r.path, at), `${r.method} ${String(r.path)} answers its own sample ${at}`).toBe(true);
        const owners = Object.entries(demoParts).filter(([, other]) => other.some((x) => x.method === r.method && answers(x.path, at))).map(([name]) => name);
        if (owners.length > 1) twice.push(`${r.method} ${at}: ${owners.join(' and ')} (${owner}: ${String(r.path)})`);
      }
    }
    expect([...new Set(twice)]).toEqual([]);
  });

  it('fails when a second folder answers a path', () => {
    const second = [{ method: 'POST', path: '/admin/v1/query', reply: () => ({ body: {} }) }];
    const owners = Object.entries({ ...demoParts, other: second }).filter(([, routes]) => routes.some((x) => x.method === 'POST' && answers(x.path, '/admin/v1/query')));
    expect(owners.map(([name]) => name)).toEqual(['alerts', 'other']);
  });
});

describe('the emptied demo', () => {
  const empty = () => history.replaceState(null, '', '/?fixture=empty');
  afterAll(() => history.replaceState(null, '', '/'));

  it('has no call, no spend, no trace and no budget on any page, and a query counts none', async () => {
    empty();
    const since = new Date(now.getTime() - 30 * DAY).toISOString();
    expect((await spend({ by: 'caller', since })).rows).toEqual([]);
    expect((await spend({ by: 'operation', since })).total.calls).toBe(0);
    expect(await listed({ since })).toEqual([]);
    for (const [path, list] of [['/admin/v1/traces', 'traces'], ['/admin/v1/sessions', 'sessions'], ['/admin/v1/users', 'users'],
      ['/admin/v1/budgets', 'budgets'], ['/admin/v1/quotas', 'quotas'], ['/admin/v1/batch/jobs', 'jobs']]) {
      expect((await api.get<Record<string, unknown[]>>(path))[list], path).toEqual([]);
    }
    expect(await api.get<APIKey[]>('/admin/v1/keys')).toEqual([]);
    for (const spec of [{ measures: ['calls', 'cost_usd'], since }, { measures: ['calls'], by: ['caller'], since }, { measures: ['traces'], since }]) {
      const r = await query(spec);
      expect([r.rows, r.totals.values.every((v) => !v)]).toEqual([[], true]);
    }
  });

  it('names only the key made in it, and the first call that key sends', async () => {
    empty();
    await api.send('POST', '/admin/v1/keys', { name: 'first-agent', role: 'call', client: 'codex' });
    expect((await api.get<APIKey[]>('/admin/v1/keys')).map((k) => k.name)).toEqual(['first-agent']);
    // The quickstart waits for the key's first call: its third read finds one.
    const wait = () => api.get<{ calls: CallRow[] }>('/admin/v1/calls', { q: 'caller:first-agent', limit: '1' });
    expect([(await wait()).calls.length, (await wait()).calls.length, (await wait()).calls.length]).toEqual([0, 0, 1]);
    const all = await listed({});
    expect(all.map((r) => r.caller)).toEqual(['first-agent']);
    // The emptied project has no operation, model or vendor, so the call names none.
    expect([all[0].operation, all[0].model, all[0].vendor]).toEqual([undefined, undefined, undefined]);
    expect((await spend({ by: 'caller', since: new Date(now.getTime() - DAY).toISOString() })).rows).toEqual([]);
  });
});
