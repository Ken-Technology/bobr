// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented answers for one budget's detail, for `pnpm demo` and the tests: the status with its pages
// of buckets, the explain, the alerts, and the preview's daily burn. They build on the budgets the
// list's fixtures define (src/screens/budgets/fixtures.ts), with the same names and numbers; times
// are relative to now. Only fixtures mode and the tests import this file.
import type { FixtureRoute } from '../../fixtures/transport';
import { type BudgetLevel, type BudgetPreviewBucket, type BudgetSpec, type BudgetStatus, scopeWords, ticks } from '../budgets/budgets';
import { budgetFixtures, budgetList, fixtures as listFixtures, windowOf, withDefaults } from '../budgets/fixtures';
import { type BudgetAlert, type BudgetAlertList, type BudgetBucket, type BudgetExplain, type BudgetPreview, DAY, dayEnd } from './budget';

// PAGE is the fixtures' page of buckets: the server's default is 100, three shows the paging.
const PAGE = 3;

// reach is, per bucket, the share of the time so far by which it had spent what it has now; it stays
// flat after that, as a spent bucket of a hard budget does. Absent is 1: it is still spending.
export interface Detail { status: BudgetStatus; buckets: BudgetBucket[]; explain: BudgetExplain; reach?: Record<string, number> }

const iso = (t: number) => new Date(t).toISOString();
const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;

// spendAt is a bucket's invented cumulative spend at t: from 0 at the window's start to spent at
// the reach share of the time so far, a little faster toward its end, then flat. timeOf is its
// inverse, when the bucket reached v.
function spendAt(spent: number, start: number, now: number, t: number, reach = 1): number {
  const end = start + (now - start) * reach;
  const f = end > start ? Math.min(1, Math.max(0, (t - start) / (end - start))) : 1;
  return spent * f ** 1.3;
}
function timeOf(spent: number, start: number, now: number, v: number, reach = 1): number {
  const end = start + (now - start) * reach;
  return spent > 0 ? start + (end - start) * Math.min(1, v / spent) ** (1 / 1.3) : end;
}

// dayOf is the YYYY-MM-DD day t falls in, in timeZone.
function dayOf(t: number, timeZone: string): string {
  const parts = new Intl.DateTimeFormat('en-US', { timeZone, year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(new Date(t));
  const p = (type: string) => parts.find((x) => x.type === type)?.value ?? '';
  return `${p('year')}-${p('month')}-${p('day')}`;
}

const round = (metric: BudgetSpec['metric'], v: number) => (metric === 'usd' ? Math.round(v * 1e6) / 1e6 : Math.round(v));

// burnDays is a bucket's spend at the end of each day of the window so far; today's entry holds
// what it spent until now.
export function burnDays(spent: number, spec: BudgetSpec, start: number, now: number, reach = 1): { day: string; spent: number }[] {
  const tz = spec.timezone || 'UTC';
  const out: { day: string; spent: number }[] = [];
  for (let t = start; out.length < 400;) {
    const day = dayOf(t, tz);
    const end = dayEnd(day, tz);
    out.push({ day, spent: round(spec.metric, spendAt(spent, start, now, Math.min(end, now), reach)) });
    if (end >= now) break;
    t = end;
  }
  return out.filter((d) => d.spent > 0);
}

function bucketRow(bucket: string, spent: number, limit: number, state: BudgetLevel): BudgetBucket {
  return { bucket, spent, limit, used: spent / limit, remaining: Math.max(0, limit - spent), state };
}

// forecastIn is a forecast that runs out in `days`, or halfway to the reset when that comes first.
function forecastIn(status: BudgetStatus, row: BudgetBucket, days: number, now: number) {
  const left = status.resets_at ? (Date.parse(status.resets_at) - now) / 2 : Infinity;
  const runs = Math.min(days * DAY, left);
  const remaining = Math.max(0, row.limit - row.spent);
  return {
    bucket: row.bucket, spent: row.spent, remaining, rate_per_day: remaining / (runs / DAY),
    since: iso(Math.max(Date.parse(status.window_start), now - 7 * DAY)), runs_out_at: iso(now + runs), runs_out_in_window: true,
  };
}

const FIELDS = ['vendor', 'model', 'group', 'operation', 'tenant', 'payer'] as const;
const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];

// explainOf says what the budget counts in words and in SQL over the ledger, as the server does.
function explainOf(status: BudgetStatus, counter: number, ledger: number): BudgetExplain {
  const s = status.spec;
  const start = new Date(status.window_start);
  const words = [s.metric === 'tokens' ? 'tokens' : s.metric === 'calls' ? 'calls sent to a vendor' : 'dollars', 'of trusted attempts'];
  const where = ["project = 'demo'", 'trusted'];
  for (const f of FIELDS) {
    const v = s.match?.[f];
    if (v?.length) {
      words.push(`with ${f} ${v.join(' or ')}`);
      where.push(`${f} IN (${v.map((x) => `'${x}'`).join(', ')})`);
    }
    const x = s.exclude?.[f];
    if (x?.length) {
      words.push(`except ${f} ${x.join(' or ')}`);
      where.push(`${f} NOT IN (${x.map((y) => `'${y}'`).join(', ')})`);
    }
  }
  const split = s.split_by ?? [];
  const date = `${start.getUTCDate()} ${MONTHS[start.getUTCMonth()]} ${start.getUTCFullYear()}`;
  const w = s.window === 'total' ? `since ${date}` : s.window === 'week' ? `week from ${date}` : s.window === 'day' ? `day of ${date}` : `month of ${MONTHS[start.getUTCMonth()]} ${start.getUTCFullYear()}`;
  where.push(`started_at >= '${status.window_start}'`);
  if (status.resets_at) where.push(`started_at < '${status.resets_at}'`);
  const sum = s.metric === 'tokens' ? 'sum(input_tokens + output_tokens)' : s.metric === 'calls' ? 'count(*) FILTER (WHERE sent)' : 'sum(cost_usd)';
  const cols = split.length ? `${split.join(', ')}, ` : '';
  const sql = `SELECT ${cols}coalesce(${sum}, 0) AS spent\nFROM calls\nWHERE ${where.join('\n  AND ')}${split.length ? `\nGROUP BY ${split.join(', ')}` : ''}`;
  return {
    name: status.name, sentence: `${words.join(' ')}${split.length ? `, split by ${split.join(' and ')}` : ''}, ${w}, ${s.timezone || 'UTC'}`,
    sql, window_start: status.window_start, counter, ledger, drift: Math.round((counter - ledger) * 1e6) / 1e6,
  };
}

// budgetDetails is every budget's detail by name, from the list's rows.
export function budgetDetails(now = new Date()): Map<string, Detail> {
  const t = now.getTime();
  const out = new Map<string, Detail>();
  for (const row of budgetList(now)) {
    const status = clone(row);
    let buckets = [bucketRow('', status.spent, status.limit, status.state)];
    let drift = 0;
    let reach: Record<string, number> | undefined;
    switch (status.name) {
      case 'fake-a-monthly':
        status.forecast = forecastIn(status, buckets[0], 4, t);
        status.untrusted_spent = 0.2;
        break;
      case 'tenant-cap': {
        status.spec = { ...status.spec, switch_to: 'tiny-1' };
        buckets = [
          bucketRow('tenant=t-new', 3, 3, 'exhausted'),
          bucketRow('tenant=t-sw', 3, 3, 'exhausted'),
          bucketRow('tenant=t-big', 2.4, 3, 'alert'),
          bucketRow('tenant=t-a', 0.9, 3, 'ok'),
          bucketRow('tenant=t-b', 0.3, 3, 'ok'),
        ];
        buckets[2].forecast = forecastIn(status, buckets[2], 2, t);
        status.forecast = buckets[2].forecast;
        status.spent = buckets.reduce((s, b) => s + b.spent, 0);
        status.used = 1;
        status.bucket_counts = { exhausted: 2, alert: 1, ok: 2 };
        status.bounds = { in_flight: 4, overshoot_estimate: 0.12, early_refusal_max: 0.3 };
        status.untrusted_spent = 0;
        reach = { 'tenant=t-new': 0.6, 'tenant=t-sw': 0.8 };
        break;
      }
      case 'watch':
        status.untrusted_spent = 120_000;
        reach = { '': 0.9 };
        break;
      case 'fc':
        drift = 0.5;
        break;
    }
    out.set(status.name, { status, buckets, explain: explainOf(status, status.spent + drift, status.spent), reach });
  }
  return out;
}

// budgetAlerts are the invented alerts, newest first.
export function budgetAlerts(now = new Date(), details = budgetDetails(now)): BudgetAlert[] {
  const t = now.getTime();
  const list: Omit<BudgetAlert, 'id' | 'project' | 'def_hash' | 'window_start'>[] = [];
  const add = (budget: string, a: Partial<BudgetAlert> & Pick<BudgetAlert, 'kind' | 'fired_at'>, bucket = '') => {
    const d = details.get(budget)!;
    const row = d.buckets.find((b) => b.bucket === bucket) ?? d.buckets[0];
    list.push({ budget, bucket, fraction: 0, spent: row.spent, limit: row.limit, metric: d.status.spec.metric, mode: d.status.spec.mode, ...a });
  };
  // when is the time a bucket of the budget reached v, by the same curve as the preview's burn.
  const when = (budget: string, v: number, bucket = '') => {
    const d = details.get(budget)!;
    const row = d.buckets.find((b) => b.bucket === bucket)!;
    return iso(timeOf(row.spent, Date.parse(d.status.window_start), t, v, d.reach?.[bucket]));
  };
  const fa = when('fake-a-monthly', 4);
  add('fake-a-monthly', { kind: 'threshold', fraction: 0.8, spent: 4, fired_at: fa, delivered_at: iso(Date.parse(fa) + 3000) });
  add('watch', { kind: 'exhausted', fired_at: when('watch', 2_000_000), delivery_error: 'channel hook does not exist' });
  const blocked = when('tenant-cap', 3, 'tenant=t-new');
  add('tenant-cap', { kind: 'exhausted', fired_at: blocked, delivered_at: iso(Date.parse(blocked) + 2000) }, 'tenant=t-new');
  add('tenant-cap', { kind: 'blocked', fired_at: iso((Date.parse(blocked) + t) / 2), delivered_at: iso((Date.parse(blocked) + t) / 2 + 2000) }, 'tenant=t-new');
  const sw = when('tenant-cap', 3, 'tenant=t-sw');
  add('tenant-cap', { kind: 'switched', model: 'tiny-1', fired_at: iso(Date.parse(sw) + 1000), delivered_at: iso(Date.parse(sw) + 3000) }, 'tenant=t-sw');
  // fc has used 60% and crossed neither of its 70% and 90% lines: its one alert is the forecast.
  const fc = details.get('fc')!.status;
  add('fc', { kind: 'forecast', runs_out_at: fc.forecast?.runs_out_at, fired_at: iso(Math.max(Date.parse(fc.window_start), t - 3 * 3_600_000)) });
  return list
    .sort((a, b) => Date.parse(a.fired_at) - Date.parse(b.fired_at))
    .map((a, i) => ({ id: 101 + i, project: 'demo', def_hash: `h-${a.budget}`, window_start: details.get(a.budget)!.status.window_start, ...a }))
    .reverse();
}

const notFound = (message: string) => ({ status: 404, body: { error: { code: 'not_found', message } } });
const invalid = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });

// previewBucket is a bucket of the current window as the preview answers it for spec: its days,
// and when it crossed each alert_at and its limit.
function previewBucket(b: BudgetBucket, spec: BudgetSpec, start: number, now: number, reach = 1): BudgetPreviewBucket {
  const value = b.bucket.slice(b.bucket.indexOf('=') + 1);
  const limit = (spec.split_by?.length === 1 ? spec.bucket_limits?.[value] : undefined) ?? spec.limit;
  const at = (v: number) => iso(timeOf(b.spent, start, now, v, reach));
  return {
    bucket: b.bucket,
    spent: b.spent,
    limit,
    crossed: ticks(spec).filter((f) => b.spent >= f * limit).map((f) => ({ fraction: f, at: at(f * limit) })),
    days: burnDays(b.spent, spec, start, now, reach),
    ...(b.spent >= limit ? { exhausted_at: at(limit) } : {}),
    calls_after_limit: b.spent > limit ? 3 : 0,
  };
}

// budgetDetailFixtures answers one budget, its explain, the alerts and the preview. list holds the
// list's fixtures: the preview starts from their answer and fills in the current window's burn,
// and a budget made in the demo after start-up gets a plain detail from their list.
export function budgetDetailFixtures(now = new Date(), list: FixtureRoute[] = budgetFixtures(now)): FixtureRoute[] {
  const t = now.getTime();
  const details = budgetDetails(now);
  const alerts = budgetAlerts(now, details);
  const nameOf = (m: RegExpMatchArray | null) => decodeURIComponent(m![1]);
  const listRoute = list.find((r) => r.method === 'GET' && r.path === '/admin/v1/budgets');
  const previewRoute = list.find((r) => r.method === 'POST' && r.path === '/admin/v1/budget-preview');

  // detail finds a budget: one of ours, else a row the list answers now.
  const detail = async (name: string, req: Parameters<FixtureRoute['reply']>[0]): Promise<Detail | undefined> => {
    const d = details.get(name);
    if (d || !listRoute) return d;
    const rows = ((await listRoute.reply(req, null)).body as { budgets?: BudgetStatus[] } | undefined)?.budgets ?? [];
    const row = rows.find((b) => b.name === name);
    return row && { status: row, buckets: [bucketRow('', row.spent, row.limit, row.state)], explain: explainOf(row, row.spent, row.spent) };
  };

  return [
    {
      method: 'GET',
      path: /^\/admin\/v1\/budgets\/([^/]+)$/,
      reply: async (req, m) => {
        const d = await detail(nameOf(m), req);
        if (!d) return notFound(`budget ${nameOf(m)} does not exist`);
        const status = clone(d.status);
        const bucket = req.query.get('bucket');
        if (bucket !== null) {
          // One bucket: a bucket with no row in the window answers 0 spent and ok.
          const row = clone(d.buckets.find((b) => b.bucket === bucket) ?? bucketRow(bucket, 0, status.limit, 'ok'));
          delete status.forecast;
          delete status.next_cursor;
          return {
            body: { ...status, state: row.state, spent: row.spent, limit: row.limit, used: row.used, buckets: [row], ...(row.forecast ? { forecast: row.forecast } : {}) },
          };
        }
        const cursor = req.query.get('cursor');
        const from = cursor === null ? 0 : Number(cursor.replace(/^after-/, ''));
        if (cursor !== null && (!/^after-\d+$/.test(cursor) || from > d.buckets.length)) return invalid('cursor is not one this budget gave');
        const size = Number(req.query.get('limit')) || PAGE;
        const page = clone(d.buckets.slice(from, from + size));
        return { body: { ...status, buckets: page, ...(from + size < d.buckets.length ? { next_cursor: `after-${from + size}` } : {}) } };
      },
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/budgets\/([^/]+)\/explain$/,
      reply: async (req, m) => {
        const d = await detail(nameOf(m), req);
        return d ? { body: clone(d.explain) } : notFound(`budget ${nameOf(m)} does not exist`);
      },
    },
    {
      method: 'GET',
      path: '/admin/v1/budget-alerts',
      reply: (req) => {
        const budget = req.query.get('budget');
        const kind = req.query.get('kind');
        const shown = alerts.filter((a) => (budget === null || a.budget === budget) && (kind === null || a.kind === kind));
        return { body: { alerts: clone(shown), next_before: 0 } satisfies BudgetAlertList };
      },
    },
    {
      // The list's preview, with the current window's buckets, their days and crossing times filled
      // in for a budget of ours with the same scope.
      method: 'POST',
      path: '/admin/v1/budget-preview',
      reply: async (req, m) => {
        if (!previewRoute) return notFound('POST /admin/v1/budget-preview is not built yet');
        const out = await previewRoute.reply(req, m);
        if ((out.status ?? 200) >= 300) return out;
        const spec = withDefaults(JSON.parse(req.body ?? '{}') as BudgetSpec);
        const d = [...details.values()].find((x) => scopeWords(x.status.spec) === scopeWords(spec));
        const preview = out.body as BudgetPreview;
        if (!d || !preview.windows.length) return out;
        const start = windowOf(spec, now).start.getTime();
        preview.windows[0] = { ...preview.windows[0], buckets: d.buckets.map((b) => previewBucket(b, spec, start, t, d.reach?.[b.bucket])) };
        return { body: preview };
      },
    },
  ];
}

export const fixtures: FixtureRoute[] = budgetDetailFixtures(new Date(), listFixtures);
