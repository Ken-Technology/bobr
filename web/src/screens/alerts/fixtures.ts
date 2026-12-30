// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented alerts for `pnpm demo`: five alerts, the alert objects behind them, and the chart each
// one's panel asks for. Each alert's series is invented minute by minute over the last week, and a
// copy of the evaluator's state machine (internal/alerts/state.go) runs over it once a minute, so its
// states, its events and its chart come from the same numbers. A chart query of an alert is answered
// here; any other query goes to the analytics screen's fixture. Under `?fixture=empty` every query goes to the
// analytics fixture, which answers no rows. A PUT of an object checks
// expected_version, bumps the version and changes what the list answers; a change set and a rename write
// the same alerts. Only fixtures mode and tests load this file.
import type { ApiRequest } from '../../api/client';
import type { Change } from '../../api/types';
import { registerSetKind } from '../../fixtures/changeSets';
import { emptyDemo } from '../../fixtures/empty';
import { registerRenamer } from '../../fixtures/renames';
import type { FixtureRoute } from '../../fixtures/transport';
import { NAME } from '../../lib/objects';
import { fixtures as analytics, parseWhere } from '../analytics/fixtures';
import { type AlertEvent, type AlertSpec, type AlertState, type AlertStatus, iso, type QueryResult, type QuerySpec, unitOf } from './alerts';

interface Stored extends AlertStatus { updated_at: string; updated_by: string }

const NOW = Date.now();
const MIN = 60_000;
const HOUR = 60 * MIN;
const WEEK = 7 * 24 * 60; // the minutes the evaluator has run over
const ON = -Infinity; // the end of an incident still on
const at = (min: number) => new Date(NOW - min * MIN).toISOString();

// Track is one series of an alert, minute by minute: its calls and its level, the measure's value in
// that minute (for a measure that adds up, its amount), which is base but for the incidents, each
// [from, to, level] in minutes ago. stopped is when its calls ended, minutes ago.
interface Track { series: string; calls: number; base: number; incidents: [number, number, number][]; stopped?: number }

// Def is an alert with its tracks. changed is when its object was last written, minutes ago: that
// write muted it when muted_until is set, and disabled it when disabled is.
interface Def { name: string; version: number; changed: number; spec: AlertSpec; tracks: Track[] }

const DEFS: Def[] = [
  {
    name: 'support-errors', version: 6, changed: 3 * 24 * 60,
    spec: {
      measure: 'error_rate', where: 'operation:support.reply', by: 'vendor', window: '5m', condition: { op: '>', value: 0.2 }, min_calls: 20,
      for: '2m', repeat: '4h', notify: ['ops-hook'], severity: 'critical', muted_until: null, mute_reason: '', disabled: false,
    },
    tracks: [
      { series: 'fake-a', calls: 28, base: 0.015, incidents: [[9500, 9440, 0.4], [5800, 5730, 0.45], [2890, 2830, 0.38], [700, 600, 0.42], [75, ON, 0.36]] },
      { series: 'fake-b', calls: 19, base: 0.012, incidents: [[7200, 7150, 0.31], [4300, 4240, 0.29], [2165, 2110, 0.33], [1020, 920, 0.3]] },
    ],
  },
  {
    name: 'shop-latency', version: 3, changed: 3 * 24 * 60,
    spec: { measure: 'latency_p95_ms', where: 'operation:shop.*', window: '10m', condition: { op: '>', value: 4000 }, for: '5m', notify: ['ops-hook'], severity: 'warning' },
    tracks: [{ series: '', calls: 21, base: 2100, incidents: [[1500, 1410, 6000], [7, ON, 6200]] }],
  },
  {
    name: 'nightly-traffic', version: 2, changed: 3 * 24 * 60,
    spec: { measure: 'calls', where: 'operation:batch.nightly', window: '1h', condition: { op: '<', value: 1 }, min_calls: 0, notify: ['ops-hook', 'team-slack'] },
    tracks: [{ series: '', calls: 0.7, base: 0.7, incidents: [[960, 860, 0], [860, 857, 3]] }],
  },
  {
    name: 'cost-spike', version: 5, changed: 10,
    spec: {
      measure: 'cost_usd', where: 'operation:batch.*', window: '1h', compare: 'previous', condition: { op: '>', value: 50 }, for: '10m', repeat: '1h',
      notify: ['team-slack'], muted_until: new Date(NOW + 230 * MIN).toISOString(), mute_reason: 'The monthly backfill is running',
    },
    tracks: [{ series: '', calls: 8, base: 0.5, incidents: [[62, ON, 0.9]] }],
  },
  {
    name: 'old-check', version: 9, changed: 4000,
    spec: { measure: 'errors', where: 'operation:legacy.*', window: '15m', condition: { op: '>=', value: 10 }, notify: ['ops-hook'], disabled: true },
    tracks: [{ series: '', calls: 3, base: 0.1, incidents: [[9000, 8999, 12]], stopped: 4200 }],
  },
];

// DOWN is when a channel failed every try, [from, to] minutes ago, and what it answered then.
const DOWN: Record<string, [number, number, string]> = { 'ops-hook': [2170, 2140, 'channel ops-hook: answered HTTP 502 after 3 tries'] };
const answer = (channel: string, t: number) => {
  const d = DOWN[channel];
  return d && t <= d[0] && t >= d[1] ? d[2] : 'ok';
};

const adds = (spec: AlertSpec) => ['count', 'usd'].includes(unitOf(spec.measure));
// minutes reads a duration of the specs here, "5m" or "1h", in minutes; none is 0.
function minutes(d?: string): number {
  const m = /^(\d+)([mh])$/.exec(d ?? '');
  return m ? Number(m[1]) * (m[2] === 'h' ? 60 : 1) : 0;
}

// minute is one track's calls and amount t minutes ago: the level times the calls for a rate or a
// latency, the level itself for a measure that adds up. A slow wave keeps the lines from being flat.
function minute(spec: AlertSpec, k: Track, seed: number, t: number): [number, number] {
  if (k.stopped !== undefined && t < k.stopped) return [0, 0];
  const hit = k.incidents.find(([from, to]) => t <= from && t > to);
  const level = (hit ? hit[2] : k.base) * (1 + (hit ? 0.04 : 0.12) * Math.sin(t / 23 + seed));
  const calls = spec.measure === 'calls' ? level : k.calls * (1 + 0.1 * Math.sin(t / 31 + seed));
  return [calls, adds(spec) ? level : level * calls];
}

// reading is a sum of calls and amount as the query answers it: the value null without calls for a
// rate, a count whole and money in cents.
function reading(spec: AlertSpec, calls: number, amount: number): { value: number | null; calls: number } {
  const unit = unitOf(spec.measure);
  if (!adds(spec)) return { value: calls ? amount / calls : null, calls: Math.round(calls) };
  return { value: unit === 'count' ? Math.round(amount) : Math.round(amount * 100) / 100, calls: Math.round(calls) };
}

// run is what the evaluator stored for one alert after a pass a minute over the last week: each
// series' state and every state change, oldest first.
function run(d: Def): { states: AlertState[]; events: Omit<AlertEvent, 'id'>[] } {
  const { spec } = d;
  const w = minutes(spec.window);
  const span = WEEK + 2 * w + 1;
  // pre[i].c[t] and pre[i].a[t] are track i's calls and amount over the t minutes before now, so a window is a difference.
  const pre = d.tracks.map((k, i) => {
    const c = [0];
    const a = [0];
    for (let t = 0; t < span; t++) {
      const [calls, amount] = minute(spec, k, i, t);
      c.push(c[t] + calls);
      a.push(a[t] + amount);
    }
    return { c, a };
  });
  const window = (i: number, t: number) => reading(spec, pre[i].c[t + w] - pre[i].c[t], pre[i].a[t + w] - pre[i].a[t]);
  const minCalls = spec.min_calls ?? 20;
  const holdFor = minutes(spec.for);
  const repeat = minutes(spec.repeat);
  const states = new Map<string, { state: AlertState['state']; since: number; value: number; calls: number; notified?: number }>();
  const events: Omit<AlertEvent, 'id'>[] = [];
  for (let t = WEEK; t >= 0; t--) {
    if (spec.disabled && t <= d.changed) break;
    const muted = !!spec.muted_until && t <= d.changed;
    d.tracks.forEach((k, i) => {
      // The reading, a percent change with compare (none against 0), and no decision under min_calls.
      const r = window(i, t);
      let value = r.value;
      if (spec.compare && value !== null) {
        const p = window(i, t + w).value;
        value = p ? ((value - p) / p) * 100 : null;
      }
      if (value === null || r.calls < minCalls) return;
      const prev = states.get(k.series) ?? { state: 'ok' as const, since: t, value, calls: r.calls };
      const c = spec.condition;
      const holds = { '>': value > c.value, '>=': value >= c.value, '<': value < c.value, '<=': value <= c.value }[c.op];
      let to = prev.state;
      let event = '';
      let notify = false;
      if (prev.state === 'ok' && holds) [to, event, notify] = holdFor ? ['pending', 'pending', false] : ['firing', 'firing', true];
      else if (prev.state === 'pending' && holds && prev.since - t >= holdFor) [to, event, notify] = ['firing', 'firing', true];
      else if (prev.state === 'pending' && !holds) [to, event] = ['ok', 'ok'];
      else if (prev.state === 'firing' && holds) notify = repeat > 0 && (prev.notified === undefined || prev.notified - t >= repeat);
      else if (prev.state === 'firing' && !holds) [to, event, notify] = ['ok', 'resolved', true];
      const channels: Record<string, string> = {};
      if (notify) for (const ch of spec.notify ?? []) channels[ch] = muted ? 'muted' : answer(ch, t);
      if (event) events.push({ project: 'demo', alert: d.name, series: k.series, from: prev.state, to: event, value, threshold: c.value, at: at(t), channels });
      states.set(k.series, { state: to, since: to === prev.state ? prev.since : t, value, calls: r.calls, notified: notify && !muted ? t : prev.notified });
    });
  }
  return {
    states: [...states].map(([series, s]) => ({
      project: 'demo', alert: d.name, series, state: s.state, since: at(s.since), value: s.value, calls: s.calls,
      ...(s.notified === undefined ? {} : { last_notified_at: at(s.notified) }),
    })),
    events,
  };
}

// chart answers an alert's chart query from its tracks: one row per series and hour of [since, until), with the
// hour's calls beside the measure when the query asks for them.
function chart(d: Def, q: QuerySpec): QueryResult {
  const { spec } = d;
  const counted = (q.measures?.length ?? 0) > 1;
  const since = Date.parse(q.since!);
  const until = Date.parse(q.until!);
  const rows: QueryResult['rows'] = [];
  let all: [number, number] = [0, 0];
  d.tracks.forEach((k, i) => {
    for (let b = Math.floor(since / HOUR) * HOUR; b < until; b += HOUR) {
      let calls = 0;
      let amount = 0;
      for (let ts = Math.max(b, since); ts < Math.min(b + HOUR, until); ts += MIN) {
        const [c, a] = minute(spec, k, i, Math.round((NOW - ts) / MIN));
        calls += c;
        amount += a;
      }
      all = [all[0] + calls, all[1] + amount];
      const { value, calls: n } = reading(spec, calls, amount);
      if (calls) rows.push({ keys: [...(spec.by ? [k.series] : []), iso(b)], values: counted ? [value, n] : [value] });
    }
  });
  const filters = parseWhere(spec.where ?? '');
  return {
    columns: [
      ...(spec.by ? [{ name: spec.by, kind: 'key' as const }] : []),
      { name: 'hour', kind: 'time' },
      { name: spec.measure, kind: 'measure', unit: unitOf(spec.measure), additive: adds(spec) },
      ...(counted ? [{ name: 'calls', kind: 'measure' as const, unit: 'count' as const, additive: true }] : []),
    ],
    rows,
    totals: { keys: [], values: counted ? [reading(spec, ...all).value, Math.round(all[0])] : [reading(spec, ...all).value] },
    filters: typeof filters === 'string' ? [] : filters,
    source: 'raw',
    approximate: false,
  };
}

const RUNS = new Map(DEFS.map((d) => [d.name, run(d)]));
const ALERTS: Stored[] = DEFS.map((d) => ({
  name: d.name, version: d.version, spec: d.spec, states: RUNS.get(d.name)!.states, updated_at: at(d.changed), updated_by: 'ana@example.com',
}));

// firingAlerts is each series that fires now, of an alert that is neither off nor muted: what the server's inbox
// raises an alert item for (internal/inbox/ops_kinds.go).
export function firingAlerts(): { alert: string; spec: AlertSpec; series: string; since: string; value: number }[] {
  const live = ALERTS.filter((a) => !a.spec.disabled && !(a.spec.muted_until && Date.parse(a.spec.muted_until) > Date.now()));
  return live.flatMap((a) => a.states.filter((st) => st.state === 'firing')
    .map((st) => ({ alert: a.name, spec: a.spec, series: st.series, since: st.since, value: st.value })));
}

// EVENTS holds each alert's events newest first; ids grow with time across alerts.
const EVENTS = new Map<string, AlertEvent[]>();
[...RUNS.values()]
  .flatMap((r) => r.events)
  .sort((a, b) => Date.parse(a.at) - Date.parse(b.at))
  .forEach((e, i) => EVENTS.set(e.alert, [{ id: 1000 + i, ...e }, ...(EVENTS.get(e.alert) ?? [])]));

// chartOf is the alert whose chart q asks for: its measure, alone or with the calls beside it, its filter and by, by hour.
function chartOf(q: QuerySpec): Def | undefined {
  const [, count = 'calls', ...more] = q.measures ?? [];
  if (q.interval !== 'hour' || q.saved || q.compare || !q.measures?.length || count !== 'calls' || more.length || !q.since || !q.until) return undefined;
  const a = ALERTS.find((x) => x.spec.measure === q.measures![0] && (x.spec.where ?? '') === (q.where ?? '') &&
    JSON.stringify(x.spec.by ? [x.spec.by] : []) === JSON.stringify(q.by ?? []));
  return a && DEFS.find((d) => d.name === a.name);
}
const query = analytics.find((r) => r.method === 'POST' && r.path === '/admin/v1/query')!;

let nextChange = 5000;
const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
const notFound = (name: string) => ({ status: 404, body: { error: { code: 'not_found', message: `alert ${name} does not exist` } } });
const invalid = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });
const find = (m: RegExpMatchArray | null) => ALERTS.find((a) => a.name === decodeURIComponent(m![1]));
const objectOf = (a: Stored) => ({ project: 'demo', kind: 'alert', name: a.name, version: a.version, spec: clone(a.spec), updated_at: a.updated_at, updated_by: a.updated_by });

// The demo's change sets write alerts here, so a bulk edit shows in the list and the panel. A new name
// is a new alert with no states yet; null deletes.
registerSetKind('alert', {
  get: (name) => {
    const a = ALERTS.find((x) => x.name === name);
    return a && { version: a.version, spec: clone(a.spec) };
  },
  write: (name, spec, meta) => {
    const i = ALERTS.findIndex((x) => x.name === name);
    const was = i >= 0 ? ALERTS[i] : undefined;
    const now = new Date().toISOString();
    const version = (was?.version ?? 0) + 1;
    if (spec === null) ALERTS.splice(i, 1);
    else if (was) ALERTS[i] = { ...was, version, spec: clone(spec as AlertSpec), updated_at: now, updated_by: 'ana@example.com' };
    else ALERTS.push({ name, version, spec: clone(spec as AlertSpec), states: [], updated_at: now, updated_by: 'ana@example.com' });
    return {
      id: nextChange++, project: 'demo', kind: 'alert', name, version,
      before: (was ? clone(was.spec) : null) as Change['before'], after: (spec === null ? null : clone(spec)) as Change['after'],
      reason: meta.reason, actor: 'ana@example.com', actor_kind: 'user', created_at: now,
      ...(meta.changeSet ? { change_set: meta.changeSet } : {}),
      ...(meta.revertOf ? { revert_of: meta.revertOf } : {}),
    };
  },
});

// renameAlert answers a rename as the server does (internal/api/rename.go): the alert keeps its spec, its states and
// its events, and nothing else names an alert, so it is one change and no change set. A bulk rename of alerts renames
// each one here (registerRenamer).
function renameAlert(req: ApiRequest, name: string) {
  const a = ALERTS.find((x) => x.name === name);
  const to = String((JSON.parse(req.body ?? '{}') as { to?: unknown }).to ?? '');
  if (!to) return invalid("to is required: the object's new name");
  if (!NAME.test(to)) return invalid(`alert name "${to}" must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`);
  if (a && to === a.name) return invalid(`alert ${a.name} is already named ${a.name}`);
  if (!a) return notFound(name);
  if (ALERTS.some((x) => x.name === to)) return { status: 409, body: { error: { code: 'conflict', message: `alert ${to} already exists` } } };
  const dry = req.query.get('dry_run') === 'true';
  const now = new Date().toISOString();
  const next: Stored = {
    ...a, name: to, version: a.version + 1, states: a.states?.map((s) => ({ ...s, alert: to })) ?? a.states, updated_at: now, updated_by: 'ana@example.com',
  };
  const change: Change = {
    id: dry ? 0 : nextChange++, project: 'demo', kind: 'alert', name: to, version: next.version, renamed_from: a.name,
    before: clone(a.spec) as unknown as Change['before'], after: clone(a.spec) as unknown as Change['after'],
    reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: now,
  };
  if (!dry) {
    ALERTS[ALERTS.indexOf(a)] = next;
    const events = EVENTS.get(a.name);
    EVENTS.delete(a.name);
    if (events) EVENTS.set(to, events.map((e) => ({ ...e, alert: to })));
  }
  return { body: { change_set: null, changes: [change], warnings: [] } };
}
registerRenamer('alert', renameAlert);

export const fixtures: FixtureRoute[] = [
  {
    method: 'POST',
    path: '/admin/v1/query',
    reply: (req, m) => {
      let q: QuerySpec;
      try {
        q = JSON.parse(req.body ?? '{}') as QuerySpec;
      } catch {
        return query.reply(req, m);
      }
      // The emptied demo has no calls: the analytics fixture answers that, so an alert's chart is not invented here.
      const d = emptyDemo() ? undefined : chartOf(q);
      return d ? { body: chart(d, q) } : query.reply(req, m);
    },
  },
  {
    method: 'GET',
    path: '/admin/v1/alerts',
    reply: () => ({
      body: { alerts: ALERTS.map(({ name, version, spec, states }) => ({ name, version, spec: clone(spec), states: clone(states) })) },
    }),
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/alerts\/([^/]+)\/events$/,
    reply: (req, m) => {
      const a = find(m);
      if (!a) return notFound(m![1]);
      const limit = Number(req.query.get('limit') ?? 50);
      const before = Number(req.query.get('before') ?? Infinity);
      return { body: { events: (EVENTS.get(a.name) ?? []).filter((e) => e.id < before).slice(0, limit) } };
    },
  },
  // The alerts as registry objects, by name: the bulk rename drawer reads them to mark a new name in use.
  { method: 'GET', path: '/admin/v1/objects/alert', reply: () => ({ body: [...ALERTS].sort((a, b) => (a.name < b.name ? -1 : 1)).map(objectOf) }) },
  {
    method: 'GET',
    path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/,
    reply: (_req, m) => {
      const a = find(m);
      return a ? { body: objectOf(a) } : notFound(m![1]);
    },
  },
  {
    // A PUT as the server answers it: a write to a new name creates the alert at version 1, a stale
    // expected_version is 409, the same spec is no change, and a dry run writes nothing.
    method: 'PUT',
    path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/,
    reply: (req, m) => {
      const reason = req.headers['X-Bobr-Reason'] ?? '';
      const body = JSON.parse(req.body ?? '{}') as { spec?: AlertSpec; expected_version?: number };
      const spec = body.spec;
      if (typeof spec !== 'object' || spec === null || Array.isArray(spec)) return invalid('spec must be an object');
      if (!spec.measure || !spec.window || !spec.condition) return invalid('an alert needs measure, window and condition');
      const name = decodeURIComponent(m![1]);
      const found = find(m);
      if (!found && body.expected_version) return notFound(name);
      if (found && body.expected_version !== undefined && body.expected_version !== found.version) {
        const message = body.expected_version ? `alert ${name} is at version ${found.version}, not ${body.expected_version}` : `alert ${name} already exists`;
        return { status: 409, body: { error: { code: 'conflict', message } } };
      }
      // A new alert is version 0 until this write, with no series yet.
      const a: Stored = found ?? { name, version: 0, spec: {} as AlertSpec, states: [], updated_at: '', updated_by: '' };
      if (same(a.spec, spec)) return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: objectOf(a) } };
      const dry = req.query.get('dry_run') === 'true';
      const now = new Date().toISOString();
      const next: Stored = { ...a, version: a.version + 1, spec: clone(spec), updated_at: now, updated_by: 'ana@example.com' };
      const change = {
        id: dry ? 0 : nextChange++, project: 'demo', kind: 'alert', name: a.name, version: next.version, before: found ? clone(found.spec) : null,
        after: clone(spec), reason, actor: 'ana@example.com', actor_kind: 'user', created_at: now,
      };
      if (!dry && found) ALERTS[ALERTS.indexOf(found)] = next;
      else if (!dry) ALERTS.push(next);
      return { body: { object: objectOf(next), change } };
    },
  },
  {
    // A DELETE as the server answers it: at the version it was read at; the alert leaves the list.
    method: 'DELETE',
    path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/,
    reply: (req, m) => {
      const a = find(m);
      if (!a) return notFound(decodeURIComponent(m![1]));
      const reason = req.headers['X-Bobr-Reason'] ?? '';
      const expected = Number(req.query.get('expected_version') ?? a.version);
      if (expected !== a.version) {
        return { status: 409, body: { error: { code: 'conflict', message: `alert ${a.name} is at version ${a.version}, not ${expected}` } } };
      }
      const now = new Date().toISOString();
      const change = {
        id: nextChange++, project: 'demo', kind: 'alert', name: a.name, version: a.version + 1, before: clone(a.spec), after: null, reason,
        actor: 'ana@example.com', actor_kind: 'user', created_at: now,
      };
      if (req.query.get('dry_run') !== 'true') ALERTS.splice(ALERTS.indexOf(a), 1);
      return { body: { object: objectOf(a), change } };
    },
  },
  {
    // A rename as the server answers it (renameAlert).
    method: 'POST',
    path: /^\/admin\/v1\/objects\/alert\/([^/]+)\/rename$/,
    reply: (req, m) => renameAlert(req, decodeURIComponent(m![1])),
  },
];
