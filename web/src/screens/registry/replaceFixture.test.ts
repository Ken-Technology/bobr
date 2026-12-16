// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';
import { api, ApiError, setTransport } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { changeSetFixtures, sets } from '../../fixtures/changeSets';
import { fixtureTransport } from '../../fixtures/transport';
import type { ReplaceResult } from '../replace/replace';
import { fixtures } from './fixtures';

const replace = (body: unknown, o: { dryRun?: boolean; reason?: string } = {}) => api.send<ReplaceResult>('POST', '/admin/v1/models/replace', body, o);
const refused = (body: unknown) => replace(body, { dryRun: true }).then(() => 'answered', (e: ApiError) => `${e.status} ${e.message}`);
const spec = async (kind: string, name: string) => (await api.get<ApiObject>(`/admin/v1/objects/${kind}/${name}`)).spec as Record<string, never>;

beforeAll(() => setTransport(fixtureTransport([...changeSetFixtures, ...fixtures])));

describe('POST /admin/v1/models/replace (demo fixture)', () => {
  it('lists each place, maps thinking levels, drops a vendor the new model lacks, and writes nothing on a dry run', async () => {
    const res = await replace({ from: ['large-1'], to: 'small-2' }, { dryRun: true });
    expect(res.refs.map((r) => [r.id, r.ticked])).toEqual([
      ['operation/agents.plan#/settings/model', true],
      ['operation/support.reply#/settings/model', true],
    ]);
    const [plan, reply] = res.refs;
    expect([reply.thinking, reply.new_thinking, reply.thinking_note]).toEqual(['medium', 'low', 'medium is not a level of small-2: it will use low']);
    expect([plan.thinking, plan.new_thinking, plan.dropped_vendors]).toEqual(['high', 'low', ['fake-c']]);
    expect(res.warnings).toContainEqual({ name: 'replace', ok: false, advisory: true,
      message: 'operation/agents.plan#/settings/model: small-2 is not routed to fake-c: the vendor order here is now fake-a' });
    expect(res.compare.to).toEqual({ name: 'small-2', exists: true, price_input: 0.4, price_output: 1.6, context_window: 0, thinking_levels: ['none', 'low'], vendors: ['fake-a', 'fake-b'] });
    expect(res.change_set).toMatchObject({ id: 0, size: 2, title: 'Replace large-1 with small-2' });
    expect(res.changes.map((c) => [c.name, (c.after as unknown as { settings: { model: string } }).settings.model])).toEqual([
      ['agents.plan', 'small-2'], ['support.reply', 'small-2'],
    ]);
    expect((await spec('operation', 'support.reply')).settings).toMatchObject({ model: 'large-1', thinking: 'medium' });
  });

  it('ticks nothing for refs: [] and writes nothing', async () => {
    const res = await replace({ from: ['large-1'], to: 'small-2', refs: [] }, { dryRun: true });
    expect(res.refs.every((r) => !r.ticked)).toBe(true);
    expect(res.changes).toEqual([]);
    expect(res.change_set).toBeNull();
  });

  it('lists the operations that follow a group default, unticked', async () => {
    const res = await replace({ from: ['small-1'], to: 'mid-1' }, { dryRun: true });
    expect(res.refs.map((r) => [r.id, r.role, r.ticked])).toEqual([
      ['group/support#/settings/model', 'model', true],
      ['operation/lead.fit#/settings/model', 'follows', false],
      ['operation/support.classify#/settings/model', 'follows', false],
    ]);
    expect(res.refs[0].follows).toEqual(['operation/lead.fit', 'operation/support.classify']);
    expect(res.refs[0].thinking_note).toBe('mid-1 takes no thinking level: thinking is left out here');
    expect(res.refs[1].field).toBe('model, from group support');
    expect(res.changes.map((c) => `${c.kind} ${c.name}`)).toEqual(['group support']);
    expect(res.change_set).toBeNull();
  });

  it('refuses for an operation left out that a moved group would break, and says why on the dry run', async () => {
    const group = 'group/support#/settings/model';
    const want = 'operation/lead.fit#/settings/model: it takes its model from group support, which moves to included-1, and included-1 is ' +
      'routed to none of the vendors it orders: fake-b; leave group support out, or change its vendor order first';
    const dry = await replace({ from: ['small-1'], to: 'included-1', refs: [group] }, { dryRun: true });
    expect(dry.refusal).toBe(want);
    expect(dry.refs.find((r) => r.id === 'operation/lead.fit#/settings/model')?.problem).toBe(want.slice(want.indexOf(': ') + 2));
    expect([dry.change_set, dry.changes]).toEqual([null, []]);
    const err = await replace({ from: ['small-1'], to: 'included-1', refs: [group] }).catch((e: ApiError) => e);
    expect([(err as ApiError).status, (err as ApiError).message]).toEqual([400, want]);
    expect((await replace({ from: ['small-1'], to: 'included-1', refs: [] }, { dryRun: true })).refusal).toBeUndefined();

    // A partial fit: ticked too, the operation keeps the vendors the new model is routed to.
    await api.send('PUT', '/admin/v1/objects/model/small-3', { spec: { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'small-3-b' }] }] } }, { reason: 'test' });
    const op = await api.get<ApiObject>('/admin/v1/objects/operation/support.classify');
    await api.send('PUT', '/admin/v1/objects/operation/support.classify',
      { spec: { ...(op.spec as object), settings: { vendors: ['fake-a', 'fake-b'] } }, expected_version: op.version }, { reason: 'pin vendors' });
    const classify = 'operation/support.classify#/settings/model';
    const left = await replace({ from: ['small-1'], to: 'small-3', refs: [group] }, { dryRun: true });
    expect(left.refusal).toBe(`${classify}: it takes its model from group support, which moves to small-3, and its vendor order names fake-a, ` +
      'which small-3 is not routed to; change it too, so it keeps only the vendors small-3 is routed to, or leave group support out');
    const both = await replace({ from: ['small-1'], to: 'small-3', refs: [group, classify] }, { dryRun: true });
    expect(both.refusal).toBeUndefined();
    expect(both.changes.find((c) => c.name === 'support.classify')?.after).toMatchObject({ settings: { model: 'small-3', vendors: ['fake-b'] } });
  });

  it('refuses what the server refuses', async () => {
    expect(await refused({ from: [], to: 'small-2' })).toBe('400 from is required: the models to replace');
    expect(await refused({ from: ['large-1'], to: '' })).toBe('400 to is required: the model that takes their place');
    expect(await refused({ from: ['nope-9'], to: 'small-2' })).toBe('400 model nope-9 does not exist');
    expect(await refused({ from: ['large-1'], to: 'large-1' })).toBe('400 to must differ from large-1');
    expect(await refused({ from: ['large-1'], to: 'small-2', create: { vendor_models: { 'fake-a': 'x' } } })).toBe('400 model small-2 exists: leave out create');
    expect(await refused({ from: ['small-1'], to: 'small-9', create: { vendor_models: { 'fake-c': 'c-small-9' } } }))
      .toBe('400 create.vendor_models names fake-c, which is not in the route of small-1');
    expect(await refused({ from: ['large-1'], to: 'small-2', refs: ['override/t9#/settings/model'] })).toBe('400 override/t9#/settings/model does not name large-1');
    expect(await refused({ from: ['large-1'], to: 'small-2', thinking: { 'operation/support.reply#/settings/model': 'max' } }))
      .toBe('400 thinking for operation/support.reply#/settings/model: small-2 has no level max; it has none, low');
    expect(await refused({ from: ['large-1'], to: 'small-2', refs: ['operation/agents.plan#/settings/model'], thinking: { 'operation/support.reply#/settings/model': 'low' } }))
      .toBe('400 thinking for operation/support.reply#/settings/model: it is no ticked place that sets a model and its thinking level');
  });

  it('names a place the new model cannot take, refuses the apply while it is ticked, and applies without it', async () => {
    const op = await api.get<ApiObject>('/admin/v1/objects/operation/search.rerank');
    await api.send('PUT', '/admin/v1/objects/operation/search.rerank',
      { spec: { group: 'search', type: 'rerank', settings: { model: 'small-2', vendors: ['fake-b'] } }, expected_version: op.version }, { reason: 'pin a vendor' });
    const dry = await replace({ from: ['small-2'], to: 'embed-1' }, { dryRun: true });
    expect(dry.refs.map((r) => [r.id, r.action, r.problem])).toEqual([
      ['operation/search.rerank#/settings/model', 'swap', 'embed-1 is routed to none of the vendors this setting orders: fake-b'],
      ['operation/support.classify#/variants/1/settings/model', 'swap', undefined],
      ['operation/support.reply#/settings/picks/models/0/model', 'add', undefined],
    ]);
    expect([dry.change_set, dry.changes]).toEqual([null, []]);
    const err = await replace({ from: ['small-2'], to: 'embed-1' }).catch((e: ApiError) => e);
    expect([(err as ApiError).status, (err as ApiError).message])
      .toEqual([400, 'operation/search.rerank#/settings/model: embed-1 is routed to none of the vendors this setting orders: fake-b']);
    const res = await replace({ from: ['small-2'], to: 'embed-1', refs: ['operation/support.reply#/settings/picks/models/0/model'] }, { reason: 'offer embed-1' });
    expect(res.changes.map((c) => `${c.kind} ${c.name}`)).toEqual(['operation support.reply']);
    expect((await spec('operation', 'support.reply')).settings).toMatchObject({ picks: { models: [{ model: 'small-2' }, { model: 'embed-1' }] } });
  });

  it('adds a new model and changes the group in one set, and the set reads back', async () => {
    const res = await replace({ from: ['small-1'], to: 'small-1-1214', create: { vendor_models: { 'fake-b': 'small-1-1214' } } }, { reason: 'newer version' });
    expect(res.created?.name).toBe('small-1-1214');
    expect(res.compare.to.exists).toBe(false);
    expect(res.change_set).toMatchObject({ size: 2, title: 'Replace small-1 with small-1-1214', note: 'newer version' });
    expect(res.change_set!.id).toBeGreaterThan(0);
    expect(sets.get(res.change_set!.id)!.changes.map((c) => `${c.kind} ${c.name}`)).toEqual(['model small-1-1214', 'group support']);
    expect(JSON.stringify(await spec('model', 'small-1-1214'))).toContain('"vendor_model":"small-1-1214"');
    expect((await spec('group', 'support')).settings).toMatchObject({ model: 'small-1-1214' });
  });
});
