// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ?fixture=empty: the rule on its own, the transport that applies it, and a walk over every GET route the demo
// registers. The walk builds the route list as install.ts does, asks each route once, and reads no screen. The
// analytics query is a POST, so its fixture asks emptyDemo() itself: its cases are at the end. A write un-empties
// the list of its collection, which then holds only what was written.
import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { agentFixtures } from '../screens/agents/fixtures';
import { analyticsFixtures } from '../screens/analytics/fixtures';
import { keyFixtures } from '../screens/keys/fixtures';
import { renderSettled } from '../test/render';
import { baseFixtures } from './base';
import { changeSetFixtures } from './changeSets';
import { emptied, emptyDemo, everywhere, KEPT, writtenAt } from './empty';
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

  it('empties a list one level down in an envelope, and what stands beside it', () => {
    expect(emptied('/x', { data: { rows: [{ id: 1 }], total: 3, days: 7, next_cursor: 'c2', by: { kind: [1] } }, took_ms: 12, unit: 'usd' }))
      .toEqual({ data: { rows: [], total: 0, days: 7, next_cursor: '', by: { kind: [] } }, took_ms: 0, unit: 'usd' });
    // An envelope beside a list of the top level follows the same rule.
    expect(emptied('/x', { rows: [1], page: { items: [2], next_cursor: 'c2', size: 50 } })).toEqual({ rows: [], page: { items: [], next_cursor: '', size: 0 } });
  });

  it('keeps a number that says what was asked', () => {
    expect(emptied('/x', { days: 30, kinds: [{ kind: 'new_model', seen: 2 }] })).toEqual({ days: 30, kinds: [] });
  });

  it('leaves one thing as it is', () => {
    const one = { kind: 'model', name: 'large-1', version: 3, spec: { route: [{ vendors: ['fake-a'] }] } };
    expect(emptied('/admin/v1/objects/model/large-1', one)).toBe(one);
    expect(emptied('/x', 'text')).toBe('text');
    expect(emptied('/x', null)).toBeNull();
    // An object's spec is its own, whatever lists it holds; so is a list two levels down.
    const wrapped = { object: { name: 'large-1', version: 3 }, spec: { route: [{ vendors: ['fake-a'] }] }, note: 'n', count: 2 };
    expect(emptied('/x', wrapped)).toBe(wrapped);
    const deep = { result: { verdict: { reasons: ['slow'] }, score: 4 } };
    expect(emptied('/x', deep)).toBe(deep);
    // An object is one thing also when it holds a list of its own beside its spec, written in this demo or not:
    // one a person made and renamed reads back with its version, its former names and its routes.
    const renamed = { kind: 'model', name: 'x', version: 3, former_names: ['old'], spec: { a: [1] } };
    expect(emptied('/admin/v1/objects/model/x', renamed)).toBe(renamed);
    expect(emptied('/admin/v1/objects/model/x', renamed, new Set(['x']))).toBe(renamed);
    // A list of objects is still a list.
    expect(emptied('/admin/v1/objects/model', [renamed])).toEqual([]);
    expect(emptied('/x', { kind: 'model', name: 'x', rows: [1] })).toEqual({ kind: 'model', name: 'x', rows: [] });
  });

  it('answers the project settings with no channel and no exporter, and the rest as it is', () => {
    const settings = {
      project: 'demo', kind: 'settings', name: 'project', version: 4, updated_by: 'ops-agent',
      spec: {
        defaults: { thinking: 'low' }, capture_days: 14, members: { 'ana@example.com': 'admin' },
        observability: {
          exporters: { local: { endpoint: 'http://collector:4318/v1/traces' } }, channels: { 'ops-hook': { type: 'webhook' } },
          trace_url: 'http://localhost:16686/trace/{trace_id}', health_channel: 'ops-hook',
        },
      },
    };
    const before = JSON.stringify(settings);
    expect(emptied('/admin/v1/objects/settings/project', settings)).toEqual({
      ...settings,
      spec: { ...settings.spec, observability: { exporters: {}, channels: {}, trace_url: 'http://localhost:16686/trace/{trace_id}', health_channel: 'ops-hook' } },
    });
    expect(JSON.stringify(settings)).toBe(before);
    // Settings with nothing to observe stay as they are, and so does any other object.
    const bare = { kind: 'settings', name: 'project', version: 1, spec: { capture_days: 14 } };
    expect(emptied('/admin/v1/objects/settings/project', bare)).toEqual(bare);
    expect(emptied('/admin/v1/objects/model/large-1', settings)).toBe(settings);
  });

  it('keeps the rows that were written, by name or id, when told which', () => {
    const written = new Set(['b', '7']);
    expect(emptied('/x', [{ name: 'a' }, { name: 'b' }, { id: 7 }, { id: 'c' }, 'b', 'd', 7], written)).toEqual([{ name: 'b' }, { id: 7 }, 'b']);
    expect(emptied('/x', { keys: [{ id: 'k1', name: 'a' }, { id: 'k2', name: 'b' }], total: 2, next_cursor: 'c2' }, written))
      .toEqual({ keys: [{ id: 'k2', name: 'b' }], total: 0, next_cursor: '' });
    expect(emptied('/x', { data: { rows: [{ id: 7 }, { id: 8 }] } }, written)).toEqual({ data: { rows: [{ id: 7 }] } });
    expect(emptied('/x', [{ name: 'a' }], new Set())).toEqual([]);
    // The settings a person wrote answer as written.
    const settings = { kind: 'settings', name: 'project', spec: { observability: { channels: { mine: { type: 'slack' } } } } };
    expect(emptied('/admin/v1/objects/settings/project', settings, new Set())).toBe(settings);
    expect(emptied('/admin/v1/presets', [{ name: 'fake-a' }], written)).toEqual([{ name: 'fake-a' }]);
  });

  it('keeps a call of the ledger by its caller: the calls of the keys that were written, in the list and in one call', () => {
    const keys = new Set(['first-key', 'key-2']);
    const mine = { id: 'c-2', caller: 'first-key' };
    const rows = [{ id: 'c-1', caller: 'docs-bot' }, mine, { id: 'key-2' }, { id: 'c-3', name: 'first-key' }];
    expect(emptied('/admin/v1/calls', { calls: rows, next_cursor: 'c9' }, keys)).toEqual({ calls: [mine], next_cursor: '' });
    expect(emptied('/admin/v1/calls/c-2', { call_id: 'c-2', attempts: [mine] }, keys)).toEqual({ call_id: 'c-2', attempts: [mine] });
    expect(emptied('/admin/v1/calls/c-1', { call_id: 'c-1', attempts: [rows[0]] }, keys)).toEqual({ call_id: 'c-1', attempts: [] });
    // With no key written the ledger is as empty as any list, and another list still goes by name and id.
    expect(emptied('/admin/v1/calls', { calls: rows, next_cursor: '' })).toEqual({ calls: [], next_cursor: '' });
    expect(emptied('/admin/v1/callers', rows, keys)).toEqual([{ id: 'key-2' }, { id: 'c-3', name: 'first-key' }]);
    expect([writtenAt('/admin/v1/calls'), writtenAt('/admin/v1/calls/c-2'), writtenAt('/admin/v1/keys'), writtenAt('/admin/v1/callers')])
      .toEqual(['/admin/v1/keys', '/admin/v1/keys', '/admin/v1/keys', '/admin/v1/callers']);
  });

  it('keeps the presets among the views, the rows nobody saved, as a new project has them', () => {
    const preset = { name: 'cost-by-operation', owner: '', page: 'analytics', updated_by: 'bobr' };
    const mine = { name: 'my-view', owner: 'ana@example.com', page: 'analytics', updated_at: '2026-11-20T09:00:00Z' };
    const theirs = { name: 'team-weekly', owner: '', page: 'analytics', updated_at: '2026-11-20T09:00:00Z' };
    expect(emptied('/admin/v1/views', { views: [preset, theirs, mine] })).toEqual({ views: [preset] });
    expect(emptied('/admin/v1/views', { views: [preset, theirs, mine] }, new Set(['my-view']))).toEqual({ views: [preset, mine] });
    // Only that list: a row with no updated_at elsewhere is a row like any other.
    expect(emptied('/x', { views: [preset] })).toEqual({ views: [] });
  });

  it('keeps a change of the audit log by the name it changed: the changes of what was written, whatever its kind', () => {
    const rows = [{ id: 100, kind: 'vendor', name: 'my-vendor' }, { id: 7, kind: 'model', name: 'large-1' }, { id: 8, kind: 'operation', name: 'my-vendor' }];
    const written = new Set(['my-vendor', '7']);
    expect(emptied('/admin/v1/changes', { changes: rows, next_cursor: 'c2' }, written)).toEqual({ changes: [rows[0], rows[2]], next_cursor: '' });
    expect(emptied('/admin/v1/changes?kind=vendor&name=my-vendor', { changes: rows, next_cursor: '' }, written)).toEqual({ changes: [rows[0], rows[2]], next_cursor: '' });
    expect(emptied('/admin/v1/changes', { changes: rows, next_cursor: 'c2' })).toEqual({ changes: [], next_cursor: '' });
    // It reads what every collection's writes left, not its own.
    expect([everywhere('/admin/v1/changes'), everywhere('/admin/v1/changes?kind=vendor'), everywhere('/admin/v1/keys'), everywhere('/admin/v1/changes/7')])
      .toEqual([true, true, false, false]);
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

  // A store as a screen's fixtures keep one: seeded rows, and a write adds its own.
  const store = (): FixtureRoute[] => {
    const keys = [{ id: 'key-1', name: 'ci-deploy' }];
    const vendors = [{ kind: 'vendor', name: 'fake-a', version: 1, spec: {} }];
    const models = [{ kind: 'model', name: 'large-1', version: 1, spec: {} }];
    const settings = { kind: 'settings', name: 'project', version: 1, spec: { observability: { channels: { 'ops-hook': {} }, exporters: { local: {} } } } };
    return [
      { method: 'GET', path: '/admin/v1/keys', reply: () => ({ body: [...keys] }) },
      {
        method: 'POST', path: '/admin/v1/keys', reply: (req) => {
          const name = (JSON.parse(req.body ?? '{}') as { name?: string }).name;
          if (!name) return { status: 400, body: { error: { code: 'invalid', message: 'a key needs a name' }, api_key: { name: 'ci-deploy' } } };
          const key = { id: `key-${keys.length + 1}`, name };
          keys.push(key);
          return { status: 201, body: { key: 'bobr_demo', api_key: key } };
        },
      },
      { method: 'DELETE', path: /^\/admin\/v1\/keys\/([^/]+)$/, reply: (_req, m) => {
        keys.splice(keys.findIndex((k) => k.id === m![1]), 1);
        return { status: 204 };
      } },
      { method: 'GET', path: /^\/admin\/v1\/objects\/(vendor|model)$/, reply: (_req, m) => ({ body: m![1] === 'vendor' ? [...vendors] : [...models] }) },
      {
        method: 'PUT', path: /^\/admin\/v1\/objects\/vendor\/([^/]+)$/, reply: (req, m) => {
          const object = { kind: 'vendor', name: decodeURIComponent(m![1]), version: 1, spec: {} };
          if (req.query.get('dry_run') !== 'true') vendors.push(object);
          return { body: { object, change: { id: 100, kind: 'vendor', name: object.name } } };
        },
      },
      { method: 'GET', path: '/admin/v1/objects/settings/project', reply: () => ({ body: settings }) },
      {
        method: 'PUT', path: '/admin/v1/objects/settings/project', reply: (req) => {
          settings.spec = (JSON.parse(req.body!) as { spec: typeof settings.spec }).spec;
          return { body: { object: settings } };
        },
      },
    ];
  };
  const client = (routes: FixtureRoute[]) => {
    const send = fixtureTransport(routes);
    return async (method: string, path: string, body?: unknown, query: Record<string, string> = {}) => {
      const res = await send({ method, path, query: new URLSearchParams(query), headers: {}, body: body === undefined ? undefined : JSON.stringify(body) });
      return { status: res.status, body: res.body ? JSON.parse(res.body) as unknown : undefined };
    };
  };

  it('lists a key once it is made, and only that key', async () => {
    at('?fixture=empty');
    const call = client(store());
    expect((await call('GET', '/admin/v1/keys')).body).toEqual([]);
    expect((await call('POST', '/admin/v1/keys', { name: 'first-key' })).status).toBe(201);
    expect((await call('GET', '/admin/v1/keys')).body).toEqual([{ id: 'key-2', name: 'first-key' }]);
    await call('POST', '/admin/v1/keys', { name: 'second-key' });
    expect((await call('GET', '/admin/v1/keys')).body).toEqual([{ id: 'key-2', name: 'first-key' }, { id: 'key-3', name: 'second-key' }]);
    // A key that is deleted leaves the list, and the seeded key never joins it.
    expect((await call('DELETE', '/admin/v1/keys/key-2')).status).toBe(204);
    expect((await call('GET', '/admin/v1/keys')).body).toEqual([{ id: 'key-3', name: 'second-key' }]);
    // Another collection is as empty as before.
    expect((await call('GET', '/admin/v1/objects/vendor')).body).toEqual([]);
  });

  it('lists an object once it is written, in the list of its kind alone', async () => {
    at('?fixture=empty');
    const call = client(store());
    expect((await call('GET', '/admin/v1/objects/vendor')).body).toEqual([]);
    expect((await call('PUT', '/admin/v1/objects/vendor/x', { spec: {} })).status).toBe(200);
    expect((await call('GET', '/admin/v1/objects/vendor')).body).toEqual([{ kind: 'vendor', name: 'x', version: 1, spec: {} }]);
    expect((await call('GET', '/admin/v1/objects/model')).body).toEqual([]);
    expect((await call('GET', '/admin/v1/keys')).body).toEqual([]);
  });

  it('counts no write that was refused, and no dry run', async () => {
    at('?fixture=empty');
    const call = client(store());
    expect((await call('POST', '/admin/v1/keys', {})).status).toBe(400);
    expect((await call('GET', '/admin/v1/keys')).body).toEqual([]);
    expect((await call('PUT', '/admin/v1/objects/vendor/fake-a', { spec: {} }, { dry_run: 'true' })).status).toBe(200);
    expect((await call('GET', '/admin/v1/objects/vendor')).body).toEqual([]);
    expect((await call('PUT', '/admin/v1/nope/x', {})).status).toBe(404);
  });

  it('remembers a write for the life of its page, and not on another', async () => {
    at('?fixture=empty');
    const routes = store();
    const call = client(routes);
    await call('POST', '/admin/v1/keys', { name: 'first-key' });
    expect((await call('GET', '/admin/v1/keys')).body).toHaveLength(1);
    expect((await client(routes)('GET', '/admin/v1/keys')).body).toEqual([]);
    // Without the switch a list answers every row, written or seeded.
    at('');
    expect((await call('GET', '/admin/v1/keys')).body).toHaveLength(2);
  });

  it('answers the project settings with no channel and no exporter until a person writes them', async () => {
    at('?fixture=empty');
    const call = client(store());
    const read = async () => ((await call('GET', '/admin/v1/objects/settings/project')).body as { version: number; spec: { observability: unknown } });
    expect(await read()).toEqual({ kind: 'settings', name: 'project', version: 1, spec: { observability: { channels: {}, exporters: {} } } });
    // A write to another object leaves them empty.
    await call('PUT', '/admin/v1/objects/vendor/x', { spec: {} });
    expect((await read()).spec.observability).toEqual({ channels: {}, exporters: {} });
    await call('PUT', '/admin/v1/objects/settings/project', { spec: { observability: { channels: { mine: { type: 'slack' } }, exporters: {} } } });
    expect((await read()).spec.observability).toEqual({ channels: { mine: { type: 'slack' } }, exporters: {} });
  });

  it('shows the first key a person makes on the keys page', async () => {
    const { user } = await renderSettled({ routes: [...agentFixtures(), ...analyticsFixtures()], hash: '#/keys', search: '?fixture=empty' });
    expect(screen.queryByText('ci-deploy')).toBeNull();
    // The emptied tab offers New key too, in its empty state: this is the header's.
    await user.click(within(document.querySelector('header.hdr') as HTMLElement).getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'first-key');
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Done' }));
    await waitFor(() => expect(within(screen.getByRole('table', { name: 'API keys' })).getByText('first-key')).toBeTruthy());
    expect(screen.queryByText('ci-deploy')).toBeNull();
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

// rows counts the rows of an answer: the items of every array in it, at any depth. An object's spec is its own
// and holds no rows: a model's route is not a list of the project.
function rows(body: unknown): number {
  if (Array.isArray(body)) return body.reduce<number>((n, v) => n + 1 + rows(v), 0);
  if (typeof body !== 'object' || body === null) return 0;
  return Object.entries(body).reduce<number>((n, [k, v]) => n + (k === 'spec' ? 0 : rows(v)), 0);
}

describe('rows', () => {
  it('counts the rows of a list wherever it is, but not in an object\'s spec', () => {
    expect(rows([{ a: 1 }, { a: 2 }])).toBe(2);
    expect(rows({ calls: [1, 2], next_cursor: '' })).toBe(2);
    expect(rows({ data: { rows: [{ id: 1 }] } })).toBe(1);
    expect(rows({ a: { b: { c: [{ parts: [1, 2] }] } } })).toBe(3);
    expect(rows({ kind: 'rubric', name: 'helpful', spec: { criteria: [{ name: 'tone' }] } })).toBe(0);
    expect(rows({ data: { rows: [] }, total: 0 })).toBe(0);
    expect(rows('text')).toBe(0);
  });
});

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
    // The views are the one list with rows: the presets, which bobr ships and a new project has.
    expect(answers.filter((a) => answered(a) && !KEPT.includes(a.path) && rows(a.body) > 0).map((a) => a.path)).toEqual(['/admin/v1/views']);

    expect(byPath.get('/admin/v1/inbox')!.body).toMatchObject({
      items: [], counts: { open: 0, auto_applied: 0, dismissed: 0 }, next_cursor: '', review_unrouted: 0, review_unrouted_prices: 0,
    });
    expect(byPath.get('/admin/v1/spend')!.body).toMatchObject({ rows: [], total: { calls: 0, cost_usd: 0 } });
    expect(byPath.get('/admin/v1/upstream/stats')!.body).toEqual({ days: 30, kinds: [] });
    const views = (byPath.get('/admin/v1/views')!.body as { views: { name: string; owner: string; updated_at?: string }[] }).views;
    const full = ((await fixtureTransport(demoRoutes())({ method: 'GET', path: '/admin/v1/views', query: new URLSearchParams(), headers: {} })).body);
    expect(views.length).toBeGreaterThan(0);
    expect(views.every((v) => v.owner === '' && v.updated_at === undefined)).toBe(true);
    expect(views.map((v) => v.name)).toContain('cost-by-operation');
    // Nothing a person saved is among them.
    expect(views.map((v) => v.name)).not.toContain('support-costs');
    expect(JSON.parse(full).views.length).toBe(views.length);
    // The project settings are one object: their channels and exporters are the lists two pages draw.
    const settings = byPath.get('/admin/v1/objects/settings/project')!.body as { spec: { observability: Record<string, unknown>; members: object } };
    expect(settings.spec.observability).toMatchObject({ health_channel: 'ops-hook' });
    expect([settings.spec.observability.channels, settings.spec.observability.exporters]).toEqual([{}, {}]);
    expect(Object.keys(settings.spec.members).length).toBeGreaterThan(0);

    // The session and what bobr ships answer as always.
    expect(byPath.get('/admin/v1/me')!.body).toMatchObject({ project: 'demo', name: 'ana@example.com' });
    expect(byPath.get('/admin/v1/status')!.body).toMatchObject({ ready: true, last_change_id: 1, breaker: { failures: 5 } });
    expect(rows(byPath.get('/admin/v1/presets')!.body)).toBeGreaterThan(0);
    expect(rows(byPath.get('/admin/v1/adapters')!.body)).toBeGreaterThan(0);
  });
});

describe('a write in the emptied demo', () => {
  const client = () => {
    const send = fixtureTransport(demoRoutes());
    return async (method: string, path: string, body?: unknown) => {
      const res = await send({ method, path, query: new URLSearchParams(), headers: {}, body: body === undefined ? undefined : JSON.stringify(body) });
      return { status: res.status, body: res.body ? JSON.parse(res.body) as unknown : undefined };
    };
  };
  const names = (body: unknown) => (body as { name: string }[]).map((row) => row.name);

  it('shows the key, the vendor and the view a person makes, and none of the demo\'s', async () => {
    at('?fixture=empty');
    const call = client();
    expect((await call('POST', '/admin/v1/keys', { name: 'first-key', role: 'call' })).status).toBe(201);
    expect(names((await call('GET', '/admin/v1/keys')).body)).toEqual(['first-key']);

    const seeded = (await call('GET', '/admin/v1/objects/vendor/fake-a')).body as { spec: unknown };
    expect((await call('PUT', '/admin/v1/objects/vendor/my-vendor', { spec: seeded.spec })).status).toBe(200);
    expect(names((await call('GET', '/admin/v1/objects/vendor')).body)).toEqual(['my-vendor']);
    expect((await call('GET', '/admin/v1/objects/model')).body).toEqual([]);

    // The presets come first, as before the write: then the one view the person saved.
    const presets = names(((await call('GET', '/admin/v1/views')).body as { views: unknown }).views);
    expect((await call('PUT', '/admin/v1/views/my-view', { page: 'analytics', query: { measures: ['calls'], by: ['vendor'] } })).status).toBe(200);
    expect(names(((await call('GET', '/admin/v1/views')).body as { views: unknown }).views)).toEqual([...presets, 'my-view']);
    expect(presets).toContain('cost-by-operation');
    expect(presets).not.toContain('support-spend-week');
  });

  it('shows the change of a thing just made in its history, and no change of the demo\'s', async () => {
    at('?fixture=empty');
    const send = fixtureTransport(demoRoutes());
    const call = async (method: string, path: string, body?: unknown, query: Record<string, string> = {}) => {
      const res = await send({ method, path, query: new URLSearchParams(query), headers: {}, body: body === undefined ? undefined : JSON.stringify(body) });
      return { status: res.status, body: JSON.parse(res.body) as unknown };
    };
    // Names of this test's own: the demo's store is one for the file, and a second write of the same spec is no change.
    const changes = async (query: Record<string, string> = {}) =>
      ((await call('GET', '/admin/v1/changes', undefined, query)).body as { changes: { id: number; kind: string; name: string }[] }).changes;
    expect(await changes()).toEqual([]);
    const seeded = (await call('GET', '/admin/v1/objects/vendor/fake-a')).body as { spec: unknown };
    const put = (await call('PUT', '/admin/v1/objects/vendor/history-vendor', { spec: seeded.spec })).body as { change: { id: number } };
    // The History tab of the vendor asks for its changes: the one the write answered is there.
    // Newest first, so the change of the write leads. (The demo's registry also invents earlier changes for any name.)
    const history = await changes({ kind: 'vendor', name: 'history-vendor' });
    expect([history[0].id, history[0].kind, history[0].name]).toEqual([put.change.id, 'vendor', 'history-vendor']);
    const named = async (query: Record<string, string> = {}) => [...new Set((await changes(query)).map((c) => `${c.kind} ${c.name}`))].sort();
    // The whole log holds the changes of that vendor and nothing the demo started with.
    expect(await named()).toEqual(['vendor history-vendor']);
    // A dry run writes nothing, so it leaves no row; a write in another collection joins the log, which is of every kind.
    const model = ((await call('GET', '/admin/v1/objects/model/large-1')).body as { spec: unknown }).spec;
    expect((await call('PUT', '/admin/v1/objects/model/dry-model', { spec: model }, { dry_run: 'true' })).status).toBe(200);
    expect(await named()).toEqual(['vendor history-vendor']);
    expect((await call('PUT', '/admin/v1/objects/model/history-model', { spec: model })).status).toBe(200);
    expect(await named()).toEqual(['model history-model', 'vendor history-vendor']);
    expect(await named({ kind: 'vendor', name: 'history-vendor' })).toEqual(['vendor history-vendor']);
    // The history of a thing of the demo that nobody wrote stays empty.
    expect(await changes({ kind: 'vendor', name: 'fake-a' })).toEqual([]);
  });

  // The quickstart waits for the first call of the key it made: the demo's ledger makes one arrive on the third
  // read for that caller (src/screens/calls/fixtures.ts), and the emptied demo lets that call through.
  it('shows the first call of a key a person makes, in the ledger and on its page, and no call of the demo\'s', async () => {
    at('?fixture=empty');
    const send = fixtureTransport(demoRoutes());
    const get = async (path: string, query: Record<string, string> = {}) => {
      const res = await send({ method: 'GET', path, query: new URLSearchParams(query), headers: {} });
      return JSON.parse(res.body) as { calls: { id: string; call_id: string; caller: string }[]; attempts: { id: string }[] };
    };
    const poll = async (caller: string) => (await get('/admin/v1/calls', { q: `caller:${caller}`, limit: '1' })).calls;
    // A caller nobody made a key for gets a call from the demo, which the emptied demo does not show.
    for (let i = 0; i < 4; i++) expect(await poll('no-such-key')).toEqual([]);
    expect((await get('/admin/v1/calls', { limit: '500' })).calls).toEqual([]);

    const made = await send({ method: 'POST', path: '/admin/v1/keys', query: new URLSearchParams(), headers: {}, body: JSON.stringify({ name: 'emptied-first-key', role: 'call' }) });
    expect(made.status).toBe(201);
    expect(await poll('emptied-first-key')).toEqual([]);
    expect(await poll('emptied-first-key')).toEqual([]);
    const [call] = await poll('emptied-first-key');
    expect(call.caller).toBe('emptied-first-key');
    expect((await get('/admin/v1/calls', { limit: '500' })).calls.map((c) => c.id)).toEqual([call.id]);
    expect((await get(`/admin/v1/calls/${call.call_id}`)).attempts.map((a) => a.id)).toEqual([call.id]);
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
