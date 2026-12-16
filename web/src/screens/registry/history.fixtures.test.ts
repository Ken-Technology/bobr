// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { ApiObject, Change, ChangeList, ChangeSetResult } from '../../api/types';
import { changeSetFixtures, sets } from '../../fixtures/changeSets';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures } from './fixtures';

const move = (names: string[], group: string) => api.send<ChangeSetResult>('POST', '/admin/v1/change-sets',
  { title: `Move ${names.length} operations to ${group}`, writes: names.map((name) => ({ kind: 'operation', name, patch: { group } })) }, { reason: 'tidy groups' });
const undo = (id: number, o: { dryRun?: boolean; force?: boolean; reason?: string } = {}) => api.send<ChangeSetResult>('POST', `/admin/v1/change-sets/${id}/revert`,
  undefined, { dryRun: o.dryRun, reason: o.reason, query: o.force ? { force: true } : undefined });
const groupOf = async (name: string) => ((await api.get<ApiObject>(`/admin/v1/objects/operation/${name}`)).spec as { group?: string }).group;
const list = (query: Record<string, string | number>) => api.get<ChangeList>('/admin/v1/changes', query);

beforeAll(() => setTransport(fixtureTransport([...changeSetFixtures, ...fixtures])));

describe('GET /admin/v1/changes with no name (fixture)', () => {
  it("lists every object's changes newest first, a set once with collapse=sets, and one set with change_set", async () => {
    const id = (await move(['search.embed', 'search.rerank'], 'agents')).change_set!.id;
    const all = await list({ limit: 500 });
    expect(all.change_sets).toBeUndefined();
    expect(all.changes.slice(0, 2).map((c) => c.change_set)).toEqual([id, id]);
    const objects = new Set(all.changes.map((c) => `${c.kind} ${c.name}`));
    for (const o of ['operation support.reply', 'model large-1', 'vendor fake-a', 'group support']) expect(objects.has(o)).toBe(true);
    const times = all.changes.map((c) => c.created_at);
    expect([...times].sort().reverse()).toEqual(times);
    const collapsed = await list({ collapse: 'sets', limit: 500 });
    expect(collapsed.changes.filter((c) => c.change_set === id)).toHaveLength(1);
    expect(collapsed.changes).toHaveLength(all.changes.length - 1);
    expect(collapsed.change_sets).toEqual([expect.objectContaining({ id, title: 'Move 2 operations to agents', size: 2 })]);
    const one = await list({ change_set: id });
    expect(one.changes.map((c) => c.name).sort()).toEqual(['search.embed', 'search.rerank']);
    expect(one.change_sets?.map((s) => s.id)).toEqual([id]);
    const models = await list({ kind: 'model', limit: 500 });
    expect(models.changes.length).toBeGreaterThan(0);
    expect(models.changes.every((c) => c.kind === 'model')).toBe(true);
  });
});

describe('POST /admin/v1/change-sets/{id}/revert (fixture)', () => {
  it('previews the undo, then puts every object back as one new set', async () => {
    const id = (await move(['support.classify', 'agents.plan'], 'search')).change_set!.id;
    const dry = await undo(id, { dryRun: true });
    expect(dry.change_set).toMatchObject({ id: 0, title: 'Undo: Move 2 operations to search', revert_of: id, size: 2 });
    expect(dry.changes.map((c) => [c.name, (c.after as unknown as { group: string }).group])).toEqual([['support.classify', 'support'], ['agents.plan', 'agents']]);
    expect(await groupOf('agents.plan')).toBe('search');
    const res = await undo(id, { reason: 'wrong group' });
    expect(res.change_set).toMatchObject({ title: 'Undo: Move 2 operations to search', revert_of: id, note: 'wrong group', size: 2 });
    expect(res.change_set!.id).toBeGreaterThan(id);
    expect(await groupOf('support.classify')).toBe('support');
    expect(await groupOf('agents.plan')).toBe('agents');
    const back = await list({ kind: 'operation', name: 'agents.plan', limit: 1 });
    expect(back.changes[0]).toMatchObject({ change_set: res.change_set!.id, reason: 'wrong group', revert_of: sets.get(id)!.changes[1].id });
  });

  it('refuses when an object changed after the set; force undoes it anyway; a second undo finds nothing to do', async () => {
    const was = await groupOf('lead.fit');
    const id = (await move(['lead.fit', 'support.reply'], 'agents')).change_set!.id;
    const lead = await api.get<ApiObject>('/admin/v1/objects/operation/lead.fit');
    await api.send('PUT', '/admin/v1/objects/operation/lead.fit', { spec: { ...(lead.spec as object), group: 'search' } }, { reason: 'later edit' });
    await expect(undo(id, { dryRun: true })).rejects.toMatchObject({
      status: 409, code: 'conflict',
      message: `change set ${id} cannot be undone as it is: operation lead.fit changed after it (now version ${lead.version + 1}). Undo with force=true to write their state from before the set anyway.`,
    });
    expect(await groupOf('support.reply')).toBe('agents');
    const res = await undo(id, { force: true });
    expect(res.changes).toHaveLength(2);
    expect(await groupOf('lead.fit')).toBe(was);
    expect(await groupOf('support.reply')).toBe('support');
    const again = await undo(id, { dryRun: true, force: true });
    expect(again.changes).toEqual([]);
    expect(again.unchanged).toEqual(['operation lead.fit', 'operation support.reply']);
  });

  it('refuses a set that holds a key change, and a set that does not exist', async () => {
    const now = '2026-12-15T10:00:00Z';
    sets.set(990, {
      set: { id: 990, project: 'demo', title: 'Set the role of 2 keys', note: '', actor: 'ana@example.com', actor_kind: 'user', size: 2, created_at: now },
      changes: ['ci-bot', 'ci-runner'].map((name, i) => ({ id: 991 + i, project: 'demo', kind: 'key', name, version: 2, before: null, after: null,
        reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: now, change_set: 990 }) as Change),
    });
    await expect(undo(990, { dryRun: true })).rejects.toMatchObject({ status: 400, message: 'change set 990 cannot be undone: it holds a key change, which cannot be reverted' });
    await expect(undo(99999, { dryRun: true })).rejects.toMatchObject({ status: 404, message: 'change set 99999 does not exist' });
  });
});

describe('GET /admin/v1/changes for one object (fixture), as before', () => {
  it("answers that object's changes only, newest first, with no change_sets key, a set's change included", async () => {
    const id = (await move(['search.embed', 'search.rerank'], 'support')).change_set!.id;
    const one = await list({ kind: 'operation', name: 'search.rerank', limit: 50 });
    expect(Object.keys(one).sort()).toEqual(['changes', 'next_cursor']);
    expect(one.changes.every((c) => c.kind === 'operation' && c.name === 'search.rerank')).toBe(true);
    expect(one.changes[0].change_set).toBe(id);
    expect(one.changes.map((c) => c.version)).toEqual([...one.changes.map((c) => c.version)].sort((a, b) => b - a));
    const page = await list({ kind: 'operation', name: 'search.rerank', limit: 2 });
    expect(page.changes).toEqual(one.changes.slice(0, 2));
    expect(page.next_cursor).toBe(one.changes.length > 2 ? '2' : '');
  });
});
