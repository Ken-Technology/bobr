// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';
import { api, ApiError, setTransport } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { changeSetFixtures, sets, setKindObject } from '../../fixtures/changeSets';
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
      ['budget/new-one#/match/model/0', true],
      ['family/locked-swift#/current', true],
      ['family/swift#/current', true],
      ['operation/agents.plan#/settings/model', true],
      ['operation/support.reply#/settings/model', true],
    ]);
    const plan = res.refs.find((r) => r.name === 'agents.plan')!;
    const reply = res.refs.find((r) => r.name === 'support.reply')!;
    expect([reply.thinking, reply.new_thinking, reply.thinking_note]).toEqual(['medium', 'low', 'medium is not a level of small-2: it will use low']);
    expect([plan.thinking, plan.new_thinking, plan.dropped_vendors]).toEqual(['max', 'low', ['fake-c']]);
    expect(res.warnings).toContainEqual({ name: 'replace', ok: false, advisory: true,
      message: 'operation/agents.plan#/settings/model: small-2 is not routed to fake-c: the vendor order here is now fake-a' });
    // fake-a bills small-2's own price; fake-b bills the lower output price bobr applied at its entry.
    expect(res.compare.to).toEqual({ name: 'small-2', exists: true, price_input: 0.4, price_output: 1.2,
      prices: [{ input: 0.4, output: 1.6, reasoning: 2 }, { input: 0.4, output: 1.2, source: 'catalog' }],
      context_window: 0, thinking_levels: ['none', 'low'], vendors: ['fake-a', 'fake-b'], tiers: [['fake-a', 'fake-b']] });
    // Five places, four writes: budget new-one matches small-2 already, so adding it writes nothing.
    expect(res.change_set).toMatchObject({ id: 0, size: 4, title: 'Replace large-1 with small-2' });
    expect(res.changes.filter((c) => c.kind === 'operation').map((c) => [c.name, (c.after as unknown as { settings: { model: string } }).settings.model])).toEqual([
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
      ['budget/tenant-cap#/switch_to', 'budget_switch_to', true],
      ['group/support#/settings/model', 'model', true],
      ['operation/lead.fit#/settings/model', 'follows', false],
      ['operation/support.classify#/settings/model', 'follows', false],
      ['operation/support.draft#/settings/model', 'follows', false],
    ]);
    const [, group, fit] = res.refs;
    expect(group.follows).toEqual(['operation/lead.fit', 'operation/support.classify', 'operation/support.draft']);
    expect(group.thinking_note).toBe('mid-1 takes no thinking level: thinking is left out here');
    expect(fit.field).toBe('model, from group support');
    expect(res.changes.map((c) => `${c.kind} ${c.name}`)).toEqual(['budget tenant-cap', 'group support']);
    expect(res.change_set).toMatchObject({ id: 0, size: 2 });
  });

  it('sets none where an operation would take a level from above, as the server does, and keeps a variant on its own model at its level', async () => {
    // agents.plan sets its own max; mid-1 takes no level, and the project defaults set low: it gets none.
    const plan = 'operation/agents.plan#/settings/model';
    const res = await replace({ from: ['large-1'], to: 'mid-1', refs: [plan] }, { dryRun: true });
    const row = res.refs.find((r) => r.id === plan)!;
    expect([row.thinking, row.new_thinking, row.thinking_note]).toEqual(['max', 'none', 'mid-1 takes no thinking level: thinking is set to none here, where it would take low from above']);
    expect(res.changes.map((c) => (c.after as unknown as { settings: object }).settings)).toEqual([
      { model: 'mid-1', vendors: ['fake-c', 'fake-a'], thinking: 'none', prompt: { name: 'support/reply-system', label: 'production' } },
    ]);
    expect((res.warnings ?? []).filter((w) => w.name === 'thinking_level')).toEqual([]);

    // support.classify sets no level and takes the project's low: it gets none, and its variant small, on small-2 with
    // no level of its own, keeps the low it ran.
    const classify = 'operation/support.classify#/settings/model';
    const follow = await replace({ from: ['small-1'], to: 'mid-1', refs: [classify] }, { dryRun: true });
    expect(follow.refs.find((r) => r.id === classify)?.thinking_note).toBe('mid-1 takes no thinking level: thinking is set to none here, where it would take low from above');
    const after = follow.changes.find((c) => c.name === 'support.classify')!.after as unknown as { settings: object; variants: object[] };
    expect(after.settings).toMatchObject({ model: 'mid-1', thinking: 'none' });
    expect(after.variants).toEqual([{ name: 'default', weight: 100 }, { name: 'small', weight: 0, settings: { model: 'small-2', max_tokens: 64, thinking: 'low' } }]);
  });

  // Before the tests that apply: agents.plan still runs large-1 at its own max here. It adds off-1 to the shared store,
  // which no place names.
  it('says a model whose only level is none has only none, as the server does', async () => {
    await api.send('PUT', '/admin/v1/objects/model/off-1', { spec: {
      types: ['chat'], capabilities: { thinking_levels: ['none'] }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/off-1' }] }],
    } });
    const plan = 'operation/agents.plan#/settings/model';
    const res = await replace({ from: ['large-1'], to: 'off-1', refs: [plan] }, { dryRun: true });
    const row = res.refs.find((r) => r.id === plan)!;
    expect([row.thinking, row.new_thinking, row.thinking_note]).toEqual(['max', 'none', 'off-1 has only none: thinking is set to none here, where it would take low from above']);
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
    // The demo's judges helpful and helpful-pair grade on small-2 too: a replace lists them, as where used does.
    expect(dry.refs.map((r) => [r.id, r.action, r.problem])).toEqual([
      ['budget/new-one#/match/model/1', 'add', undefined],
      ['judge/helpful#/model', 'swap', undefined],
      ['judge/helpful-pair#/model', 'swap', undefined],
      ['operation/search.rerank#/settings/model', 'swap', 'embed-1 is routed to none of the vendors this setting orders: fake-b'],
      ['operation/support.classify#/variants/1/settings/model', 'swap', undefined],
      ['operation/support.reply#/settings/picks/models/0/model', 'add', undefined],
      ['override/tenant-a.support.classify#/settings/model', 'swap', undefined],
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
    expect(res.change_set).toMatchObject({ size: 3, title: 'Replace small-1 with small-1-1214', note: 'newer version' });
    expect(res.change_set!.id).toBeGreaterThan(0);
    expect(sets.get(res.change_set!.id)!.changes.map((c) => `${c.kind} ${c.name}`)).toEqual(['model small-1-1214', 'budget tenant-cap', 'group support']);
    expect(JSON.stringify(await spec('model', 'small-1-1214'))).toContain('"vendor_model":"small-1-1214"');
    expect((await spec('group', 'support')).settings).toMatchObject({ model: 'small-1-1214' });
  });

  it('compares the prices a route bills, the catalog identity\'s context, and the vendors by tier', async () => {
    const res = await replace({ from: ['large-1'], to: 'mid-1', refs: [] }, { dryRun: true });
    const [large] = res.compare.from;
    expect([large.prices, large.price_input, large.price_output, large.context_window, large.tiers]).toEqual([
      [{ input: 3, output: 15, cache_write: 3.75, cache_write_long: 6 }], 3, 15, 200000, [['fake-a', 'fake-b'], ['fake-c']],
    ]);
    const mid = res.compare.to;
    expect([mid.prices.map((p) => [p.input, p.output]), mid.price_input, mid.price_output, mid.context_window, mid.tiers]).toEqual([
      [[0.1113, 0.4451], [0.2, 0.8]], 0.1113, 0.4451, 0, [['fake-a', 'fake-b'], ['fake-c']],
    ]);
  });

  it('refuses an operation on a model that does not serve its type, as the server', async () => {
    const op = await api.get<ApiObject>('/admin/v1/objects/operation/search.embed');
    const err = await api.send('POST', '/admin/v1/change-sets', { writes: [{ kind: 'operation', name: 'search.embed',
      spec: { ...(op.spec as object), settings: { model: 'mid-1' } }, expected_version: op.version }] }, { dryRun: true })
      .catch((e: ApiError) => e);
    expect([(err as ApiError).status, (err as ApiError).message]).toEqual([400, 'operation search.embed: model mid-1 does not serve embedding calls']);
  });

  it('searches every place where used finds, budgets and families too, and applies only the preview it was shown', async () => {
    const ROLES = ['model', 'budget_model', 'budget_switch_to', 'family_current', 'judge_model', 'budget_match', 'budget_exclude',
      'budget_exempt', 'rate_limit_match', 'rate_limit_exclude', 'pick'];
    const used = await api.get<{ references: { id: string; role: string }[] }>('/admin/v1/objects/model/large-1/references');
    const want = used.references.filter((r) => ROLES.includes(r.role)).map((r) => r.id).sort();
    expect(want.some((id) => id.startsWith('budget/new-one#'))).toBe(true);
    expect(want).toEqual(expect.arrayContaining(['family/locked-swift#/current', 'family/swift#/current']));
    const dry = await replace({ from: ['large-1'], to: 'small-2' }, { dryRun: true });
    expect(dry.refs.filter((r) => r.role !== 'follows').map((r) => r.id)).toEqual(want);
    expect(dry.warnings).toContainEqual({ name: 'replace', ok: false, advisory: true,
      message: 'family swift follows acme/swift: the catalog may move its current model again' });
    expect(dry.digest).toBeTruthy();
    const stale = await replace({ from: ['large-1'], to: 'small-2', expect: 'not-the-preview' }).catch((e: ApiError) => e);
    expect([(stale as ApiError).status, (stale as ApiError).code, (stale as ApiError).message])
      .toEqual([409, 'conflict', 'the places changed after the preview: preview again, then apply']);
    expect((await spec('operation', 'support.reply')).settings).toMatchObject({ model: 'large-1' });
    const done = await replace({ from: ['large-1'], to: 'small-2', expect: dry.digest });
    // new-one matches small-2 already, so adding it changes nothing there.
    expect(done.changes.map((c) => `${c.kind} ${c.name}`)).toEqual(expect.arrayContaining(['family swift', 'family locked-swift']));
    expect(done.changes.some((c) => c.kind === 'budget' && c.name === 'new-one')).toBe(false);
    expect(done.changes.find((c) => c.kind === 'family' && c.name === 'swift')?.after).toMatchObject({ current: 'small-2' });
    expect(new Set(done.changes.map((c) => c.change_set))).toEqual(new Set([done.change_set!.id]));
    expect(setKindObject('family', 'swift')?.spec).toMatchObject({ current: 'small-2' });
  });

  it("moves a judge through the judges' own store", async () => {
    const before = setKindObject('judge', 'tone')!;
    expect(before.spec).toMatchObject({ model: 'mid-1' });
    const res = await replace({ from: ['mid-1'], to: 'large-1', refs: ['judge/tone#/model'] }, { reason: 'grade on large-1' });
    expect(res.changes.map((c) => `${c.kind} ${c.name}`)).toEqual(['judge tone']);
    expect(setKindObject('judge', 'tone')).toMatchObject({ version: before.version + 1, spec: { model: 'large-1' } });
  });

  it("lists a level a route entry adds among the target's levels, as the server counts them", async () => {
    await api.send('PUT', '/admin/v1/objects/model/entry-levels-2', { spec: {
      types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/entry-levels-2', capabilities: { thinking_levels: ['low', 'high'] } }] }],
    } });
    const res = await replace({ from: ['small-1'], to: 'entry-levels-2' }, { dryRun: true });
    expect(res.compare.to.thinking_levels).toEqual(['low', 'high']);
  });
});
