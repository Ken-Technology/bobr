// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ?fixture=empty: the rule on its own, the transport that applies it, and a walk over every GET route the demo
// registers. The walk builds the route list as install.ts does, asks each route once, and reads no screen. The
// analytics query is a POST, so its fixture asks emptyDemo() itself: its cases are at the end.
import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { analyticsFixtures } from '../screens/analytics/fixtures';
import { keyFixtures } from '../screens/keys/fixtures';
import { renderSettled } from '../test/render';
import { baseFixtures } from './base';
import { changeSetFixtures } from './changeSets';
import { emptied, emptyDemo, KEPT } from './empty';
import { renameFixtures } from './renames';
import { secretFixtures } from './secrets';
import { thinkingFixtures } from './thinking';
import { type FixtureRoute, fixtureTransport } from './transport';

const at = (search: string) => history.replaceState(null, '', `/${search}#/keys`);

describe('emptied', () => {
  it('empties a list, whatever holds it', () => {
    expect(emptied('/x', [{ a: 1 }])).toEqual([]);
    expect(emptied('/x', { calls: [{ id: 'a' }], next_cursor: '50' })).toEqual({ calls: [], next_cursor: '' });
    expect(emptied('/x', { alerts: [{ id: 9 }], next_before: 8 })).toEqual({ alerts: [], next_before: 0 });
    expect(emptied('/x', {
      items: [1], counts: { open: 4, by_kind: { price_change: 4 } }, review_unrouted: 3, truncated: true, since: '2026-12-01T00:00:00Z', none: null,
    })).toEqual({
      items: [], counts: { open: 0, by_kind: { price_change: 0 } }, review_unrouted: 0, truncated: true, since: '2026-12-01T00:00:00Z', none: null,
    });
    expect(emptied('/x', { rows: [1], total: { calls: 9, cost_usd: 1.5, unit: 'usd', parts: [1], ok: true } }))
      .toEqual({ rows: [], total: { calls: 0, cost_usd: 0, unit: 'usd', parts: [], ok: true } });
  });

  it('keeps a number that says what was asked', () => {
    expect(emptied('/x', { days: 30, kinds: [{ kind: 'new_model', seen: 2 }] })).toEqual({ days: 30, kinds: [] });
  });

  it('leaves one thing as it is', () => {
    const one = { kind: 'model', name: 'large-1', version: 3, spec: { route: [{ vendors: ['fake-a'] }] } };
    expect(emptied('/admin/v1/objects/model/large-1', one)).toBe(one);
    expect(emptied('/x', 'text')).toBe('text');
    expect(emptied('/x', null)).toBeNull();
  });

  it('leaves the session and what bobr ships', () => {
    expect([...KEPT].sort()).toEqual([
      '/admin/v1/adapters', '/admin/v1/me', '/admin/v1/presets', '/admin/v1/skills', '/admin/v1/status', '/admin/v1/thinking/levels', '/healthz',
    ]);
    for (const path of KEPT) expect(emptied(path, [1, 2])).toEqual([1, 2]);
  });
});

describe('emptyDemo', () => {
  it('reads fixture=empty from the query, beside anything else', () => {
    at('');
    expect(emptyDemo()).toBe(false);
    at('?fixture=key');
    expect(emptyDemo()).toBe(false);
    at('?fixture=empty');
    expect(emptyDemo()).toBe(true);
    at('?theme=dark&fixture=empty');
    expect(emptyDemo()).toBe(true);
  });
});

describe('fixtureTransport under ?fixture=empty', () => {
  const routes: FixtureRoute[] = [
    { method: 'GET', path: '/admin/v1/keys', reply: () => ({ body: [{ name: 'a' }] }) },
    { method: 'POST', path: '/admin/v1/keys', reply: () => ({ status: 201, body: { api_key: { name: 'a' }, list: [1] } }) },
    { method: 'GET', path: '/admin/v1/export', reply: () => ({ text: 'operations:\n  - a\n' }) },
    { method: 'GET', path: '/admin/v1/broken', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'down' }, list: [1] } }) },
    { method: 'GET', path: '/admin/v1/none', reply: () => ({ status: 204 }) },
    { method: 'GET', path: '/admin/v1/presets', reply: () => ({ body: [{ name: 'fake-a' }] }) },
  ];
  const ask = (method: string, path: string) => fixtureTransport(routes)({ method, path, query: new URLSearchParams(), headers: {} });

  it('empties a GET that answers JSON, and nothing else', async () => {
    at('?fixture=empty');
    expect(await ask('GET', '/admin/v1/keys')).toEqual({ status: 200, body: '[]' });
    expect(JSON.parse((await ask('POST', '/admin/v1/keys')).body)).toEqual({ api_key: { name: 'a' }, list: [1] });
    expect((await ask('GET', '/admin/v1/export')).body).toBe('operations:\n  - a\n');
    expect(JSON.parse((await ask('GET', '/admin/v1/broken')).body)).toMatchObject({ list: [1] });
    expect(await ask('GET', '/admin/v1/none')).toEqual({ status: 204, body: '' });
    expect((await ask('GET', '/admin/v1/presets')).body).toBe('[{"name":"fake-a"}]');
    expect((await ask('GET', '/admin/v1/nope')).status).toBe(404);
  });

  it('answers as always without it', async () => {
    at('');
    expect((await ask('GET', '/admin/v1/keys')).body).toBe('[{"name":"a"}]');
    at('?fixture=key');
    expect((await ask('GET', '/admin/v1/keys')).body).toBe('[{"name":"a"}]');
  });

  it('still signs in, and a screen lists nothing', async () => {
    const { calls } = await renderSettled({ routes: keyFixtures(), hash: '#/keys', search: '?fixture=empty' });
    expect(calls.some((c) => c.method === 'GET' && c.path === '/admin/v1/keys')).toBe(true);
    expect(screen.queryByText('ci-deploy')).toBeNull();
  });
});

// The demo's routes, in install.ts's order.
const modules = import.meta.glob<{ fixtures?: FixtureRoute[] }>('../screens/*/fixtures.ts', { eager: true });
const demoRoutes = (): FixtureRoute[] => [
  ...changeSetFixtures, ...renameFixtures, ...Object.values(modules).flatMap((m) => m.fixtures ?? []),
  ...thinkingFixtures(), ...secretFixtures(), ...baseFixtures(),
];

// What a group of a route's pattern is replaced by: a kind or name, a number, a trace id, a span id.
const FILLS = ['operation', '1', '0'.repeat(32), '0'.repeat(16)];
const GROUP = /\((?:[^()]|\([^()]*\))*\)/g; // a group, with at most one group inside it

// samplePath is a path the route answers: its own, or for a pattern its source with the anchors and the escapes
// of "/" taken off and each group replaced by the first of FILLS, or of the group's own alternatives, it matches.
function samplePath(path: string | RegExp): string {
  if (typeof path === 'string') return path;
  const plain = path.source.replace(/^\^|\$$/g, '').replace(/\\\//g, '/');
  return plain.replace(GROUP, (group) => {
    const whole = new RegExp(`^${group}$`);
    return [...FILLS, group.slice(1, -1).split('|')[0]].find((fill) => whole.test(fill)) ?? group;
  });
}

// The registry lists each kind through one pattern, so the walk asks for every kind by name.
const KINDS = ['vendor', 'model', 'prompt', 'prompt_labels', 'group', 'operation', 'override', 'experiment', 'settings', 'family', 'budget',
  'catalog_source', 'rubric', 'judge', 'suite', 'alert', 'rate_limit'];

// MAIN are lists that hold rows as the demo starts: the proof that the walk asks them in a way that finds rows.
const MAIN = [
  '/admin/v1/keys', '/admin/v1/calls', '/admin/v1/traces', '/admin/v1/sessions', '/admin/v1/users', '/admin/v1/alerts', '/admin/v1/inbox',
  '/admin/v1/spend', '/admin/v1/budgets', '/admin/v1/views', '/admin/v1/prompts', '/admin/v1/experiments', '/admin/v1/eval/runs',
  '/admin/v1/eval/datasets', '/admin/v1/batch/jobs', '/admin/v1/secrets', '/admin/v1/changes', '/admin/v1/objects/operation',
  '/admin/v1/objects/model', '/admin/v1/objects/vendor',
];

interface Answer { path: string; status: number; body: unknown }

// rows counts the rows of an answer: an array's items, or the items of every top-level array of an object.
function rows(body: unknown): number {
  if (Array.isArray(body)) return body.length;
  if (typeof body !== 'object' || body === null) return 0;
  return Object.values(body).reduce<number>((n, v) => n + (Array.isArray(v) ? v.length : 0), 0);
}

// walk asks every GET route of the demo once, with a window of the last 7 days for the routes that need one.
async function walk(): Promise<Answer[]> {
  const routes = demoRoutes();
  const send = fixtureTransport(routes);
  const paths = new Set([
    ...routes.filter((r) => r.method === 'GET').map((r) => samplePath(r.path)),
    ...KINDS.map((kind) => `/admin/v1/objects/${kind}`),
  ]);
  const out: Answer[] = [];
  for (const path of paths) {
    const query = new URLSearchParams({ since: new Date(Date.now() - 7 * 86400e3).toISOString(), until: new Date().toISOString() });
    const res = await send({ method: 'GET', path, query, headers: { Accept: 'application/json' } });
    let body: unknown;
    try {
      body = JSON.parse(res.body);
    } catch {
      body = undefined; // an empty or a text answer
    }
    out.push({ path, status: res.status, body });
  }
  return out;
}

const answered = (a: Answer) => a.status >= 200 && a.status < 300;

describe('every GET route of the demo', () => {
  it('has a path the walk can ask', () => {
    const lost = demoRoutes()
      .filter((r) => r.method === 'GET' && typeof r.path !== 'string' && !r.path.test(samplePath(r.path)))
      .map((r) => String(r.path));
    expect(lost).toEqual([]);
  });

  it('holds rows on the main lists as the demo starts', async () => {
    at('');
    const full = new Map((await walk()).map((a) => [a.path, a]));
    expect(MAIN.filter((path) => !(full.has(path) && answered(full.get(path)!) && rows(full.get(path)!.body) > 0))).toEqual([]);
  });

  it('holds no row under ?fixture=empty', async () => {
    at('?fixture=empty');
    const answers = await walk();
    const byPath = new Map(answers.map((a) => [a.path, a]));
    expect(MAIN.filter((path) => !answered(byPath.get(path)!))).toEqual([]);
    expect(answers.filter((a) => answered(a) && !KEPT.includes(a.path) && rows(a.body) > 0).map((a) => a.path)).toEqual([]);

    expect(byPath.get('/admin/v1/inbox')!.body).toMatchObject({
      items: [], counts: { open: 0, auto_applied: 0, dismissed: 0 }, next_cursor: '', review_unrouted: 0, review_unrouted_prices: 0,
    });
    expect(byPath.get('/admin/v1/spend')!.body).toMatchObject({ rows: [], total: { calls: 0, cost_usd: 0 } });
    expect(byPath.get('/admin/v1/upstream/stats')!.body).toEqual({ days: 30, kinds: [] });
    expect(byPath.get('/admin/v1/views')!.body).toEqual({ views: [] });

    // The session and what bobr ships answer as always.
    expect(byPath.get('/admin/v1/me')!.body).toMatchObject({ project: 'demo', name: 'ana@example.com' });
    expect(byPath.get('/admin/v1/status')!.body).toMatchObject({ ready: true, last_change_id: 1, breaker: { failures: 5 } });
    expect(rows(byPath.get('/admin/v1/presets')!.body)).toBeGreaterThan(0);
    expect(rows(byPath.get('/admin/v1/adapters')!.body)).toBeGreaterThan(0);
  });
});

describe('the analytics query under ?fixture=empty', () => {
  const window = { since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z' };
  const ask = async (spec: Record<string, unknown>) => {
    const res = await fixtureTransport(analyticsFixtures())({
      method: 'POST', path: '/admin/v1/query', query: new URLSearchParams(), headers: {}, body: JSON.stringify({ ...window, ...spec }),
    });
    return { status: res.status, body: JSON.parse(res.body) as Record<string, unknown> };
  };
  const table = { measures: ['cost_usd', 'error_rate'], by: ['operation'], where: 'vendor:fake-a' };

  it('answers the query over no calls: its columns and filters, no row, every total 0', async () => {
    at('?fixture=empty');
    expect(await ask(table)).toEqual({
      status: 200,
      body: {
        columns: [
          { name: 'operation', kind: 'key' },
          { name: 'cost_usd', kind: 'measure', unit: 'usd', additive: true },
          { name: 'error_rate', kind: 'measure', unit: 'ratio', additive: false },
        ],
        rows: [],
        totals: { keys: [], values: [0, 0] },
        filters: [{ key: 'vendor', op: 'eq', values: ['fake-a'] }],
        source: 'raw',
        approximate: false,
      },
    });
    // A chart's query and a comparison find nothing either.
    expect((await ask({ ...table, interval: 'hour', compare: 'previous' })).body)
      .toMatchObject({ rows: [], totals: { keys: [], values: [0, 0], previous: [0, 0], delta: [0, 0] } });
    // A view the person saved before still runs, over no calls.
    expect((await ask({ saved: 'support-spend-week' })).body).toMatchObject({ rows: [], totals: { values: [0] } });
  });

  it('still refuses what the server refuses', async () => {
    at('?fixture=empty');
    expect(await ask({ measures: ['latency'] })).toMatchObject({ status: 400, body: { error: { code: 'invalid' } } });
    expect((await ask({ saved: 'no-such-view' })).status).toBe(404);
  });

  it('answers the demo\'s numbers without it', async () => {
    at('');
    const full = (await ask(table)).body as { rows: unknown[]; totals: { values: number[] } };
    expect(full.rows.length).toBeGreaterThan(0);
    expect(full.totals.values[0]).toBeGreaterThan(0);
  });
});
