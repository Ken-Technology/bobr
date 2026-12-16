// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { ApiObject, ModelSpec } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { fixtureTransport } from '../../fixtures/transport';
import type { BulkResult } from '../../lib/changeSets';
import { fixtures } from './fixtures';
import { specOf } from './registry';
import { withVendorRemoved } from './routeBulk';

const large = async () => (await api.get<ApiObject[]>('/admin/v1/objects/model')).find((o) => o.name === 'large-1')!;
const without = async (vendor: string) => {
  const o = await large();
  return { writes: [{ kind: 'model', name: 'large-1', spec: withVendorRemoved(specOf<ModelSpec>(o), vendor), expected_version: o.version }] };
};

describe('demo: changing the vendors of models in a change set', () => {
  it('refuses to take out a vendor an operation still orders, and writes nothing', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const err = await api.send('POST', '/admin/v1/change-sets', await without('fake-c'), { dryRun: true }).catch((e: unknown) => e);
    expect(err).toMatchObject({ status: 400, code: 'invalid', message: 'operation agents.plan: vendors names fake-c, which is not in the route of model large-1' });
    expect(JSON.stringify((await large()).spec)).toContain('fake-c');
  });

  it('takes out a vendor nothing orders', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const res = await api.send<BulkResult>('POST', '/admin/v1/change-sets', await without('fake-b'));
    expect(res.changes.map((c) => c.name)).toEqual(['large-1']);
    expect(JSON.stringify((await large()).spec)).not.toContain('fake-b');
  });

  it('still writes a model whose route keeps every vendor an operation orders', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const o = await large();
    const spec = { ...specOf<ModelSpec>(o), price: { input: 4, output: 16 } };
    const res = await api.send<BulkResult>('POST', '/admin/v1/change-sets', { writes: [{ kind: 'model', name: 'large-1', spec, expected_version: o.version }] });
    expect(res.changes.map((c) => c.name)).toEqual(['large-1']);
  });

  it('still refuses to delete a model an operation uses with the 409 it gave before', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const err = await api.send('POST', '/admin/v1/change-sets', { writes: [{ kind: 'model', name: 'large-1', delete: true }] }, { dryRun: true })
      .catch((e: unknown) => e);
    expect(err).toMatchObject({ status: 409, code: 'conflict' });
    expect((err as Error).message).toMatch(/^model large-1 is still used by .*operation agents\.plan/);
  });

  it('takes out a vendor an operation orders when the same set drops the order', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const op = (await api.get<ApiObject[]>('/admin/v1/objects/operation')).find((o) => o.name === 'agents.plan')!;
    const spec = specOf<{ settings: Record<string, unknown> }>(op);
    const { vendors: _gone, ...settings } = spec.settings;
    const body = await without('fake-c');
    body.writes.push({ kind: 'operation', name: 'agents.plan', spec: { ...spec, settings } as never, expected_version: op.version });
    const res = await api.send<BulkResult>('POST', '/admin/v1/change-sets', body);
    expect(res.changes.map((c) => c.name)).toEqual(['large-1', 'agents.plan']);
  });
});
