// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { ApiObject, ChangeList, ChangeSetDetail, WriteResult } from '../../api/types';
import type { BulkResult } from '../../lib/changeSets';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures } from './fixtures';

const rename = (kind: string, name: string, to: string, o: { dryRun?: boolean; reason?: string } = {}) =>
  api.send<BulkResult>('POST', `/admin/v1/objects/${kind}/${encodeURIComponent(name)}/rename`, { to }, o);
const get = (kind: string, name: string) => api.get<ApiObject>(`/admin/v1/objects/${kind}/${name}`);
type Settings = { model?: string; picks?: { models?: { model: string }[] } };
type Spec = { group?: string; operation?: string; settings?: Settings; variants?: { name: string; settings?: Settings }[] };
const specOf = async (kind: string, name: string) => (await get(kind, name)).spec as Spec;

beforeAll(() => setTransport(fixtureTransport([...changeSetFixtures, ...fixtures])));

describe('POST /admin/v1/objects/{kind}/{name}/rename (fixture)', () => {
  it('previews a model rename with ids 0 and writes nothing', async () => {
    const dry = await rename('model', 'small-2', 'small-3', { dryRun: true });
    expect(dry.change_set).toMatchObject({ id: 0, title: 'Rename model small-2 to small-3', size: 5 });
    expect(dry.changes.map((c) => [c.kind, c.name, c.id])).toEqual([
      ['model', 'small-3', 0], ['operation', 'support.reply', 0], ['operation', 'support.classify', 0], ['operation', 'search.rerank', 0],
      ['override', 'tenant-a.support.classify', 0],
    ]);
    expect(dry.changes[0].renamed_from).toBe('small-2');
    expect((await get('model', 'small-2')).name).toBe('small-2');
    expect((await specOf('operation', 'search.rerank')).settings?.model).toBe('small-2');
  });

  it('moves the object and its history, rewrites every reference, and records one change set', async () => {
    const before = await get('model', 'small-2');
    const res = await rename('model', 'small-2', 'small-3', { reason: 'clearer name' });
    const id = res.change_set!.id;
    expect(id).toBeGreaterThan(0);
    const moved = await get('model', 'small-3');
    expect(moved.version).toBe(before.version + 1);
    expect(moved.spec).toEqual(before.spec);
    await expect(get('model', 'small-2')).rejects.toMatchObject({ status: 404 });
    expect((await specOf('operation', 'search.rerank')).settings?.model).toBe('small-3');
    expect((await specOf('operation', 'support.reply')).settings?.picks?.models).toEqual([{ model: 'small-3' }]);
    expect((await specOf('operation', 'support.classify')).variants?.[1].settings?.model).toBe('small-3');
    expect((await specOf('override', 'tenant-a.support.classify')).settings?.model).toBe('small-3');
    const log = await api.get<ChangeList>('/admin/v1/changes', { kind: 'model', name: 'small-3', limit: 50 });
    expect(log.changes[0]).toMatchObject({ renamed_from: 'small-2', change_set: id, reason: 'clearer name', version: before.version + 1 });
    expect(log.changes.every((c) => c.name === 'small-3')).toBe(true);
    // Version 5 is bobr's own change 41, which took fake-b's lower output price from the catalog.
    expect(log.changes.map((c) => c.version)).toEqual([6, 5, 4, 3, 2, 1]);
    expect((await api.get<ChangeList>('/admin/v1/changes', { kind: 'model', name: 'small-2' })).changes).toEqual([]);
    const set = await api.get<ChangeSetDetail>(`/admin/v1/change-sets/${id}`);
    expect(set.change_set).toMatchObject({ title: 'Rename model small-2 to small-3', size: 5 });
    expect(set.changes.map((c) => c.name)).toEqual(['small-3', 'support.reply', 'support.classify', 'search.rerank', 'tenant-a.support.classify']);
  });

  it('points the overrides of a renamed operation at its new name', async () => {
    const res = await rename('operation', 'support.reply', 'support.answer');
    expect(res.change_set).toMatchObject({ title: 'Rename operation support.reply to support.answer', size: 3 });
    expect(res.changes.map((c) => c.name)).toEqual(['support.answer', 'tenant-7.support.reply', 'tenant-ap.support.reply']);
    expect((await specOf('override', 'tenant-7.support.reply')).operation).toBe('support.answer');
    expect((await specOf('override', 'tenant-ap.support.reply')).operation).toBe('support.answer');
  });

  it('moves the operations of a renamed group; a lone rename makes no change set', async () => {
    const res = await rename('group', 'agents', 'planners');
    expect(res.change_set).toMatchObject({ title: 'Rename group agents to planners', size: 2 });
    expect((await specOf('operation', 'agents.plan')).group).toBe('planners');
    const lone = await rename('operation', 'lead.fit', 'lead.score');
    expect(lone.change_set).toBeNull();
    expect(lone.changes).toEqual([expect.objectContaining({ kind: 'operation', name: 'lead.score', renamed_from: 'lead.fit' })]);
    expect(lone.changes[0].change_set).toBeUndefined();
  });

  it('reverts a rename made alone by renaming it back; a rename made in a set is undone only with its set', async () => {
    // Nothing names search.rerank, so its rename is made alone (support.classify has an override).
    const lone = (await rename('operation', 'search.rerank', 'search.rank')).changes[0];
    expect(lone.change_set).toBeUndefined();
    const back = await api.send<WriteResult>('POST', `/admin/v1/changes/${lone.id}/revert`);
    expect(back.change).toMatchObject({ kind: 'operation', name: 'search.rerank', renamed_from: 'search.rank', revert_of: lone.id, version: lone.version + 1 });
    expect((await get('operation', 'search.rerank')).version).toBe(lone.version + 1);
    await expect(get('operation', 'search.rank')).rejects.toMatchObject({ status: 404 });
    const log = await api.get<ChangeList>('/admin/v1/changes', { kind: 'operation', name: 'search.rerank', limit: 50 });
    // Version 5 is the small-2 rename above, which rewrote its model.
    expect(log.changes.map((c) => c.version)).toEqual([7, 6, 5, 4, 3, 2, 1]);

    const res = await rename('model', 'small-1', 'small-9');
    expect(res.change_set).not.toBeNull();
    const own = res.changes[0];
    await expect(api.send('POST', `/admin/v1/changes/${own.id}/revert`)).rejects.toMatchObject({
      status: 400, message: `change ${own.id} renamed model small-1; undo its change set ${res.change_set!.id} to rename it back`,
    });
    expect((await get('model', 'small-9')).name).toBe('small-9');
  });

  it('refuses what the server refuses, and writes nothing', async () => {
    await expect(rename('vendor', 'fake-a', 'fake-z')).rejects.toMatchObject({
      status: 409, code: 'conflict',
      message: "vendor fake-a holds 2 tenant keys, each sealed to the vendor's name; revoke them, rename the vendor, then add them again under the new name",
    });
    // The server refuses a name in use before it counts the vendor's tenant keys (internal/store/rename.go).
    await expect(rename('vendor', 'fake-a', 'fake-b')).rejects.toMatchObject({ status: 409, code: 'conflict', message: 'vendor fake-b already exists' });
    await expect(rename('override', 'tenant-7.support.reply', 'x')).rejects.toMatchObject({ status: 400, message: 'an override cannot be renamed yet' });
    await expect(rename('operation', 'nothing.here', 'x')).rejects.toMatchObject({ status: 404, message: 'operation nothing.here does not exist' });
    await expect(rename('operation', 'search.embed', 'search.embed')).rejects.toMatchObject({ status: 400, message: 'operation search.embed is already named search.embed' });
    await expect(rename('operation', 'search.embed', 'Search Embed')).rejects.toMatchObject({
      status: 400, message: `operation name "Search Embed" must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`,
    });
    await expect(rename('model', 'large-1', 'mid-1')).rejects.toMatchObject({ status: 409, code: 'conflict', message: 'model mid-1 already exists' });
    expect((await get('operation', 'search.embed')).name).toBe('search.embed');
    expect((await get('model', 'large-1')).name).toBe('large-1');
    expect((await get('vendor', 'fake-a')).name).toBe('fake-a');
  });
});
