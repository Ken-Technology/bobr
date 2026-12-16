// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it } from 'vitest';
import { ApiError, api, setTransport } from '../api/client';
import type { Change, ChangeSetDetail, ChangeSetResult } from '../api/types';
import { changeSetFixtures, mergePatch, registerSetCheck, registerSetGuard, registerSetKind, sets, writeSetKind } from './changeSets';
import { fixtureTransport } from './transport';

// A toy kind with its own store, as a screen's fixtures keep one.
const groups = new Map<string, { version: number; spec: unknown }>();
let id = 500;
registerSetKind('group', {
  get: (name) => groups.get(name),
  write: (name, spec, meta) => {
    const cur = groups.get(name);
    const c = { id: id++, project: 'demo', kind: 'group', name, version: (cur?.version ?? 0) + 1, before: cur?.spec ?? null, after: spec,
      reason: meta.reason, actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-12-15T10:00:00Z',
      ...(meta.changeSet ? { change_set: meta.changeSet } : {}) } as Change;
    if (spec === null) groups.delete(name);
    else groups.set(name, { version: c.version, spec });
    return c;
  },
});
registerSetCheck((changes) => changes.some((c) => c.name === 'warned')
  ? [{ name: 'thinking_level', ok: false, advisory: true, message: 'group warned asks for thinking max, but model small-1 has only low, medium and high: it is sent high' }] : []);

registerSetGuard((plan) => (plan.some((w) => w.kind === 'group' && w.name === 'held' && w.after === null)
  ? { status: 409, code: 'conflict', message: 'group held is still used by operation support.reply' } : undefined));

const post = (body: unknown, o: { dryRun?: boolean; reason?: string } = {}) => api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', body, o);

beforeEach(() => {
  groups.clear();
  groups.set('support', { version: 3, spec: { owners: ['ana@example.com'], settings: { model: 'large-1', thinking: 'medium' } } });
  groups.set('search', { version: 1, spec: { owners: [] } });
  setTransport(fixtureTransport(changeSetFixtures));
});

describe('mergePatch', () => {
  it('follows RFC 7396', () => {
    expect(mergePatch({ a: 1, b: { c: 2, d: 3 } }, { b: { c: null, e: 4 }, f: [1] })).toEqual({ a: 1, b: { d: 3, e: 4 }, f: [1] });
    expect(mergePatch({ a: 1 }, null)).toBeNull();
    expect(mergePatch('x', { a: 1 })).toEqual({ a: 1 });
  });

  it('leaves the target as it was', () => {
    const target = { a: { b: 1 } };
    mergePatch(target, { a: { b: 2 } });
    expect(target).toEqual({ a: { b: 1 } });
  });
});

describe('POST /admin/v1/change-sets (fixture)', () => {
  it('writes every object as one set, and the set reads back', async () => {
    const res = await post({ title: 'Clear the model of 2 groups', writes: [
      { kind: 'group', name: 'support', patch: { settings: { model: null } }, expected_version: 3 },
      { kind: 'group', name: 'search', spec: { owners: ['bo@example.com'] } },
    ] }, { reason: 'tidy' });
    expect(res.change_set?.id).toBeGreaterThan(0);
    expect(res.change_set?.title).toBe('Clear the model of 2 groups');
    expect(res.change_set?.note).toBe('tidy');
    expect(res.changes.map((c) => c.change_set)).toEqual([res.change_set!.id, res.change_set!.id]);
    expect(res.changes.map((c) => c.reason)).toEqual(['tidy', 'tidy']);
    expect(groups.get('support')!.spec).toEqual({ owners: ['ana@example.com'], settings: { thinking: 'medium' } });
    expect(sets.get(res.change_set!.id)!.changes).toHaveLength(2);
    const back = await api.get<ChangeSetDetail>(`/admin/v1/change-sets/${res.change_set!.id}`);
    expect(back.changes.map((c) => c.name)).toEqual(['support', 'search']);
  });

  it('writes nothing on a dry run, and answers with ids 0', async () => {
    const res = await post({ writes: [
      { kind: 'group', name: 'support', delete: true },
      { kind: 'group', name: 'search', patch: { owners: ['bo@example.com'] } },
    ] }, { dryRun: true });
    expect(res.change_set?.id).toBe(0);
    expect(res.change_set?.title).toBe('Edit 2 groups');
    expect(res.changes.map((c) => c.id)).toEqual([0, 0]);
    expect(res.changes[0].after).toBeNull();
    expect(groups.has('support')).toBe(true);
    expect(groups.get('search')!.spec).toEqual({ owners: [] });
  });

  it('titles a set by what it does, as the server does', async () => {
    const del = await post({ writes: [{ kind: 'group', name: 'support', delete: true }, { kind: 'group', name: 'search', delete: true }] }, { dryRun: true });
    expect(del.change_set?.title).toBe('Delete 2 groups');
    const add = await post({ writes: [{ kind: 'group', name: 'new-1', spec: {} }, { kind: 'group', name: 'new-2', spec: {} }] }, { dryRun: true });
    expect(add.change_set?.title).toBe('Add 2 groups');
  });

  it('makes no set for one change, and lists what was already as asked', async () => {
    const res = await post({ writes: [
      { kind: 'group', name: 'support', patch: { owners: ['ana@example.com'] } },
      { kind: 'group', name: 'search', patch: { owners: ['bo@example.com'] } },
    ] });
    expect(res.change_set).toBeNull();
    expect(res.changes).toHaveLength(1);
    expect(res.changes[0].change_set).toBeUndefined();
    expect(res.unchanged).toEqual(['group support']);
  });

  it('refuses the whole set on a stale version, as the server words it, and writes none of it', async () => {
    const err = await post({ writes: [
      { kind: 'group', name: 'search', patch: { owners: ['bo@example.com'] } },
      { kind: 'group', name: 'support', patch: { owners: [] }, expected_version: 2 },
    ] }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).status).toBe(409);
    expect((err as ApiError).code).toBe('conflict');
    expect((err as ApiError).message).toBe('group support is at version 3; the write expected version 2');
    expect(groups.get('search')!.spec).toEqual({ owners: [] });
    await expect(post({ writes: [{ kind: 'group', name: 'search', spec: {}, expected_version: 0 }] }))
      .rejects.toMatchObject({ status: 409, message: 'group search already exists, at version 1; the write expected version 0' });
  });

  it('refuses a patch of a missing object, a write with two bodies, a name written twice, and an unknown kind', async () => {
    await expect(post({ writes: [{ kind: 'group', name: 'gone', patch: {} }] })).rejects.toMatchObject({ status: 404, message: 'group gone does not exist' });
    await expect(post({ writes: [{ kind: 'group', name: 'gone', delete: true }] })).rejects.toMatchObject({ status: 404, message: 'group gone does not exist' });
    await expect(post({ writes: [{ kind: 'group', name: 'search', spec: {}, delete: true }] })).rejects.toMatchObject({ status: 400 });
    await expect(post({ writes: [{ kind: 'group', name: 'search', spec: {} }, { kind: 'group', name: 'search', delete: true }] }))
      .rejects.toMatchObject({ status: 400, message: 'group search is written twice' });
    await expect(post({ writes: [{ kind: 'nothing', name: 'x', spec: {} }] })).rejects.toMatchObject({ status: 400 });
    await expect(post({ writes: [] })).rejects.toMatchObject({ status: 400 });
  });

  it('passes on the warnings a screen registered', async () => {
    groups.set('warned', { version: 1, spec: {} });
    const res = await post({ writes: [{ kind: 'group', name: 'warned', patch: { settings: { thinking: 'max' } } }] }, { dryRun: true });
    expect(res.warnings).toEqual([expect.objectContaining({ name: 'thinking_level', ok: false })]);
  });

  it('refuses the whole set when a registered guard answers, on a dry run too, and writes none of it', async () => {
    groups.set('held', { version: 1, spec: {} });
    for (const dryRun of [true, false]) {
      const err = await post({ writes: [
        { kind: 'group', name: 'search', patch: { owners: ['bo@example.com'] } },
        { kind: 'group', name: 'held', delete: true },
      ] }, { dryRun }).catch((e: unknown) => e);
      expect(err).toMatchObject({ status: 409, code: 'conflict', message: 'group held is still used by operation support.reply' });
    }
    expect(groups.get('search')!.spec).toEqual({ owners: [] });
    expect(groups.has('held')).toBe(true);
  });

  it('answers 404 for a set that does not exist', async () => {
    await expect(api.get('/admin/v1/change-sets/99999')).rejects.toMatchObject({ status: 404, message: 'change set 99999 does not exist' });
  });
});

describe('POST /admin/v1/change-sets/{id}/revert (fixture)', () => {
  const undo = (id: number, o: { dryRun?: boolean; force?: boolean } = {}) =>
    api.send<ChangeSetResult>('POST', `/admin/v1/change-sets/${id}/revert`, {}, { dryRun: o.dryRun, query: o.force ? { force: true } : undefined });
  const twoGroups = () => post({ writes: [
    { kind: 'group', name: 'support', patch: { owners: ['bo@example.com'] } },
    { kind: 'group', name: 'search', patch: { owners: ['bo@example.com'] } },
  ] });

  it('makes a set of one when it writes one object back, and marks the set undone', async () => {
    const a = await twoGroups();
    // search goes back to its state before the set by hand, so only support is left to write.
    await post({ writes: [{ kind: 'group', name: 'search', patch: { owners: [] } }] });
    const dry = await undo(a.change_set!.id, { dryRun: true, force: true });
    expect(dry.change_set).toMatchObject({ id: 0, size: 1, revert_of: a.change_set!.id, title: 'Undo: Edit 2 groups' });
    expect(sets.get(a.change_set!.id)!.set.undone_by).toBeUndefined();
    const res = await undo(a.change_set!.id, { force: true });
    expect(res.change_set).toMatchObject({ size: 1, revert_of: a.change_set!.id });
    expect(res.changes.map((c) => [c.name, c.change_set])).toEqual([['support', res.change_set!.id]]);
    expect(res.unchanged).toEqual(['group search']);
    const back = await api.get<ChangeSetDetail>(`/admin/v1/change-sets/${a.change_set!.id}`);
    expect(back.change_set.undone_by).toBe(res.change_set!.id);
    expect(groups.get('support')!.spec).toMatchObject({ owners: ['ana@example.com'] });
  });

  it('makes no set and marks nothing when every object is already as it was', async () => {
    const a = await twoGroups();
    await post({ writes: [
      { kind: 'group', name: 'support', patch: { owners: ['ana@example.com'] } },
      { kind: 'group', name: 'search', patch: { owners: [] } },
    ] });
    const before = sets.size;
    const res = await undo(a.change_set!.id, { force: true });
    expect(res.change_set).toBeNull();
    expect(res.changes).toEqual([]);
    expect(sets.size).toBe(before);
    expect(sets.get(a.change_set!.id)!.set.undone_by).toBeUndefined();
  });
});

describe('writeSetKind', () => {
  it('writes two or more objects as one kept set that an undo finds', async () => {
    const { set, changes } = writeSetKind('Apply 2 inbox items', 'from the inbox', [
      { kind: 'group', name: 'support', spec: { owners: [] } },
      { kind: 'group', name: 'new-one', spec: { owners: [] }, reason: 'its own reason' },
    ]);
    expect(set).toMatchObject({ title: 'Apply 2 inbox items', note: 'from the inbox', size: 2, actor: 'ana@example.com', actor_kind: 'user' });
    expect(changes.map((c) => [c.name, c.reason, c.change_set])).toEqual([['support', 'from the inbox', set!.id], ['new-one', 'its own reason', set!.id]]);
    expect(sets.get(set!.id)!.changes).toEqual(changes);
    const res = await api.send<ChangeSetResult>('POST', `/admin/v1/change-sets/${set!.id}/revert`, {});
    expect(res.change_set).toMatchObject({ size: 2, revert_of: set!.id });
    expect(groups.has('new-one')).toBe(false);
  });

  it('writes one object with no set', () => {
    const before = sets.size;
    const { set, changes } = writeSetKind('Apply 1 inbox item', 'note', [{ kind: 'group', name: 'search', spec: { owners: ['bo@example.com'] } }]);
    expect(set).toBeNull();
    expect(changes[0]).toMatchObject({ name: 'search', version: 2, reason: 'note' });
    expect(changes[0].change_set).toBeUndefined();
    expect(sets.size).toBe(before);
  });
});
