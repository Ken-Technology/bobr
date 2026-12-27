// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import { api, ApiError, setTransport } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { type AlertList, type AlertSpec, chartQuery, type QueryResult } from './alerts';
import { fixtures } from './fixtures';

interface Write { object: ApiObject; change: { version: number; before: unknown; after: unknown; reason: string }; changed?: boolean }

const path = (name: string) => `/admin/v1/objects/alert/${name}`;
const put = (name: string, spec: AlertSpec, expected?: number, dryRun = false) =>
  api.send<Write>('PUT', path(name), { spec, expected_version: expected }, { dryRun });
const names = async () => (await api.get<AlertList>('/admin/v1/alerts')).alerts.map((a) => a.name);
const failure = (p: Promise<unknown>) => p.then(() => undefined, (e: unknown) => e as ApiError);

const SPEC: AlertSpec = { measure: 'error_rate', window: '10m', condition: { op: '>', value: 0.05 } };

beforeAll(() => setTransport(fixtureTransport(fixtures)));

describe('alert writes (fixture)', () => {
  it('lists the alerts as registry objects by name, as the bulk rename drawer reads them', async () => {
    const objects = await api.get<ApiObject[]>('/admin/v1/objects/alert');
    expect(objects.map((o) => o.name)).toEqual([...(await names())].sort());
    expect(objects.every((o) => o.kind === 'alert' && o.version > 0)).toBe(true);
  });

  it('creates a new alert at version 1 with no before, and a dry run writes nothing', async () => {
    const dry = await put('demo-new', SPEC, 0, true);
    expect(dry.object.version).toBe(1);
    expect(await names()).not.toContain('demo-new');
    const res = await put('demo-new', SPEC, 0);
    expect(res.object.version).toBe(1);
    expect(res.change.before).toBeNull();
    expect(res.change.after).toEqual(SPEC);
    expect(await names()).toContain('demo-new');
    // A second create of the same name is a conflict, and a stale edit is too.
    expect((await failure(put('demo-new', SPEC, 0)))?.status).toBe(409);
    expect((await failure(put('demo-new', { ...SPEC, window: '5m' }, 7)))?.status).toBe(409);
  });

  it('keeps the update path: the stored spec as before, the same spec as no change, an unknown name with a version as 404', async () => {
    const stored = await api.get<ApiObject>(path('support-errors'));
    const spec = stored.spec as unknown as AlertSpec;
    const res = await put('support-errors', { ...spec, window: '15m' }, stored.version);
    expect(res.object.version).toBe(stored.version + 1);
    expect(res.change.before).toEqual(spec);
    const same = await put('support-errors', { ...spec, window: '15m' }, stored.version + 1);
    expect(same.changed).toBe(false);
    expect((await failure(put('no-such-alert', SPEC, 3)))?.status).toBe(404);
  });

  it('deletes at the version read, and a stale version is a conflict', async () => {
    await put('demo-gone', SPEC, 0);
    expect((await failure(api.send('DELETE', path('demo-gone'), undefined, { query: { expected_version: 5 } })))?.status).toBe(409);
    await api.send('DELETE', path('demo-gone'), undefined, { query: { expected_version: 1 }, dryRun: true });
    expect(await names()).toContain('demo-gone');
    await api.send('DELETE', path('demo-gone'), undefined, { query: { expected_version: 1 } });
    expect(await names()).not.toContain('demo-gone');
    expect((await failure(api.get(path('demo-gone'))))?.status).toBe(404);
  });
});

describe('the chart query under ?fixture=empty', () => {
  afterEach(() => history.replaceState(null, '', '/'));

  it('answers no rows for a chart one of the demo alerts draws', async () => {
    const all = (await api.get<AlertList>('/admin/v1/alerts')).alerts;
    const spec = all.find((a) => a.name === 'shop-latency')!.spec;
    const q = chartQuery(spec, new Date());
    expect((await api.send<QueryResult>('POST', '/admin/v1/query', q)).rows.length).toBeGreaterThan(0);
    history.replaceState(null, '', '/?fixture=empty');
    expect((await api.send<QueryResult>('POST', '/admin/v1/query', q)).rows).toEqual([]);
  });
});
