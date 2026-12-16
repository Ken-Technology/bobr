// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { api, type ApiError, setTransport } from '../../api/client';
import type { ApiObject, ChangeList, ChangeSetResult, NoChange, WriteResult } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures } from './fixtures';

describe('registry fixtures in a change set', () => {
  it('moves two operations in one set, and each object shows the change', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'operation', name: 'support.classify', patch: { group: 'search' } },
      { kind: 'operation', name: 'agents.plan', patch: { group: 'search' } },
    ] });
    expect(res.change_set?.size).toBe(2);
    const op = await api.get<ApiObject>('/admin/v1/objects/operation/agents.plan');
    expect((op.spec as { group?: string }).group).toBe('search');
    const log = await api.get<ChangeList>('/admin/v1/changes', { kind: 'operation', name: 'agents.plan' });
    expect(log.changes[0].change_set).toBe(res.change_set!.id);
  });

  it('previews a write against the stored version and leaves the store as it was', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const before = await api.get<ApiObject>('/admin/v1/objects/model/small-1');
    const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'model', name: 'small-1', patch: { family: 'tiny' }, expected_version: before.version },
      { kind: 'vendor', name: 'fake-c', patch: { base_url: 'https://fake-c2.example.com/v1' } },
    ] }, { dryRun: true });
    expect(res.changes.map((c) => [c.kind, c.name, c.id, c.version])).toEqual([['model', 'small-1', 0, before.version + 1], ['vendor', 'fake-c', 0, 5]]);
    const after = await api.get<ApiObject>('/admin/v1/objects/model/small-1');
    expect(after).toEqual(before);
  });

  it('writes a patch and a delete through the same store as a single write', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'group', name: 'agents', patch: { owners: ['bo@example.com'] } },
      { kind: 'override', name: 'tenant-7.support.reply', delete: true },
    ] }, { reason: 'tidy' });
    expect(res.changes.map((c) => c.reason)).toEqual(['tidy', 'tidy']);
    const group = await api.get<ApiObject>('/admin/v1/objects/group/agents');
    expect((group.spec as { owners?: string[] }).owners).toEqual(['bo@example.com']);
    await expect(api.get('/admin/v1/objects/override/tenant-7.support.reply')).rejects.toMatchObject({ status: 404 });
  });

  it('leaves the settings object to its own screen\'s fixtures', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    await expect(api.send('POST', '/admin/v1/change-sets', { writes: [{ kind: 'settings', name: 'project', patch: { capture_days: 30 } }] }))
      .rejects.toMatchObject({ status: 400 });
  });

  it('answers a single PUT as before: a dry run writes nothing, a write logs a change outside any set', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const before = await api.get<ApiObject>('/admin/v1/objects/operation/lead.fit');
    const spec = { ...(before.spec as object), group: 'agents' };
    const dry = await api.send<WriteResult>('PUT', '/admin/v1/objects/operation/lead.fit', { spec, expected_version: before.version }, { dryRun: true });
    expect([dry.change.id, dry.change.version, dry.object.version]).toEqual([0, before.version + 1, before.version + 1]);
    expect(await api.get<ApiObject>('/admin/v1/objects/operation/lead.fit')).toEqual(before);
    const res = await api.send<WriteResult>('PUT', '/admin/v1/objects/operation/lead.fit', { spec, expected_version: before.version }, { reason: 'move' });
    expect(res.change.id).toBeGreaterThan(0);
    expect(res.change.change_set).toBeUndefined();
    expect([res.change.reason, res.object.version, (res.object.spec as { group?: string }).group]).toEqual(['move', before.version + 1, 'agents']);
    const log = await api.get<ChangeList>('/admin/v1/changes', { kind: 'operation', name: 'lead.fit' });
    expect(log.changes[0].id).toBe(res.change.id);
    const same = await api.send<NoChange>('PUT', '/admin/v1/objects/operation/lead.fit', { spec, expected_version: before.version + 1 });
    expect(same.changed).toBe(false);
  });

  it("refuses a variant or an override whose model does not serve the operation's type", async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const why = (writes: unknown[]) => api.send('POST', '/admin/v1/change-sets', { writes }, { dryRun: true }).then(() => 'answered', (e: ApiError) => e.message);
    expect(await why([{ kind: 'operation', name: 'lead.fit', patch: { variants: [{ name: 'default', weight: 100 }, { name: 'b', weight: 0, settings: { model: 'mid-1' } }] } }]))
      .toBe('operation lead.fit: model mid-1 does not serve evaluation calls');
    expect(await why([{ kind: 'override', name: 'tenant-a.lead.fit', spec: { tenant: 'tenant-a', operation: 'lead.fit', settings: { model: 'mid-1' } } }]))
      .toBe('operation lead.fit: model mid-1 does not serve evaluation calls');
    expect(await why([{ kind: 'operation', name: 'lead.fit', patch: { settings: { max_tokens: 200 } } }])).toBe('answered');
  });

  it('reads a thinking level a route entry adds, as the server counts levels', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    await api.send('PUT', '/admin/v1/objects/model/entry-levels', { spec: {
      types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/entry-levels', capabilities: { thinking_levels: ['low', 'high'] } }] }],
    } });
    const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'operation', name: 'support.draft', patch: { settings: { model: 'entry-levels', thinking: 'high' } } },
    ] }, { dryRun: true });
    expect(res.warnings.filter((w) => w.name === 'thinking_level')).toEqual([]);
  });
});
