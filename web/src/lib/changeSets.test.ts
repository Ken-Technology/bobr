// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { renderHook, waitFor } from '@testing-library/react';
import { type ApiRequest, setTransport } from '../api/client';
import type { ApiObject } from '../api/types';
import { fixtureTransport } from '../fixtures/transport';
import { deleteWrite, getChangeSet, historyHref, howMany, patchWrite, sendWrites, specWrite } from './changeSets';
import { useObjects } from './objects';

const OP = { project: 'demo', kind: 'operation', name: 'support.reply', version: 4, spec: { group: 'support' } } as unknown as ApiObject;

describe('change-set client', () => {
  let seen: ApiRequest[] = [];
  afterEach(() => { seen = []; });

  it('builds writes pinned to the version read', () => {
    expect(specWrite(OP, { group: 'search' })).toEqual({ kind: 'operation', name: 'support.reply', spec: { group: 'search' }, expected_version: 4 });
    expect(patchWrite(OP, { group: 'search' })).toEqual({ kind: 'operation', name: 'support.reply', patch: { group: 'search' }, expected_version: 4 });
    expect(deleteWrite(OP)).toEqual({ kind: 'operation', name: 'support.reply', delete: true, expected_version: 4 });
  });

  it('sends the title, the dry run and the note, and leaves an empty note out', async () => {
    setTransport(fixtureTransport([{ method: 'POST', path: '/admin/v1/change-sets', reply: (req) => {
      seen.push(req);
      return { body: { change_set: null, changes: [], unchanged: [], warnings: [] } };
    } }]));
    const send = sendWrites([patchWrite(OP, { group: 'search' })], 'Move 1 operation to search');
    await send({ dryRun: true });
    await send({ dryRun: false, reason: 'tidy groups' });
    await send({ dryRun: false });
    expect(seen.map((r) => r.query.get('dry_run'))).toEqual(['true', null, null]);
    expect(seen.map((r) => r.headers['X-Bobr-Reason'])).toEqual([undefined, 'tidy groups', undefined]);
    expect(JSON.parse(seen[0].body!)).toEqual({ title: 'Move 1 operation to search', writes: [{ kind: 'operation', name: 'support.reply', patch: { group: 'search' }, expected_version: 4 }] });
  });

  it('counts a title that is a function by the dry run\'s changes on an apply, else by the writes', async () => {
    setTransport(fixtureTransport([{ method: 'POST', path: '/admin/v1/change-sets', reply: (req) => {
      seen.push(req);
      return { body: { change_set: null, changes: [], unchanged: [], warnings: [] } };
    } }]));
    const send = sendWrites([patchWrite(OP, { group: 'search' }), deleteWrite({ ...OP, name: 'support.classify' })],
      (n) => `Move ${howMany(n, 'operation')} to search`);
    await send({ dryRun: true });
    await send({ dryRun: false, changes: 1 });
    expect(seen.map((r) => (JSON.parse(r.body!) as { title: string }).title)).toEqual(['Move 2 operations to search', 'Move 1 operation to search']);
    expect(seen[1].query.get('changes')).toBeNull();
  });

  it('leaves the title out when none is given', async () => {
    setTransport(fixtureTransport([{ method: 'POST', path: '/admin/v1/change-sets', reply: (req) => {
      seen.push(req);
      return { body: { change_set: null, changes: [], unchanged: [], warnings: [] } };
    } }]));
    await sendWrites([deleteWrite(OP)])({ dryRun: true });
    expect(JSON.parse(seen[0].body!)).toEqual({ writes: [{ kind: 'operation', name: 'support.reply', delete: true, expected_version: 4 }] });
  });

  it('reads a set back by its id', async () => {
    setTransport(fixtureTransport([{ method: 'GET', path: /^\/admin\/v1\/change-sets\/(\d+)$/, reply: (req, m) => {
      seen.push(req);
      return { body: { change_set: { id: Number(m![1]) }, changes: [] } };
    } }]));
    const back = await getChangeSet(12);
    expect(back.change_set.id).toBe(12);
    expect(seen[0].path).toBe('/admin/v1/change-sets/12');
  });

  it('reads each written kind\'s shared list again after a real write, not after a dry run, and no other', async () => {
    const reads: string[] = [];
    setTransport(fixtureTransport([
      { method: 'GET', path: /^\/admin\/v1\/objects\/[a-z]+$/, reply: (req) => { reads.push(req.path); return { body: [] }; } },
      { method: 'POST', path: '/admin/v1/change-sets', reply: () => ({ body: { change_set: null, changes: [], unchanged: [], warnings: [] } }) },
    ]));
    const ops = renderHook(() => useObjects('operation'));
    const models = renderHook(() => useObjects('model'));
    await waitFor(() => expect(reads).toHaveLength(2));
    const send = sendWrites([patchWrite(OP, { group: 'search' })]);
    await send({ dryRun: true });
    expect(reads).toHaveLength(2);
    await send({ dryRun: false });
    await waitFor(() => expect(reads.slice(2)).toEqual(['/admin/v1/objects/operation']));
    ops.unmount();
    models.unmount();
  });

  it('counts with the right word', () => {
    expect(howMany(1, 'operation')).toBe('1 operation');
    expect(howMany(1204, 'operation')).toBe('1,204 operations');
    expect(howMany(2, 'family', 'families')).toBe('2 families');
    expect(howMany(0, 'operation')).toBe('0 operations');
  });
});

describe('historyHref', () => {
  it('links Settings > History, one set opened, or the changes bobr made itself', () => {
    expect(historyHref()).toBe('#/history');
    expect(historyHref({ set: 12 })).toBe('#/history?set=12');
    expect(historyHref({ actor: 'upstream' })).toBe('#/history?actor=upstream');
  });
});
