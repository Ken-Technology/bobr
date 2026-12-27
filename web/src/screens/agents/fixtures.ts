// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented skills for `pnpm demo`, and its answers about one caller. The keys the screen makes go to the Keys
// screen's fixture store, so a key made here is listed there.
//
// A caller's numbers are read from two routes: the spend report (the lists' spend and calls, an agent's chart of
// its days and of its operations) and the query (an agent's tiles, its failed attempts by vendor, the lists' error
// rates). The demo's spend and its analytics are two generators that give a caller different operations, so the
// query about a caller is answered here from the spend report's own rows (callerAnswer): a caller's page, its
// line in a list and a chart opened from either add up to the same calls, dollars and errors.
import type { components } from '../../api/schema';
import type { SpendReport, SpendRow } from '../../api/types';
import { callerNow } from '../../fixtures/callers';
import { emptyDemo } from '../../fixtures/empty';
import type { FixtureReply, FixtureRoute } from '../../fixtures/transport';
import { fixtures as alerts } from '../alerts/fixtures';
import { MEASURES } from '../analytics/analytics';
import { answer as analytics, parseWhere } from '../analytics/fixtures';
import { DEMO_KEY, keyFixtures } from '../keys/fixtures';
import { fixtures as spendRoutes } from '../spend/fixtures';

export { DEMO_KEY };

type SkillList = components['schemas']['SkillList'];
type QuerySpec = components['schemas']['QuerySpec'];
type QueryResult = components['schemas']['QueryResult'];
type QueryRow = components['schemas']['QueryRow'];

const SKILLS: SkillList = {
  skills: [
    {
      name: 'bobr-model-switch',
      description: 'Move one operation to another model with a reason, watch its next calls, and revert when they fail.',
      version: '0.0.0-demo',
      sha256: '1111111111111111111111111111111111111111111111111111111111111111',
    },
    {
      name: 'bobr-spend-review',
      description: 'Read a month of spend by group and operation, and name the operations that grew the most.',
      version: '0.0.0-demo',
      sha256: '2222222222222222222222222222222222222222222222222222222222222222',
    },
  ],
};

const skills: FixtureRoute = { method: 'GET', path: '/admin/v1/skills', reply: () => ({ body: SKILLS }) };

const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');
const round = (v: number) => Math.round(v * 1e6) / 1e6;
const div = (a: number, b: number) => (b ? a / b : 0);

// What a spend row counts. A measure of the query is made from these, as the report's own columns are.
const SUMS = ['calls', 'cost_usd', 'wasted_cost_usd', 'unpriced_calls', 'input_tokens', 'cache_read_tokens', 'cache_write_tokens',
  'cache_write_long_tokens', 'reasoning_tokens', 'output_tokens', 'errors'] as const;
type Sums = Record<(typeof SUMS)[number], number>;
const zero = (): Sums => Object.fromEntries(SUMS.map((k) => [k, 0])) as Sums;
const FROM_SPEND: Record<string, (s: Sums) => number> = {
  ...Object.fromEntries(SUMS.map((k) => [k, (s: Sums) => s[k]])),
  // A spend row counts failed attempts, not the calls that failed for good: here each is a failed call.
  failed_calls: (s) => s.errors,
  error_rate: (s) => div(s.errors, s.calls),
  cost_per_call_usd: (s) => div(s.cost_usd, s.calls),
};
// The dimensions a spend row has that mean in a query what they mean in the report.
const DIMS = ['caller', 'operation', 'group', 'model', 'vendor'];

const spendRoute = spendRoutes.find((r) => r.method === 'GET' && r.path === '/admin/v1/spend')!;
// The query route the demo would answer with were this one not before it: the alerts', which hands on to analytics'.
const nextQuery = alerts.find((r) => r.method === 'POST' && r.path === '/admin/v1/query')!;

async function spend(q: Record<string, string>): Promise<SpendRow[]> {
  const out = await spendRoute.reply({ method: 'GET', path: '/admin/v1/spend', query: new URLSearchParams(q), headers: {} }, null);
  return (out.body as SpendReport | undefined)?.rows ?? [];
}

// A Bag is what some calls add up to, and how many of them each operation made: a measure a spend row cannot
// give (a time, a share) is each operation's own, weighted by those calls.
interface Bag { s: Sums; ops: Map<string, number> }
interface Group { keys: string[]; all: Bag; buckets: Map<number, Bag> }
const bag = (): Bag => ({ s: zero(), ops: new Map() });
function add(into: Bag, from: Bag): void {
  for (const k of SUMS) into.s[k] += from.s[k];
  for (const [op, n] of from.ops) into.ops.set(op, (into.ops.get(op) ?? 0) + n);
}

// groupsOf sums the spend rows of [from, to) into one group per key of by (one group of no key without it), each
// with its days. callers narrows to those callers; none is every caller. The report counts whole UTC days, today
// up to the hour now is in: a day the window holds a part of counts for that part, so a window that starts at 11:00
// has 13 hours of its first day. failed keeps what failed alone: its attempts as the calls, their cost as the cost.
async function groupsOf(by: string | undefined, callers: string[] | undefined, failed: boolean, from: number, to: number, now: number) {
  const groups = new Map<string, Group>();
  const total = bag();
  const range = { since: iso(Math.floor(from / DAY) * DAY), until: iso(to) };
  // One read per operation, so every row knows its operation.
  for (const op of (await spend({ by: 'operation', ...range })).map((r) => r.key)) {
    for (const caller of callers ?? ['']) {
      for (const r of await spend({ by: by ?? 'operation', operation: op, interval: 'day', ...(caller && { caller }), ...range })) {
        const day = Date.parse(`${r.day}T00:00:00Z`);
        const end = Math.min(day + DAY, Math.floor(now / HOUR) * HOUR);
        const part = (Math.min(to, end) - Math.max(from, day)) / (end - day);
        if (!(part > 0)) continue;
        const cell = bag();
        for (const k of SUMS) cell.s[k] = k.endsWith('_usd') ? (r[k] ?? 0) * part : Math.round((r[k] ?? 0) * part);
        if (failed) cell.s = { ...zero(), calls: cell.s.errors, errors: cell.s.errors, cost_usd: cell.s.wasted_cost_usd, wasted_cost_usd: cell.s.wasted_cost_usd };
        if (failed && !cell.s.errors) continue;
        cell.ops.set(op, cell.s.calls);
        const keys = by ? [r.key] : [];
        let g = groups.get(keys.join());
        if (!g) groups.set(keys.join(), (g = { keys, all: bag(), buckets: new Map() }));
        add(g.all, cell);
        add(total, cell);
        add(g.buckets.get(day) ?? g.buckets.set(day, bag()).get(day)!, cell);
      }
    }
  }
  return { groups, total };
}

// callerAnswer answers a query about callers from the spend report's rows, or nothing when it is not one it can
// read there: then the next route answers. It reads a query that names its callers (caller:a,b, alone or with
// -status:ok) or breaks down by caller, by at most one dimension a spend row has, whole or by day, with compare,
// order and limit as the server reads them. A measure the rows cannot give and that does not add up (a p95, a
// share) is each operation's own in the analytics fixture, weighted by the caller's calls of it. The analytics
// fixture checks the query first: what it refuses, it refuses.
async function callerAnswer(spec: QuerySpec, now: number): Promise<FixtureReply | undefined> {
  if (emptyDemo() || spec.saved || spec.window !== undefined || (spec.grain && spec.grain !== 'calls' && spec.grain !== 'attempts')) return undefined;
  const filters = parseWhere(spec.where ?? '');
  const by = spec.by ?? [];
  if (typeof filters === 'string' || by.length > 1 || (by[0] && !DIMS.includes(by[0])) || (spec.interval && spec.interval !== 'day')) return undefined;
  const who = filters.filter((f) => f.key === 'caller' && f.op === 'eq' && !f.negate);
  const fails = filters.filter((f) => f.key === 'status' && f.op === 'eq' && f.values.join() === (f.negate ? 'ok' : 'error'));
  if (filters.length !== who.length + fails.length || who.length > 1 || fails.length > 1 || (!who.length && by[0] !== 'caller')) return undefined;
  const measures = spec.measures?.length ? spec.measures : ['calls'];
  const others = measures.filter((m) => !FROM_SPEND[m]);
  if (others.some((m) => MEASURES.find((x) => x.name === m)?.additive !== false) || (others.length && fails.length)) return undefined;
  const checked = analytics(spec, now);
  if (checked.status) return undefined;

  const until = spec.until ? Date.parse(spec.until) : Math.floor(now / HOUR) * HOUR + HOUR;
  const since = spec.since ? Date.parse(spec.since) : until - DAY;
  const shift = spec.compare === 'week' ? 7 * DAY : until - since;
  const callers = who[0] && [...new Set(who[0].values.map(callerNow))];
  const sum = (from: number, to: number) => groupsOf(by[0], callers, fails.length > 0, from, to, now);
  // Each operation's own value of the measures the rows cannot give, over a window.
  const ownOf = (from: number, to: number) => {
    const r = analytics({ grain: spec.grain, measures: others, by: ['operation'], since: iso(from), until: iso(to), limit: 50 }, now).body as QueryResult;
    return new Map((r.rows ?? []).map((row) => [row.keys[0], row.values]));
  };
  const cur = { ...(await sum(since, until)), own: others.length ? ownOf(since, until) : undefined };
  const prev = spec.compare ? { ...(await sum(since - shift, until - shift)), own: others.length ? ownOf(since - shift, until - shift) : undefined } : undefined;
  const value = (m: string, b: Bag, own?: Map<string, (number | null)[]>): number => {
    if (FROM_SPEND[m]) return FROM_SPEND[m](b.s);
    let calls = 0;
    let weighed = 0;
    for (const [op, n] of b.ops) {
      const v = own?.get(op)?.[others.indexOf(m)];
      if (v === null || v === undefined) continue;
      calls += n;
      weighed += n * v;
    }
    return div(weighed, calls);
  };
  const row = (keys: string[], b: Bag, before?: Bag): QueryRow => {
    const r: QueryRow = { keys, values: measures.map((m) => round(value(m, b, cur.own))) };
    if (prev) {
      r.previous = measures.map((m) => round(value(m, before ?? bag(), prev.own)));
      r.delta = r.values.map((v, i) => round((v ?? 0) - (r.previous![i] ?? 0)));
    }
    return r;
  };

  // Rank the keys by the order, keep limit of them and fold the rest into _other, as the server does.
  const [, sign, name] = /^(-|delta:)?(.+)$/.exec(spec.order || `-${measures[0]}`)!;
  const id = (g: Group) => g.keys.join();
  const score = (g: Group) => {
    const v = value(name, g.all, cur.own);
    if (sign === 'delta:') return v - value(name, prev!.groups.get(id(g))?.all ?? bag(), prev!.own);
    return sign === '-' ? v : -v;
  };
  const ranked = [...cur.groups.values()].sort((a, b) => score(b) - score(a) || (id(a) < id(b) ? -1 : 1));
  const kept = by.length ? ranked.slice(0, spec.limit || 10) : ranked;
  const parts = kept.map((g) => ({ g, before: prev?.groups.get(id(g)) }));
  const fold = (keys: string[], groups: Group[]): Group => {
    const out: Group = { keys, all: bag(), buckets: new Map() };
    for (const g of groups) {
      add(out.all, g.all);
      for (const [day, b] of g.buckets) add(out.buckets.get(day) ?? out.buckets.set(day, bag()).get(day)!, b);
    }
    return out;
  };
  if (kept.length < ranked.length) {
    const names = new Set(kept.map(id));
    parts.push({ g: fold(['_other'], ranked.slice(kept.length)), before: prev && fold(['_other'], [...prev.groups.values()].filter((g) => !names.has(id(g)))) });
  }
  const rows: QueryRow[] = parts.flatMap(({ g, before }) => (spec.interval
    ? [...g.buckets.entries()].sort((a, b) => a[0] - b[0]).map(([day, b]) => row([...g.keys, iso(day)], b, before?.buckets.get(Math.floor((day - shift) / DAY) * DAY)))
    : [row(g.keys, g.all, before?.all)]));
  // The columns and the filters are the analytics fixture's: it read the same query.
  return { body: { ...(checked.body as QueryResult), rows, totals: row([], cur.total, prev?.total) } };
}

// callerQuery is POST /admin/v1/query for the demo: a query about callers is answered from the spend rows, and any
// other by the route that would have answered it.
export const callerQuery: FixtureRoute = {
  method: 'POST',
  path: '/admin/v1/query',
  reply: async (req, match) => {
    let spec: QuerySpec | undefined;
    try {
      spec = JSON.parse(req.body ?? '{}') as QuerySpec;
    } catch {
      spec = undefined;
    }
    return (spec && await callerAnswer(spec, Date.now())) ?? nextQuery.reply(req, match);
  },
};

// agentFixtures answers the skills, and the keys from a new key store: each call starts with the seeded keys only.
export function agentFixtures(): FixtureRoute[] {
  return [skills, ...keyFixtures()];
}

// The demo's key routes are the Keys screen's, one store for both screens. This folder is the first the demo
// loads, so its query route is the one asked, before the alerts' and the analytics'.
export const fixtures: FixtureRoute[] = [skills, callerQuery];
