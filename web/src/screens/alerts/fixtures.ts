// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented alerts for `pnpm demo`: five alerts with their series' states, a few state changes
// each, paged by before, and the alert objects behind them. A PUT of an object checks
// expected_version, bumps the version and changes what the list answers. There is no query
// fixture here: the analytics screen's answers the chart. Only fixtures mode loads this file.
import type { FixtureRoute } from '../../fixtures/transport';
import type { AlertEvent, AlertSpec, AlertState, AlertStatus } from './alerts';

interface Stored extends AlertStatus { updated_at: string; updated_by: string }

const NOW = Date.now();
const MIN = 60_000;
const at = (min: number) => new Date(NOW - min * MIN).toISOString();

function state(alert: string, series: string, s: AlertState['state'], value: number, sinceMin: number, calls: number): AlertState {
  return { project: 'demo', alert, series, state: s, since: at(sinceMin), value, calls, ...(s === 'firing' ? { last_notified_at: at(sinceMin - 2) } : {}) };
}

function stored(name: string, version: number, spec: AlertSpec, states: AlertState[]): Stored {
  return { name, version, spec, states, updated_at: at(60 * 24 * 3), updated_by: 'ana@example.com' };
}

const ALERTS: Stored[] = [
  stored('support-errors', 6, {
    measure: 'error_rate', where: 'operation:support.reply', by: 'vendor', window: '5m', condition: { op: '>', value: 0.2 }, min_calls: 20,
    for: '2m', repeat: '4h', notify: ['ops-hook'], severity: 'critical', muted_until: null, mute_reason: '', disabled: false,
  }, [state('support-errors', 'fake-a', 'firing', 0.34, 18, 140), state('support-errors', 'fake-b', 'ok', 0.012, 300, 96)]),
  stored('shop-latency', 3, {
    measure: 'latency_p95_ms', where: 'operation:shop.*', window: '10m', condition: { op: '>', value: 4000 }, for: '5m', notify: ['ops-hook'],
    severity: 'warning',
  }, [state('shop-latency', '', 'pending', 4650, 3, 210)]),
  stored('nightly-traffic', 2, {
    measure: 'calls', where: 'operation:batch.nightly', window: '1h', condition: { op: '<', value: 1 }, min_calls: 0,
    notify: ['ops-hook', 'oncall-mail'],
  }, [state('nightly-traffic', '', 'ok', 42, 720, 42)]),
  stored('cost-spike', 5, {
    measure: 'cost_usd', window: '1h', compare: 'previous', condition: { op: '>', value: 50 }, for: '10m', repeat: '1h', notify: ['oncall-mail'],
    muted_until: new Date(NOW + 240 * MIN).toISOString(), mute_reason: 'The monthly backfill runs tonight',
  }, [state('cost-spike', '', 'firing', 71.5, 25, 310)]),
  stored('old-check', 9, {
    measure: 'errors', where: 'operation:legacy.*', window: '15m', condition: { op: '>=', value: 10 }, notify: ['ops-hook'], disabled: true,
  }, [state('old-check', '', 'ok', 0, 4000, 12)]),
];

// Each alert's story, oldest first: [series, from, to, value, minutes ago, channels].
type Step = [string, string, string, number, number, Record<string, string>];
const ok = { 'ops-hook': 'ok' };
const STORIES: Record<string, Step[]> = {
  'support-errors': [
    ...[2880, 2160, 1440, 720].flatMap((m, i): Step[] => {
      const series = i % 2 ? 'fake-b' : 'fake-a';
      return [
        [series, 'ok', 'pending', 0.22 + i * 0.01, m, {}],
        [series, 'pending', 'firing', 0.27, m - 3, i === 1 ? { 'ops-hook': 'HTTP 502 from the hook' } : ok],
        [series, 'firing', 'ok', 0.08, m - 40, ok],
      ];
    }),
    ...[600, 540, 480, 420, 360, 300].flatMap((m): Step[] => [
      ['fake-b', 'ok', 'pending', 0.21, m, {}],
      ['fake-b', 'pending', 'ok', 0.15, m - 1, {}],
    ]),
    ['fake-a', 'ok', 'pending', 0.24, 21, {}],
    ['fake-a', 'pending', 'firing', 0.34, 18, ok],
  ],
  'shop-latency': [
    ['', 'ok', 'pending', 4300, 1500, {}],
    ['', 'pending', 'firing', 5200, 1494, ok],
    ['', 'firing', 'ok', 2100, 1420, ok],
    ['', 'ok', 'pending', 4650, 3, {}],
  ],
  'nightly-traffic': [
    ['', 'ok', 'pending', 0, 2200, {}],
    ['', 'pending', 'firing', 0, 2200, { 'ops-hook': 'ok', 'oncall-mail': 'ok' }],
    ['', 'firing', 'ok', 38, 2140, { 'ops-hook': 'ok', 'oncall-mail': '' }],
  ],
  'cost-spike': [
    ['', 'ok', 'pending', 62, 35, {}],
    ['', 'pending', 'firing', 71.5, 25, { 'oncall-mail': '' }],
  ],
  'old-check': [
    ['', 'ok', 'pending', 12, 9000, {}],
    ['', 'pending', 'firing', 14, 8985, ok],
    ['', 'firing', 'ok', 3, 8900, ok],
  ],
};

// EVENTS holds each alert's events newest first; ids grow with time across alerts.
const EVENTS = new Map<string, AlertEvent[]>();
{
  const all = Object.entries(STORIES).flatMap(([alert, steps]) => steps.map((s) => ({ alert, s })));
  all.sort((a, b) => b.s[4] - a.s[4]);
  all.forEach(({ alert, s: [series, from, to, value, min, channels] }, i) => {
    const threshold = ALERTS.find((a) => a.name === alert)!.spec.condition.value;
    const e: AlertEvent = { id: 1000 + i, project: 'demo', alert, series, from, to, value, threshold, at: at(min), channels };
    EVENTS.set(alert, [e, ...(EVENTS.get(alert) ?? [])]);
  });
}

let nextChange = 5000;
const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
const notFound = (name: string) => ({ status: 404, body: { error: { code: 'not_found', message: `alert ${name} does not exist` } } });
const invalid = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });
const find = (m: RegExpMatchArray | null) => ALERTS.find((a) => a.name === decodeURIComponent(m![1]));
const objectOf = (a: Stored) => ({ project: 'demo', kind: 'alert', name: a.name, version: a.version, spec: clone(a.spec), updated_at: a.updated_at, updated_by: a.updated_by });

export const fixtures: FixtureRoute[] = [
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
  {
    method: 'GET',
    path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/,
    reply: (_req, m) => {
      const a = find(m);
      return a ? { body: objectOf(a) } : notFound(m![1]);
    },
  },
  {
    // A PUT as the server answers it: a reason is required, a stale expected_version is 409, the
    // same spec is no change, and a dry run writes nothing.
    method: 'PUT',
    path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/,
    reply: (req, m) => {
      const a = find(m);
      if (!a) return notFound(m![1]);
      const reason = req.headers['X-Bobr-Reason'] ?? '';
      if (!reason.trim()) return invalid('X-Bobr-Reason is required');
      const body = JSON.parse(req.body ?? '{}') as { spec?: AlertSpec; expected_version?: number };
      const spec = body.spec;
      if (typeof spec !== 'object' || spec === null || Array.isArray(spec)) return invalid('spec must be an object');
      if (!spec.measure || !spec.window || !spec.condition) return invalid('an alert needs measure, window and condition');
      if (body.expected_version !== undefined && body.expected_version !== a.version) {
        return { status: 409, body: { error: { code: 'conflict', message: `alert ${a.name} is at version ${a.version}, not ${body.expected_version}` } } };
      }
      if (same(a.spec, spec)) return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: objectOf(a) } };
      const dry = req.query.get('dry_run') === 'true';
      const now = new Date().toISOString();
      const next: Stored = { ...a, version: a.version + 1, spec: clone(spec), updated_at: now, updated_by: 'ana@example.com' };
      const change = {
        id: dry ? 0 : nextChange++, project: 'demo', kind: 'alert', name: a.name, version: next.version, before: clone(a.spec), after: clone(spec),
        reason, actor: 'ana@example.com', actor_kind: 'user', created_at: now,
      };
      if (!dry) ALERTS[ALERTS.indexOf(a)] = next;
      return { body: { object: objectOf(next), change } };
    },
  },
];
