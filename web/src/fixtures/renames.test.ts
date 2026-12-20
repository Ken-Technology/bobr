// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it } from 'vitest';
import type { ApiRequest } from '../api/client';
import type { Change, ChangeSet } from '../api/types';
import { sets } from './changeSets';
import { registerRenamer, renameFixtures } from './renames';
import { fixtureTransport } from './transport';

// A fake alert store, renamed one at a time as the alerts fixture does, except that each rename also rewrites one
// object that named the alert, so each answers a set of its own, numbered from 900.
let names: string[] = [];
let written: string[] = [];
let nextSet = 900;
const change = (kind: string, name: string, more: Partial<Change> = {}): Change => ({
  id: 1, project: 'demo', kind, name, version: 2, before: {}, after: {}, reason: '', actor: 'ana@example.com', actor_kind: 'user',
  created_at: '2026-12-15T10:00:00Z', ...more,
}) as Change;
registerRenamer('alert', (req, name) => {
  const to = (JSON.parse(req.body!) as { to: string }).to;
  if (to === 'Bad') return { status: 400, body: { error: { code: 'invalid', message: `alert name "${to}" must be 1-128 characters` } } };
  if (!names.includes(name)) return { status: 404, body: { error: { code: 'not_found', message: `alert ${name} does not exist` } } };
  if (names.includes(to)) return { status: 409, body: { error: { code: 'conflict', message: `alert ${to} already exists` } } };
  const dry = req.query.get('dry_run') === 'true';
  const id = dry ? 0 : nextSet++;
  const set = { id, project: 'demo', title: `Rename alert ${name} to ${to}`, note: '', actor: 'ana@example.com', actor_kind: 'user', size: 2, created_at: '' } as ChangeSet;
  const changes = [change('alert', to, { renamed_from: name }), change('channel', `${name}-hook`)];
  if (!dry) {
    names = names.map((n) => (n === name ? to : n));
    written.push(`${name}->${to}`);
    sets.set(id, { set, changes });
  }
  return { body: { change_set: set, changes, warnings: [] } };
});

const send = fixtureTransport(renameFixtures);
async function post(body: unknown, dry = false) {
  const req: ApiRequest = { method: 'POST', path: '/admin/v1/renames', query: new URLSearchParams(dry ? { dry_run: 'true' } : {}),
    headers: { 'X-Bobr-Reason': 'tidy' }, body: JSON.stringify(body) };
  const res = await send(req);
  return { status: res.status, body: JSON.parse(res.body) };
}
const pairs = (...p: [string, string][]) => ({ kind: 'alert', renames: p.map(([from, to]) => ({ from, to })) });

beforeEach(() => {
  names = ['support-errors', 'support-latency', 'shop-errors'];
  written = [];
});

describe('the demo bulk rename', () => {
  it('renames through each kind fixture, as one set titled as the server titles it', async () => {
    const before = new Set(sets.keys());
    const dry = await post(pairs(['support-errors', 'help-errors'], ['support-latency', 'help-latency']), true);
    expect(dry.status).toBe(200);
    expect(dry.body.change_set).toMatchObject({ id: 0, title: 'Rename 2 alerts' });
    expect(written).toEqual([]);

    const res = await post(pairs(['support-errors', 'help-errors'], ['support-latency', 'help-latency']));
    expect(res.status).toBe(200);
    expect(written).toEqual(['support-errors->help-errors', 'support-latency->help-latency']);
    const { id } = res.body.change_set as ChangeSet;
    expect(res.body.change_set).toMatchObject({ title: 'Rename 2 alerts', note: 'tidy', size: 4 });
    // The renames first, in order, then the rest by kind and name; every change in the one set.
    expect((res.body.changes as Change[]).map((c) => `${c.kind} ${c.name}`)).toEqual([
      'alert help-errors', 'alert help-latency', 'channel support-errors-hook', 'channel support-latency-hook',
    ]);
    expect((res.body.changes as Change[]).every((c) => c.change_set === id)).toBe(true);
    // Each rename's own set gave way to the one set.
    expect([...sets.keys()].filter((k) => !before.has(k))).toEqual([id]);
    expect(sets.get(id)!.changes).toHaveLength(4);
  });

  it('keeps the one-object title for one pair', async () => {
    const res = await post(pairs(['support-errors', 'help-errors']), true);
    expect(res.body.change_set.title).toBe('Rename alert support-errors to help-errors');
  });

  it('refuses the list whole when one rename is refused, and writes nothing', async () => {
    let res = await post(pairs(['support-errors', 'help-errors'], ['support-latency', 'Bad']));
    expect(res).toEqual({ status: 400, body: { error: { code: 'invalid', message: 'renaming alert support-latency to "Bad": alert name "Bad" must be 1-128 characters' } } });
    res = await post(pairs(['support-errors', 'help-errors'], ['support-latency', 'shop-errors']));
    expect(res).toEqual({ status: 409, body: { error: { code: 'conflict', message: 'alert shop-errors already exists' } } });
    res = await post(pairs(['support-errors', 'help-errors'], ['nope', 'x']));
    expect(res.status).toBe(404);
    expect(written).toEqual([]);
  });

  it('refuses a list the server refuses before reading anything', async () => {
    const message = async (body: unknown) => (await post(body)).body.error.message as string;
    expect(await message({ renames: [] })).toBe('kind is required: the kind of every object renamed');
    expect(await message({ kind: 'override', renames: [] })).toBe('an override cannot be renamed yet');
    expect(await message({ kind: 'alert', renames: [] })).toBe('renames is required: one or more {from, to} pairs');
    expect(await message(pairs(...Array.from({ length: 201 }, (_, i): [string, string] => [`a-${i}`, `b-${i}`]))))
      .toBe('renames holds 201 pairs; rename at most 200 at once');
    expect(await message(pairs(['support-errors', 'a'], ['support-errors', 'b']))).toBe('alert support-errors is renamed twice');
    expect(await message(pairs(['support-errors', 'a'], ['support-latency', 'a'])))
      .toBe('alert support-errors and alert support-latency would both be named a');
    expect(await message(pairs(['support-errors', 'support-latency'], ['support-latency', 'b'])))
      .toBe('alert support-errors would be named support-latency, which another rename moves away: rename in two steps');
    expect(written).toEqual([]);
  });
});
