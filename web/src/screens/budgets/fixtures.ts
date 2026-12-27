// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented budgets for `pnpm demo` and the tests: one in each state, a split one, an observe one and
// one with a forecast. Times are relative to now. budgetFixtures() makes a fresh store, so a test's
// writes stay in that test. In the demo the budgets are the demo project's own (ledger): what each has spent is
// what the calls its scope names add up to in the demo's ledger (src/fixtures/ledger.ts), its limit is set from
// that so the budget keeps its state on any day, and the preview replays the ledger. Only fixtures mode and the
// tests import this file.
import type { ApiRequest } from '../../api/client';
import type { ApiObject, Change, NoChange, WriteResult } from '../../api/types';
import { registerSetKind, setKindObject, writeSetKind } from '../../fixtures/changeSets';
import { BORN, fieldOf, scan } from '../../fixtures/ledger';
import { registerRenamer } from '../../fixtures/renames';
import type { FixtureRoute } from '../../fixtures/transport';
import { NAME } from '../../lib/objects';
import { dayEnd } from '../budget/budget';
import { quotaBudgets, quotaShaped } from '../keys/quotaFixtures';
import {
  type BudgetLevel, type BudgetList, type BudgetPreview, type BudgetPreviewBucket, type BudgetSpec, type BudgetStatus, bucketTotal, scopeWords, ticks,
  zoneMidnight,
} from './budgets';

const DAY = 86_400_000;

// at is now plus days, as an ISO time.
const at = (now: Date, days: number) => new Date(now.getTime() + days * DAY).toISOString();

// windowOf is a window's start and end in UTC: back 0 is the current one, 1 the one before. A total
// window runs from starts_at and has no end.
export function windowOf(spec: BudgetSpec, now: Date, back = 0): { start: Date; end?: Date } {
  const y = now.getUTCFullYear();
  const m = now.getUTCMonth();
  const d = now.getUTCDate();
  switch (spec.window || 'month') {
    case 'total':
      return { start: new Date(spec.starts_at ?? now.toISOString()) };
    case 'day':
      return { start: new Date(Date.UTC(y, m, d - back)), end: new Date(Date.UTC(y, m, d - back + 1)) };
    case 'week': {
      const monday = d - ((now.getUTCDay() + 6) % 7) - 7 * back;
      return { start: new Date(Date.UTC(y, m, monday)), end: new Date(Date.UTC(y, m, monday + 7)) };
    }
    default:
      return { start: new Date(Date.UTC(y, m - back, 1)), end: new Date(Date.UTC(y, m - back + 1, 1)) };
  }
}

// withDefaults is a spec as the list answers it, its defaults filled.
export function withDefaults(spec: BudgetSpec): BudgetSpec {
  return {
    metric: 'usd', window: 'month', timezone: 'UTC', hard: false, mode: 'enforce', fail: '', ...spec,
    alert_at: spec.alert_at?.length ? spec.alert_at : [0.8],
  };
}

const FIELDS = ['vendor', 'model', 'group', 'operation', 'tenant', 'payer', 'caller'] as const;

// A Counted is what a budget counted, by bucket ('' when it does not split): each trusted row of the ledger in its
// scope with what it adds, oldest first. untrusted is what the rows ingest took in would have added: a budget
// leaves them out and says how much that is.
export interface Counted { buckets: Map<string, { t: number; v: number }[]>; untrusted: number }

// counted reads the demo's ledger as a budget counts: the rows from since up to until that spec's match names and
// its exclude does not, in dollars, in calls (a call counts once, with its last attempt) or in input and output
// tokens. now is the time the ledger is read at.
export function counted(spec: BudgetSpec, since: number, until: number, now: number): Counted {
  const out: Counted = { buckets: new Map(), untrusted: 0 };
  const split = spec.split_by ?? [];
  scan(since, until, now, (e) => {
    const r = e.row;
    for (const f of FIELDS) {
      const want = (spec.match as Record<string, string[] | undefined> | undefined)?.[f];
      const not = (spec.exclude as Record<string, string[] | undefined> | undefined)?.[f];
      if ((want?.length && !want.includes(fieldOf(r, f))) || not?.includes(fieldOf(r, f))) return;
    }
    const v = spec.metric === 'calls' ? (e.last ? 1 : 0) : spec.metric === 'tokens' ? (r.usage?.input_tokens ?? 0) + (r.usage?.output_tokens ?? 0) : r.cost_usd ?? 0;
    if (!v) return;
    if (!r.trusted) {
      out.untrusted += v;
      return;
    }
    const bucket = split.map((d) => `${d}=${fieldOf(r, d)}`).join(',');
    const rows = out.buckets.get(bucket) ?? [];
    if (!rows.length) out.buckets.set(bucket, rows);
    rows.push({ t: e.t, v });
  });
  for (const rows of out.buckets.values()) rows.sort((a, b) => a.t - b.t);
  return out;
}

// spentOf is what a bucket's rows add up to, to a billionth.
export const spentOf = (rows: { v: number }[] = []) => Math.round(rows.reduce((a, r) => a + r.v, 0) * 1e9) / 1e9;

// SHARES is the share of its limit each of the demo's budgets has used, which says its state: one past its alert
// line, one with room and a forecast, one over, one still counting, one that only watches and is over.
const SHARES: Record<string, number> = { 'fake-a-monthly': 0.85, fc: 0.6, 'metered-op': 1.3, 'new-one': 0.12, watch: 1.1 };

// round3 is v to three digits, as a person would write a limit; whole, at least 1 and no fraction.
function round3(v: number, whole: boolean): number {
  if (!(v > 0)) return 0;
  const r = Number(v.toPrecision(3));
  return whole ? Math.max(1, Math.round(r)) : r;
}

// ownLimits sets each of the demo's budgets a limit its spend so far has used the share SHARES says of. tenant-cap
// alerts only, with a limit a tenant: the tenant that spends most has a higher one of its own and is over it, the
// next is past the alert line. A budget whose scope has spent nothing yet keeps the limit written above.
function ownLimits(st: Record<string, { version: number; spec: BudgetSpec }>, now: Date): void {
  for (const [name, b] of Object.entries(st)) {
    const full = withDefaults(b.spec);
    const c = counted(full, windowOf(full, now).start.getTime(), now.getTime(), now.getTime());
    if (name === 'tenant-cap') {
      const tenants = [...c.buckets].map(([bucket, rows]) => [bucket.slice(bucket.indexOf('=') + 1), spentOf(rows)] as const).sort((x, y) => y[1] - x[1]);
      b.spec = { ...b.spec, hard: false };
      delete b.spec.switch_to;
      if (tenants.length > 1) {
        b.spec.limit = round3(tenants[1][1] / 0.85, false) || b.spec.limit;
        b.spec.bucket_limits = { [tenants[0][0]]: round3(tenants[0][1] / 1.15, false) || b.spec.limit };
      }
      continue;
    }
    b.spec.limit = round3(spentOf(c.buckets.get('')) / SHARES[name], full.metric !== 'usd') || b.spec.limit;
  }
}

// storedBudgets are the budget objects as an admin wrote them, with their versions. With ledger they are the
// demo's own: the same scopes, each limit set from what the demo's calls spent (ownLimits).
export function storedBudgets(now = new Date(), ledger = false): Record<string, { version: number; spec: BudgetSpec }> {
  const st = writtenBudgets(now);
  if (ledger) ownLimits(st, now);
  return st;
}

function writtenBudgets(now: Date): Record<string, { version: number; spec: BudgetSpec }> {
  return {
    'fake-a-monthly': {
      version: 3,
      spec: {
        match: { vendor: ['fake-a'] }, limit: 5, alert_at: [0.8], notify: ['ops-hook'], note: 'Caps the fake-a account',
        exempt: [
          { models: ['promo-1'], until: '2020-01-01T00:00:00Z' },
          { models: ['promo-2', 'promo-3'], until: '2099-01-01T00:00:00Z' },
        ],
      },
    },
    'metered-op': { version: 1, spec: { match: { operation: ['support.classify'] }, metric: 'calls', limit: 7, alert_at: [0.5, 0.8] } },
    'tenant-cap': {
      version: 2,
      spec: {
        match: { operation: ['support.reply'] }, split_by: ['tenant'], limit: 3, hard: true, switch_to: 'small-1', notify: ['ops-hook'],
        note: 'Per-customer cap',
      },
    },
    watch: { version: 1, spec: { match: { group: ['search'] }, metric: 'tokens', limit: 2_000_000, window: 'week', mode: 'observe' } },
    fc: {
      version: 1,
      spec: {
        match: { group: ['agents'] }, limit: 500, window: 'total', timezone: 'Europe/Berlin',
        // 00:00 in Berlin, ten days ago, as the form writes it: the day before in UTC.
        starts_at: zoneMidnight(new Date(Math.floor(now.getTime() / DAY - 10) * DAY).toISOString().slice(0, 10), 'Europe/Berlin'),
        alert_at: [0.7, 0.9],
      },
    },
    'new-one': { version: 1, spec: { match: { model: ['large-1', 'small-2'] }, exclude: { vendor: ['fake-c'] }, limit: 100, window: 'week' } },
  };
}

// status is one row of the list. Its state follows from what it used, as the server reads it, unless the
// row is still counting.
function status(name: string, spec: BudgetSpec, now: Date, s: { counting?: boolean; spent: number; used: number; counts: Record<string, number> }): BudgetStatus {
  const full = withDefaults(spec);
  const w = windowOf(full, now);
  return {
    name, spec: full, def_hash: `h-${name}`, state: s.counting ? 'counting' : levelOf(full, s.used), window_start: w.start.toISOString(),
    ...(w.end ? { resets_at: w.end.toISOString() } : {}),
    spent: s.spent, limit: spec.limit, used: s.used, bucket_counts: s.counts,
  };
}

// bucketLimit is the limit of one bucket of a split budget: its own when the budget splits one way and names it.
export function bucketLimit(spec: BudgetSpec, bucket: string): number {
  const value = bucket.slice(bucket.indexOf('=') + 1);
  return (spec.split_by?.length === 1 ? spec.bucket_limits?.[value] : undefined) ?? spec.limit;
}

// ownList is the demo's own list: each budget with what the demo's calls spent in its window, the share of its
// limit that is, and the state that follows. A split budget's row is its buckets' sum, as far along as its
// fullest bucket. new-one was just made and is still counting. fc's forecast is its last three days' pace.
function ownList(now: Date): BudgetStatus[] {
  const t = now.getTime();
  return Object.entries(storedBudgets(now, true)).map(([name, { spec }]) => {
    const full = withDefaults(spec);
    const c = counted(full, windowOf(full, now).start.getTime(), t, t);
    const buckets = [...c.buckets].map(([bucket, rows]) => ({ spent: spentOf(rows), limit: bucketLimit(full, bucket) }));
    const spent = Math.round(buckets.reduce((a, b) => a + b.spent, 0) * 1e9) / 1e9;
    const counts: Record<string, number> = {};
    for (const b of buckets) counts[levelOf(full, b.spent / b.limit)] = (counts[levelOf(full, b.spent / b.limit)] ?? 0) + 1;
    const row = status(name, spec, now, {
      counting: name === 'new-one', spent, used: Math.max(0, ...buckets.map((b) => b.spent / b.limit)),
      counts: name === 'new-one' ? { counting: 1 } : buckets.length ? counts : { ok: 1 },
    });
    if (name === 'fc') {
      const pace = spentOf(counted(full, t - 3 * DAY, t, t).buckets.get('')) / 3;
      const remaining = Math.max(0, row.limit - spent);
      if (pace > 0) {
        row.forecast = {
          bucket: '', spent, remaining, rate_per_day: pace, since: at(now, -3), runs_out_at: at(now, remaining / pace), runs_out_in_window: true,
        };
      }
    }
    return row;
  }).sort((a, b) => (a.name < b.name ? -1 : 1));
}

// budgetList is the list the screen reads, by name. A test changes one budget and keeps the rest. With ledger it
// is the demo's own (ownList).
export function budgetList(now = new Date(), ledger = false): BudgetStatus[] {
  if (ledger) return ownList(now);
  const st = storedBudgets(now);
  const fc = status('fc', st.fc.spec, now, { spent: 300, used: 0.6, counts: { ok: 1 } });
  fc.forecast = {
    bucket: '', spent: 300, remaining: 200, rate_per_day: 200 / 3, since: at(now, -3), runs_out_at: at(now, 3), runs_out_in_window: true,
  };
  return [
    status('fake-a-monthly', st['fake-a-monthly'].spec, now, { spent: 4.1, used: 0.82, counts: { alert: 1 } }),
    fc,
    status('metered-op', st['metered-op'].spec, now, { spent: 9, used: 9 / 7, counts: { over: 1 } }),
    status('new-one', st['new-one'].spec, now, { counting: true, spent: 12, used: 0.12, counts: { counting: 1 } }),
    status('tenant-cap', st['tenant-cap'].spec, now, { spent: 9.6, used: 1, counts: { exhausted: 2, alert: 1, ok: 2 } }),
    status('watch', st.watch.spec, now, { spent: 2_000_000, used: 1, counts: { exhausted: 1 } }),
  ];
}

// budgetObject is a stored budget as GET /admin/v1/objects/budget/{name} answers it.
export function budgetObject(name: string, spec: BudgetSpec, version: number): ApiObject {
  return {
    project: 'demo', kind: 'budget', name, version, spec: spec as unknown as ApiObject['spec'],
    updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
  };
}

const WEIGHTS = [0.3, 0.2, 0.12, 0.09, 0.07, 0.06, 0.05, 0.04, 0.03, 0.02, 0.01, 0.01];
const DEFAULT_SPEND: Record<string, number> = { usd: 64, tokens: 1_600_000, calls: 480 };

// previewOf replays spec over two invented windows: the current one spent `current` so far, the
// previous one a quarter more, spread over n buckets when the spec splits.
export function previewOf(spec: BudgetSpec, now: Date, current?: number, n = 12): BudgetPreview {
  const full = withDefaults(spec);
  const total = current ?? DEFAULT_SPEND[full.metric ?? 'usd'];
  const dims = full.split_by ?? [];
  const weights = dims.length ? WEIGHTS.slice(0, Math.max(1, Math.min(n, WEIGHTS.length))) : [1];
  const sum = weights.reduce((s, w) => s + w, 0);
  const windows = full.window === 'total' ? [0] : [0, 1];
  return {
    windows: windows.map((back) => {
      const w = windowOf(full, now, back);
      const from = w.start.getTime();
      const to = back === 0 ? now.getTime() : (w.end ?? now).getTime();
      const spent = back === 0 ? total : total * 1.25;
      return {
        start: w.start.toISOString(),
        ...(w.end ? { end: w.end.toISOString() } : {}),
        buckets: weights.map((wt, i): BudgetPreviewBucket => {
          const value = `${dims[0]?.[0] ?? 'x'}-${i + 1}`;
          const bucket = dims.map((d) => `${d}=${d[0]}-${i + 1}`).join(',');
          const limit = (dims.length === 1 ? full.bucket_limits?.[value] : undefined) ?? full.limit;
          const s = (spent * wt) / sum;
          const when = (share: number) => new Date(from + Math.min(1, (share * limit) / s) * (to - from)).toISOString();
          return {
            bucket,
            spent: s,
            limit,
            crossed: ticks(full).filter((f) => s >= f * limit).map((f) => ({ fraction: f, at: when(f) })),
            days: [],
            ...(s >= limit ? { exhausted_at: when(1) } : {}),
            calls_after_limit: s > limit ? Math.max(1, Math.round((s / limit - 1) * 40)) : 0,
          };
        }),
      };
    }),
  };
}

function invalid(message: string) {
  return { status: 400, body: { error: { code: 'invalid', message } } };
}

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;

// dayOf is the YYYY-MM-DD day t falls in, in timeZone.
function dayOf(t: number, timeZone: string): string {
  const parts = new Intl.DateTimeFormat('en-US', { timeZone, year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(new Date(t));
  const p = (type: string) => parts.find((x) => x.type === type)?.value ?? '';
  return `${p('year')}-${p('month')}-${p('day')}`;
}

// replayed is one bucket of a window as the preview answers it, from the rows it counted: what it spent, its spend
// at the end of each day, when it crossed each alert line and its limit, and how many calls came after that.
export function replayed(bucket: string, rows: { t: number; v: number }[], spec: BudgetSpec): BudgetPreviewBucket {
  const full = withDefaults(spec);
  const limit = bucketLimit(full, bucket);
  const zone = full.timezone || 'UTC';
  const iso = (t: number) => new Date(t).toISOString();
  const crossed: BudgetPreviewBucket['crossed'] = [];
  const days = new Map<string, number>();
  let [sum, after, day, dayEnds] = [0, 0, '', -Infinity];
  let exhausted: string | undefined;
  for (const { t, v } of rows) {
    const before = sum;
    sum += v;
    for (const f of ticks(full)) if (before < f * limit && sum >= f * limit) crossed.push({ fraction: f, at: iso(t) });
    if (before >= limit) after++;
    else if (sum >= limit) exhausted = iso(t);
    while (t >= dayEnds) {
      day = dayOf(Math.max(t, dayEnds), zone);
      dayEnds = dayEnd(day, zone);
    }
    days.set(day, Math.round(sum * 1e9) / 1e9);
  }
  return {
    bucket, spent: Math.round(sum * 1e9) / 1e9, limit, crossed, days: [...days].map(([d, spent]) => ({ day: d, spent })),
    ...(exhausted ? { exhausted_at: exhausted } : {}), calls_after_limit: after,
  };
}

// replay is the preview of spec over the demo's ledger, as the server replays a budget over the calls it has: the
// window now is in up to now, and the whole window before it, bucket by bucket.
export function replay(spec: BudgetSpec, now: Date): BudgetPreview {
  const full = withDefaults(spec);
  const t = now.getTime();
  return {
    windows: (full.window === 'total' ? [0] : [0, 1]).map((back) => {
      const w = windowOf(full, now, back);
      const c = counted(full, w.start.getTime(), Math.min(w.end?.getTime() ?? t, t), t);
      const names = full.split_by?.length ? [...c.buckets.keys()].sort() : [''];
      return {
        start: w.start.toISOString(), ...(w.end ? { end: w.end.toISOString() } : {}),
        buckets: names.map((bucket) => replayed(bucket, c.buckets.get(bucket) ?? [], full)),
      };
    }),
  };
}

// levelOf is the state a budget reads from the share of its limit it used, as the server's bucketLevel reads it.
export function levelOf(spec: BudgetSpec, used: number): BudgetLevel {
  if (used >= 1) return spec.hard || used === 1 ? 'exhausted' : 'over';
  return used >= Math.min(...ticks(spec)) ? 'alert' : 'ok';
}

// budgetFixtures answers the list, the objects, their writes, deletes and renames, and the preview from a fresh
// store, and registers that store for the change sets (the last call's store is the one a set writes into).
// A PUT answers as the server does: the note is optional (none stores an empty reason), a stale
// expected_version is 409, the same spec is no change, and a dry run writes nothing. With ledger the budgets are
// the demo's own and the preview replays the demo's ledger. They are read from the ledger at the first request,
// when every fixture has put its calls there, not when this is called.
export function budgetFixtures(now = new Date(), ledger = false): FixtureRoute[] {
  const objects = new Map(ledger ? [] : Object.entries(storedBudgets(now)));
  const list = ledger ? [] : budgetList(now);
  let read = !ledger;
  const load = () => {
    if (read) return;
    read = true;
    for (const [name, o] of Object.entries(storedBudgets(now, true))) objects.set(name, o);
    list.push(...budgetList(now, true));
  };
  let nextChange = 400;
  const nameOf = (m: RegExpMatchArray | null) => decodeURIComponent(m![1]);

  // keep stores a budget's new spec at version, or deletes it with null, and redraws its list row as the
  // server would: the same spend, its state read again against the new limit. The PUT, the delete and the
  // change sets write through it.
  const keep = (name: string, spec: BudgetSpec | null, version: number) => {
    const i = list.findIndex((b) => b.name === name);
    if (spec === null) {
      objects.delete(name);
      if (i >= 0) list.splice(i, 1);
      return;
    }
    objects.set(name, { version, spec: clone(spec) });
    const was = list[i];
    const full = withDefaults(spec);
    const w = windowOf(full, now);
    const spent = was?.spent ?? 0;
    const used = spent / spec.limit;
    const next: BudgetStatus = {
      name, spec: full, def_hash: `h-${name}-${version}`, window_start: w.start.toISOString(),
      ...(w.end ? { resets_at: w.end.toISOString() } : {}),
      state: was ? levelOf(full, used) : 'counting', spent, limit: spec.limit, used, bucket_counts: was ? was.bucket_counts : { counting: 1 },
      ...(was?.forecast ? { forecast: was.forecast } : {}),
    };
    if (i >= 0) list[i] = next;
    else list.push(next);
    list.sort((a, b) => (a.name < b.name ? -1 : 1));
  };

  registerSetKind('budget', {
    get: (name) => {
      load();
      const o = objects.get(name);
      return o && { version: o.version, spec: clone(o.spec) };
    },
    write: (name, spec, meta) => {
      load();
      const was = objects.get(name);
      const version = (was?.version ?? 0) + 1;
      const c: Change = {
        id: nextChange++, project: 'demo', kind: 'budget', name, version,
        before: (was ? clone(was.spec) : null) as Change['before'], after: (spec === null ? null : clone(spec)) as Change['after'],
        reason: meta.reason, actor: 'ana@example.com', actor_kind: 'user', created_at: new Date().toISOString(),
        ...(meta.changeSet ? { change_set: meta.changeSet } : {}),
        ...(meta.revertOf ? { revert_of: meta.revertOf } : {}),
      };
      keep(name, spec as BudgetSpec | null, version);
      return c;
    },
  });

  // rename answers a rename as the server does (internal/api/rename.go), its refusals in the same order: the budget
  // keeps its spend, a quota keeps its name, and "quota." starts only a quota's name. The list is in name order, so
  // the row moves. A bulk rename of budgets renames each one here (registerRenamer).
  function rename(req: ApiRequest, name: string) {
    load();
    const to = String((JSON.parse(req.body ?? '{}') as { to?: unknown }).to ?? '');
    if (!to) return invalid("to is required: the object's new name");
    if (!NAME.test(to)) return invalid(`budget name "${to}" must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`);
    if (to === name) return invalid(`budget ${name} is already named ${name}`);
    if (name.startsWith('quota.')) return invalid(`budget ${name} is a quota, named after its caller or tenant; it cannot be renamed`);
    if (to.startsWith('quota.')) return invalid('budget names that start with "quota." are kept for quotas; pick another name');
    const was = objects.get(name);
    if (!was) return { status: 404, body: { error: { code: 'not_found', message: `budget ${name} does not exist` } } };
    if (objects.has(to)) return { status: 409, body: { error: { code: 'conflict', message: `budget ${to} already exists` } } };
    const dry = req.query.get('dry_run') === 'true';
    const change: Change = {
      id: dry ? 0 : nextChange++, project: 'demo', kind: 'budget', name: to, version: was.version + 1,
      before: clone(was.spec) as unknown as Change['before'], after: clone(was.spec) as unknown as Change['after'], renamed_from: name,
      reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: new Date().toISOString(),
    };
    if (!dry) {
      const row = list.find((b) => b.name === name);
      objects.delete(name);
      objects.set(to, { version: was.version + 1, spec: was.spec });
      if (row) row.name = to;
      list.sort((a, b) => (a.name < b.name ? -1 : 1));
    }
    return { body: { change_set: null, changes: [change], warnings: [] } };
  }
  registerRenamer('budget', rename);

  // quotaRows are the quotas the keys screen's store holds, as the server lists them among the budgets: a quota is
  // a budget named quota.<field>.<name>. A test that installs no quota routes has none.
  const quotaRows = () => quotaBudgets().map((q) => status(q.name, q.spec, now, {
    spent: q.spent, used: q.share, counts: { [levelOf(withDefaults(q.spec), q.share)]: 1 },
  }));
  // quotaObject is a quota's budget object, read from the store the change sets write quotas to.
  const quotaObject = (name: string) => (name.startsWith('quota.') ? setKindObject('budget', name) as { version: number; spec: BudgetSpec } | undefined : undefined);
  // storedObject is the budget a PUT or a delete of name reads: a quota's from the quota store, which the list's quota
  // rows read too, any other from this one.
  const storedObject = (name: string) => (name.startsWith('quota.') ? quotaObject(name) : objects.get(name));
  // writeQuota writes a quota's budget through the change sets' budget kind, which keeps quotas in the quota store.
  const writeQuota = (name: string, spec: BudgetSpec | null, reason: string) => writeSetKind('', reason, [{ kind: 'budget', name, spec, reason }]).changes[0];

  const routes: FixtureRoute[] = [
    {
      method: 'GET', path: '/admin/v1/budgets',
      reply: () => ({ body: { budgets: [...clone(list), ...quotaRows()].sort((a, b) => (a.name < b.name ? -1 : 1)) } satisfies BudgetList }),
    },
    {
      // Every stored budget by name, the quotas among them as on the list: what the command palette reads to find one.
      method: 'GET', path: '/admin/v1/objects/budget',
      reply: () => ({
        body: [...objects.keys(), ...quotaBudgets().map((q) => q.name)].sort().flatMap((name) => {
          const o = storedObject(name);
          return o ? [budgetObject(name, clone(o.spec), o.version)] : [];
        }),
      }),
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/objects\/budget\/([^/]+)$/,
      reply: (_req, m) => {
        const o = objects.get(nameOf(m)) ?? quotaObject(nameOf(m));
        if (!o) return { status: 404, body: { error: { code: 'not_found', message: `budget ${nameOf(m)} not found` } } };
        return { body: budgetObject(nameOf(m), clone(o.spec), o.version) };
      },
    },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/budget\/([^/]+)$/,
      reply: (req: ApiRequest, m) => {
        const name = nameOf(m);
        const reason = req.headers['X-Bobr-Reason'] ?? '';
        const body = JSON.parse(req.body ?? '{}') as { spec?: BudgetSpec; expected_version?: number };
        const spec = body.spec;
        if (typeof spec !== 'object' || spec === null || Array.isArray(spec)) return invalid('spec must be an object');
        if (typeof spec.limit !== 'number' || spec.limit <= 0) return invalid(`budget ${name}: limit must be above 0`);
        const stored = storedObject(name);
        const version = stored?.version ?? 0;
        if (body.expected_version !== undefined && body.expected_version !== version) {
          return { status: 409, body: { error: { code: 'conflict', message: `budget ${name} is at version ${version}, not ${body.expected_version}` } } };
        }
        if (stored && JSON.stringify(stored.spec) === JSON.stringify(spec)) {
          return {
            body: {
              changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: budgetObject(name, stored.spec, version),
            } satisfies NoChange,
          };
        }
        // A budget named as a quota keeps a quota's shape, as the server refuses any other (internal/store/quota_shape.go).
        if (name.startsWith('quota.') && !quotaShaped(name, spec)) {
          return invalid(`budget ${name} is named as a quota, so it keeps a quota's shape: one caller or tenant, a limit in USD per day `
            + 'or month, at most one alert point, and at the limit it blocks, switches to a cheaper model or only alerts.'
            + (stored ? ' Change it with Set quota on Keys or Tenants (PUT /admin/v1/quotas), or delete it'
              : ' To bring it in, rename it to a name that does not start with "quota.", or give it a quota\'s shape'));
        }
        const dry = req.query.get('dry_run') === 'true';
        if (name.startsWith('quota.') && !dry) {
          return { body: { object: budgetObject(name, clone(spec), version + 1), change: writeQuota(name, spec, reason) } satisfies WriteResult };
        }
        const change: Change = {
          id: dry ? 0 : nextChange++, project: 'demo', kind: 'budget', name, version: version + 1,
          before: (stored ? clone(stored.spec) : null) as Change['before'], after: clone(spec) as unknown as Change['after'],
          reason, actor: 'ana@example.com', actor_kind: 'user', created_at: new Date().toISOString(),
        };
        if (!dry) keep(name, spec, version + 1);
        return { body: { object: budgetObject(name, clone(spec), version + 1), change } satisfies WriteResult };
      },
    },
    {
      // A delete answers as the server does: a stale expected_version is 409, and the budget leaves the objects and the list.
      method: 'DELETE',
      path: /^\/admin\/v1\/objects\/budget\/([^/]+)$/,
      reply: (req: ApiRequest, m) => {
        const name = nameOf(m);
        const stored = storedObject(name);
        if (!stored) return { status: 404, body: { error: { code: 'not_found', message: `budget ${name} not found` } } };
        const expected = req.query.get('expected_version');
        if (expected !== null && Number(expected) !== stored.version) {
          return { status: 409, body: { error: { code: 'conflict', message: `budget ${name} is at version ${stored.version}, not ${expected}` } } };
        }
        if (name.startsWith('quota.') && req.query.get('dry_run') !== 'true') {
          const change = writeQuota(name, null, req.headers['X-Bobr-Reason'] ?? '');
          return { body: { object: budgetObject(name, clone(stored.spec), stored.version + 1), change } satisfies WriteResult };
        }
        const change: Change = {
          id: nextChange++, project: 'demo', kind: 'budget', name, version: stored.version + 1,
          before: clone(stored.spec) as unknown as Change['before'], after: null as unknown as Change['after'],
          reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: new Date().toISOString(),
        };
        if (req.query.get('dry_run') !== 'true') keep(name, null, 0);
        return { body: { object: budgetObject(name, clone(stored.spec), stored.version + 1), change } satisfies WriteResult };
      },
    },
    {
      // A rename as the server answers it (rename).
      method: 'POST',
      path: /^\/admin\/v1\/objects\/budget\/([^/]+)\/rename$/,
      reply: (req, m) => rename(req, nameOf(m)),
    },
    {
      // The preview replays the posted spec; a budget with the same scope lends its spend so far.
      method: 'POST',
      path: '/admin/v1/budget-preview',
      reply: (req) => {
        const spec = JSON.parse(req.body ?? '{}') as BudgetSpec;
        if (typeof spec.limit !== 'number' || spec.limit <= 0) return invalid('limit must be above 0');
        if (ledger) return { body: replay(spec, now) };
        const same = list.find((b) => scopeWords(b.spec) === scopeWords(spec));
        return { body: previewOf(spec, now, same?.spent, same ? bucketTotal(same.bucket_counts) : undefined) };
      },
    },
  ];
  return routes.map((r) => ({
    ...r,
    reply: (req, m) => {
      load();
      return r.reply(req, m);
    },
  }));
}

// channelSettings answers the settings list, for tests, with the project's notification channels: the demo
// budgets alert on ops-hook, which the observability fixtures set up in the demo. It is not in the demo's
// fixtures, where the observability screen's settings answer.
export function channelSettings(channels: string[] = ['ops-hook']): FixtureRoute {
  const spec = { observability: { channels: Object.fromEntries(channels.map((c) => [c, { type: 'webhook', url: `https://hooks.example.com/${c}` }])) } };
  const project: ApiObject = {
    project: 'demo', kind: 'settings', name: 'project', version: 1, spec: spec as unknown as ApiObject['spec'],
    updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
  };
  return { method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ body: [project] }) };
}

// The demo's budgets, at the time its ledger starts from.
export const fixtures: FixtureRoute[] = budgetFixtures(new Date(BORN), true);
