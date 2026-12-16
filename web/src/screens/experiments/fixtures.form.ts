// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented answers for `pnpm demo` and the form's tests: the newest outcomes, the planner, and the writes of an
// experiment. A created draft joins the page fixtures' experiments, so its page opens and the list shows it; a
// deleted one leaves them.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, WriteResult } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { listFixtures } from './fixtures.list';
import { experiments } from './fixtures.page';

type S = components['schemas'];

const DAY = 86400e3;
// SINCE is where the planner's 14 days start in its refusals, fixed so a test can read it as a date.
const SINCE = '2026-11-28T10:00:00Z';

// OUTCOMES are the newest outcomes an app reported, newest first: reply twice, so the list names it once.
export const OUTCOMES: S['Outcome'][] = ['reply', 'resolved', 'reply', 'booked'].map((name, i) => ({
  id: `00000000-0000-4000-8000-00000000000${i}`, name, unit: `u00${40 + i}`, value: 1,
  at: '2026-11-24T08:00:00Z', received_at: '2026-11-24T08:00:01Z',
}));

// UNITS_PER_DAY is each operation's new units a day by split; an operation missing here has too little data.
const UNITS_PER_DAY: Record<string, Partial<Record<S['UnitKind'], number>>> = {
  'support.reply': { unit: 950, tenant: 12, entity: 310, call: 2100 },
  'support.draft': { unit: 640, tenant: 9, entity: 200, call: 1500 },
};

// plan answers the planner as the server shapes it: units per arm grow with 1/mde², days follow the traffic.
function plan(req: ApiRequest, operation: string): { status?: number; body: unknown } {
  const unit = (req.query.get('unit') ?? 'unit') as S['UnitKind'];
  const perDay = UNITS_PER_DAY[operation]?.[unit];
  if (!perDay) {
    // As the server words it (internal/api/ab_plan.go): fewer than 2 units since 14 days back.
    return { status: 400, body: { error: { code: 'invalid', message: `not enough data: 0 units since ${SINCE}; the planner needs at least 2` } } };
  }
  const metric = req.query.get('metric') ?? '';
  if (metric.includes(':')) return { status: 400, body: { error: { code: 'invalid', message: `${metric} is not a call metric` } } };
  const mde = Number(req.query.get('mde'));
  const alpha = Number(req.query.get('alpha') ?? 0.05);
  const share = Number(req.query.get('share') ?? 1);
  const scale = (0.05 / mde) ** 2 * (alpha < 0.05 ? 1.5 : alpha > 0.05 ? 0.8 : 1);
  const fixed = Math.round(3100 * scale);
  const sequential = Math.round(4200 * scale);
  const days = (n: number) => Math.max(1, Math.ceil((2 * n) / (perDay * share)));
  const body: S['Plan'] = {
    operation, metric, mde, alpha, power: 0.8, share, since: new Date(Date.now() - 14 * DAY).toISOString(),
    units: perDay * 14, baseline: 0.0042, unit_variance: 0.00002, units_per_day: perDay,
    units_per_arm: { fixed, sequential }, days: days(sequential), days_fixed: days(fixed),
  };
  return { body };
}

// The experiments this file created (each the stored object) and the names it deleted.
const created = new Map<string, ApiObject>();
const deleted = new Set<string>();

// storedOf is an experiment as GET /admin/v1/objects/experiment/{name} answers it.
function storedOf(name: string): ApiObject | undefined {
  if (deleted.has(name)) return undefined;
  const made = created.get(name);
  if (made) return made;
  const e = experiments[name];
  return e && {
    project: 'demo', kind: 'experiment', name, version: e.detail.version, spec: e.detail.spec as never,
    updated_at: '2026-11-22T10:00:00Z', updated_by: 'ana@example.com',
  };
}

const notFound = (name: string) => ({ status: 404, body: { error: { code: 'not_found', message: `experiment ${name} does not exist` } } });
const conflict = (message: string) => ({ status: 409, body: { error: { code: 'conflict', message } } });

// write answers a PUT or a DELETE of an experiment as the server would: a dry run stores nothing; a real write
// stores the new version, and puts it in the page fixtures, or takes it out of them.
function write(req: ApiRequest, name: string, spec: S['ExperimentSpec'] | null, expected: number) {
  const current = storedOf(name);
  const version = current?.version ?? 0;
  if (expected !== version) return conflict(`experiment ${name} is at version ${version}, not ${expected}`);
  if (spec === null && current && (current.spec as unknown as S['ExperimentSpec']).state === 'running') {
    return conflict(`experiment ${name}: its state changes only through bobr ab start, stop and conclude`);
  }
  const now = new Date().toISOString();
  const object: ApiObject = { project: 'demo', kind: 'experiment', name, version: version + 1, spec: (spec ?? current?.spec) as never, updated_at: now, updated_by: 'ana@example.com' };
  const change = {
    id: 0, project: 'demo', kind: 'experiment', name, version: version + 1, before: (current?.spec ?? null) as never, after: spec as never,
    reason: req.headers['X-Bobr-Reason'], actor: 'ana@example.com', actor_kind: 'user', created_at: now,
  } as WriteResult['change'];
  if (req.query.get('dry_run') === 'true') return { body: { object, change } satisfies WriteResult };
  if (spec === null) {
    created.delete(name);
    deleted.add(name);
    delete experiments[name];
  } else {
    created.set(name, object);
    deleted.delete(name);
    const old = experiments[name];
    experiments[name] = {
      detail: { name, version: object.version, spec, phases: old?.detail.phases ?? [], events: old?.detail.events ?? [] },
      reports: old?.reports ?? [],
    };
  }
  return { body: { object, change: { ...change, id: 900 + object.version } } satisfies WriteResult };
}

const name = (m: RegExpMatchArray | null) => decodeURIComponent(m![1]);
const OBJECT = /^\/admin\/v1\/objects\/experiment\/([^/]+)$/;

export const formFixtures: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/outcomes', reply: () => ({ body: { outcomes: OUTCOMES } satisfies S['OutcomeList'] }) },
  { method: 'GET', path: /^\/admin\/v1\/operations\/([^/]+)\/plan$/, reply: (req, m) => plan(req, name(m)) },
  {
    // The list as listFixtures answers it, without the experiments deleted here and with each one written here at
    // its new version and spec: a created draft is added, an edited one keeps its phase and report. The filters
    // read the spec as written.
    method: 'GET',
    path: '/admin/v1/experiments',
    reply: async (req) => {
      const out = await listFixtures[0].reply({ ...req, query: new URLSearchParams() }, null);
      const rows = (out.body as S['ExperimentList']).experiments.filter((e) => !deleted.has(e.name));
      for (const o of created.values()) {
        const row = { name: o.name, version: o.version, spec: o.spec as unknown as S['ExperimentSpec'] };
        const at = rows.findIndex((e) => e.name === o.name);
        if (at >= 0) rows[at] = { ...rows[at], ...row };
        else rows.push(row);
      }
      const state = req.query.get('state');
      const operation = req.query.get('operation');
      const experiments = rows.filter((e) => (!state || (e.spec.state ?? 'draft') === state) && (!operation || e.spec.operation === operation));
      return { body: { experiments } satisfies S['ExperimentList'] };
    },
  },
  {
    method: 'GET',
    path: OBJECT,
    reply: (_req, m) => {
      const o = storedOf(name(m));
      return o ? { body: o } : notFound(name(m));
    },
  },
  {
    method: 'PUT',
    path: OBJECT,
    reply: (req, m) => {
      const body = JSON.parse(req.body ?? '{}') as { spec?: S['ExperimentSpec']; expected_version?: number };
      if (!body.spec?.operation) return { status: 400, body: { error: { code: 'invalid', message: 'experiment: operation is required' } } };
      return write(req, name(m), body.spec, body.expected_version ?? 0);
    },
  },
  {
    method: 'DELETE',
    path: OBJECT,
    reply: (req, m) => (storedOf(name(m)) ? write(req, name(m), null, Number(req.query.get('expected_version') ?? 0)) : notFound(name(m))),
  },
];
