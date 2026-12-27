// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { ApiError, type ApiRequest, setTransport } from '../../api/client';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { inboxItems, inboxRoutes, levelRoutes, mismatches } from './fixtures';
import { plain, problemParts, rowParts, rowsFor, type ThinkingMismatch, withLevel, writeLevels } from './FixLevels';
import type { InboxItem } from './types';
import { byTitle, findTitle } from './testTitle';

// planItem is the demo's item for agents.plan, the one thinking item of inboxItems.
const planItem = () => inboxItems(new Date()).find((i) => i.kind === 'thinking_level')!;

const PLAN = 'agents.plan asks for thinking level max, which large-1 does not take. Calls are sent high instead.';
const OWN_CLASSIFY = 'support.classify asks for thinking level low, which small-1 does not take. Calls are sent no thinking level instead.';
const rowOf = (title: string) => byTitle(title).closest('tr') as HTMLElement;
const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
// line matches a row of the dialog's list by its whole text, names in mono spans included.
const line = (s: string) => (_: string, el: Element | null) => el?.tagName === 'LI' && el.textContent === s;
// changeKey answers GET /admin/v1/me as a change key: the server asks it on whose behalf it writes.
const changeKey: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci-bot', kind: 'key', role: 'change' } }),
};
const behalfOf = (r: ApiRequest) => r.headers['X-Bobr-On-Behalf-Of'];
const signedInAs = (role: 'read' | 'change'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// mismatch is one row of the mismatches route, agents.plan's unless over says otherwise.
const mismatch = (over: Partial<ThinkingMismatch>): ThinkingMismatch => ({ ...(mismatches()[1] as ThinkingMismatch), ...over });

// objects answers GET and PUT of the objects the dialog writes, recording each PUT's body. A name in refuse
// answers its PUT with a version conflict.
function objects(stored: Record<string, { version: number; spec: unknown }>, refuse: string[] = []): FixtureRoute[] {
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/(operation|override)\/(.+)$/,
      reply: (_r, m) => {
        const o = stored[`${m![1]}/${decodeURIComponent(m![2])}`];
        return o ? { body: { project: 'demo', kind: m![1], name: decodeURIComponent(m![2]), ...o, updated_at: '2026-12-01T00:00:00Z', updated_by: 'ana@example.com' } }
          : { status: 404, body: { error: { code: 'not_found', message: 'no such object' } } };
      } },
    { method: 'PUT', path: /^\/admin\/v1\/objects\/(operation|override)\/(.+)$/,
      reply: (req, m) => refuse.includes(decodeURIComponent(m![2]))
        ? { status: 409, body: { error: { code: 'conflict', message: 'the object is at version 5, not 4' } } }
        : { body: { object: { project: 'demo', kind: m![1], name: decodeURIComponent(m![2]), version: 2, spec: JSON.parse(req.body!).spec }, change: { id: 7 } } } },
  ];
}

describe('fix levels', () => {
  it('finds the rows of an item and writes a level where it lives', () => {
    expect(rowsFor(planItem(), mismatches() as ThinkingMismatch[]).map((m) => m.name)).toEqual(['agents.plan']);
    const override: InboxItem = { ...planItem(), id: 'thinking_level:override/t7:large-1:max', subject: { kind: 'override', name: 't7' } };
    expect(rowsFor(override, [mismatch({ kind: 'override', name: 't7' }), mismatch({ kind: 'override', name: 't7', level: 'minimal' })]))
      .toHaveLength(1);
    const op = { group: 'support', settings: { model: 'large-1', thinking: 'max' }, variants: [{ name: 'b', weight: 1 }] };
    expect(withLevel(op, 'operation', '', 'high')).toEqual({ ...op, settings: { model: 'large-1', thinking: 'high' } });
    expect(withLevel(op, 'operation', 'b', 'high')).toEqual({ ...op, variants: [{ name: 'b', weight: 1, settings: { thinking: 'high' } }] });
    expect(op.settings.thinking).toBe('max');
    expect(withLevel({ tenant: 't', settings: {} }, 'override', '', 'low')).toEqual({ tenant: 't', settings: { thinking: 'low' } });
    expect(withLevel({ group: 'g' }, 'operation', '', 'low')).toEqual({ group: 'g', settings: { thinking: 'low' } });
    expect(() => withLevel(op, 'operation', 'zz', 'low')).toThrow('no variant zz');
    // A variant that takes its level from the operation gets its own.
    expect(plain(rowParts(mismatch({ name: 'x', variant: 'b', level_from: 'operation x' })))).toBe(
      'x, variant b: thinking max -> high (set on the variant, in place of the level it takes from operation x)');
    expect(plain(rowParts(mismatch({})))).toBe('agents.plan: thinking max -> high');
    // A model whose only level is none gets none: no other level rounds to it.
    expect(plain(rowParts(mismatch({ model: 'off-1', levels: ['none'], nearest: '' })))).toBe('agents.plan: thinking max -> none');
  });

  it('writes the nearest level, with no note', async () => {
    const stored = { 'operation/agents.plan': { version: 4, spec: { group: 'agents', type: 'chat', settings: { model: 'large-1', thinking: 'max' } } } };
    const { user, calls } = renderWithApp({ hash: '#/inbox?group=config', routes: [...objects(stored), ...levelRoutes(), ...inboxRoutes()] });
    await findTitle(PLAN);
    const button = within(rowOf(PLAN)).getByRole('button', { name: 'Fix levels' });
    // The Inbox asks its rows for outlines: the item's first action is one too.
    expect(button.className).toBe('btn out sm');
    await user.click(button);
    const dialog = screen.getByRole('dialog', { name: 'Fix thinking levels' });
    expect(await within(dialog).findByText(line('agents.plan: thinking max -> high'))).toBeTruthy();
    expect(within(dialog).getByRole('textbox', { name: 'Note (optional)' })).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Fix levels' }));
    expect(await screen.findByText('Fixed the thinking level of agents.plan.')).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    const put = puts(calls)[0];
    expect(put.path).toBe('/admin/v1/objects/operation/agents.plan');
    expect(JSON.parse(put.body!)).toEqual({ spec: { group: 'agents', type: 'chat', settings: { model: 'large-1', thinking: 'high' } }, expected_version: 4 });
    expect(put.headers['X-Bobr-Reason']).toBeUndefined();
  });

  it('asks a change key on whose behalf it fixes the levels, and sends it', async () => {
    const item: InboxItem = { ...planItem(), id: 'thinking_level:support.reply:large-1:max', subject: { kind: 'operation', name: 'support.reply' },
      title: 'support.reply asks for thinking level max, which large-1 does not take. Calls are sent high instead.' };
    const rows = [mismatch({ name: 'support.reply', variant: '' })];
    const spec = { group: 'support', settings: { model: 'large-1', thinking: 'max' } };
    const { user, calls } = renderWithApp({
      hash: '#/inbox?group=config', routes: [changeKey, ...objects({ 'operation/support.reply': { version: 4, spec } }), ...levelRoutes(rows), ...inboxRoutes([item])],
    });
    await user.click(await screen.findByRole('button', { name: 'Fix levels' }));
    const dialog = screen.getByRole('dialog', { name: 'Fix thinking levels' });
    await within(dialog).findByLabelText('On behalf of');
    await user.click(within(dialog).getByRole('button', { name: 'Fix levels' }));
    expect(puts(calls)).toHaveLength(0);
    await user.type(within(dialog).getByLabelText('On behalf of'), 'OPS-142');
    await user.click(within(dialog).getByRole('button', { name: 'Fix levels' }));
    expect(await screen.findByText('Fixed the thinking level of support.reply.')).toBeTruthy();
    expect(behalfOf(puts(calls)[0])).toBe('OPS-142');
  });

  it('writes the rows of one object in one write, with the note, and says where a level goes', async () => {
    const item: InboxItem = { ...planItem(), id: 'thinking_level:support.reply:large-1:max', subject: { kind: 'operation', name: 'support.reply' },
      title: 'support.reply asks for thinking level max, which large-1 does not take. Calls are sent high instead.' };
    const rows = [
      mismatch({ name: 'support.reply', variant: '', own_level: false, level_from: 'group support' }),
      mismatch({ name: 'support.reply', variant: 'b', nearest: 'medium', level_from: 'variant b' }),
    ];
    const spec = { group: 'support', settings: { model: 'large-1' }, variants: [{ name: 'a', weight: 1 }, { name: 'b', weight: 1, settings: { thinking: 'max' } }] };
    const { user, calls } = renderWithApp({
      hash: '#/inbox?group=config', routes: [...objects({ 'operation/support.reply': { version: 4, spec } }), ...levelRoutes(rows), ...inboxRoutes([item])],
    });
    await user.click(await screen.findByRole('button', { name: 'Fix levels' }));
    const dialog = screen.getByRole('dialog', { name: 'Fix thinking levels' });
    expect(await within(dialog).findByText(line(
      'support.reply: thinking max -> high (set on the operation, in place of the level it takes from group support)'))).toBeTruthy();
    expect(within(dialog).getByText(line('support.reply, variant b: thinking max -> medium'))).toBeTruthy();
    await user.type(within(dialog).getByRole('textbox', { name: 'Note (optional)' }), 'large-1 tops out at high');
    await user.click(within(dialog).getByRole('button', { name: 'Fix levels' }));
    expect(await screen.findByText('Fixed the thinking levels of support.reply.')).toBeTruthy();
    expect(puts(calls)).toHaveLength(1);
    expect(JSON.parse(puts(calls)[0].body!).spec).toEqual({
      group: 'support', settings: { model: 'large-1', thinking: 'high' },
      variants: [{ name: 'a', weight: 1 }, { name: 'b', weight: 1, settings: { thinking: 'medium' } }],
    });
    expect(puts(calls)[0].headers['X-Bobr-Reason']).toBe('large-1 tops out at high');
  });

  it('counts a write the server answers "no change" as done', async () => {
    const seed = [planItem()];
    const spec = { group: 'agents', type: 'chat', settings: { model: 'large-1', thinking: 'high' } };
    const unchanged: FixtureRoute = {
      method: 'PUT', path: '/admin/v1/objects/operation/agents.plan',
      reply: () => ({ body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' } } }),
    };
    const { user, calls } = renderWithApp({
      hash: '#/inbox?group=config', routes: [unchanged, ...objects({ 'operation/agents.plan': { version: 4, spec } }), ...levelRoutes(), ...inboxRoutes(seed)],
    });
    await user.click(await screen.findByRole('button', { name: 'Fix levels' }));
    const dialog = screen.getByRole('dialog', { name: 'Fix thinking levels' });
    await within(dialog).findByText(line('agents.plan: thinking max -> high'));
    await user.click(within(dialog).getByRole('button', { name: 'Fix levels' }));
    expect(await screen.findByText('Fixed the thinking level of agents.plan.')).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(puts(calls)).toHaveLength(1);
  });

  it('draws Fix levels as outline when it is not the first action, and Cancel writes nothing', async () => {
    const seed = [{ ...planItem(), actions: ['dismiss', 'fix_levels'] } as InboxItem];
    const { user, calls } = renderWithApp({ hash: '#/inbox?group=config', routes: [...levelRoutes(), ...inboxRoutes(seed)] });
    await findTitle(PLAN);
    const button = within(rowOf(PLAN)).getByRole('button', { name: 'Fix levels' });
    expect(button.classList.contains('pri')).toBe(false);
    await user.click(button);
    const dialog = screen.getByRole('dialog', { name: 'Fix thinking levels' });
    await within(dialog).findByText(line('agents.plan: thinking max -> high'));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(calls.filter((c) => c.method !== 'GET')).toHaveLength(0);
  });

  it('keeps the dialog open on a refusal, with the server\'s message', async () => {
    const item: InboxItem = { ...planItem(), id: 'thinking_level:override/t7:large-1:max', subject: { kind: 'override', name: 't7' },
      title: 't7 asks for thinking level max, which large-1 does not take. Calls are sent high instead.' };
    const rows = [mismatch({ kind: 'override', name: 't7', own_level: false, level_from: 'tenant t' })];
    const { user, calls } = renderWithApp({
      hash: '#/inbox?group=config',
      routes: [...objects({ 'override/t7': { version: 4, spec: { tenant: 't', settings: {} } } }, ['t7']), ...levelRoutes(rows), ...inboxRoutes([item])],
    });
    await user.click(await screen.findByRole('button', { name: 'Fix levels' }));
    const dialog = screen.getByRole('dialog', { name: 'Fix thinking levels' });
    expect(await within(dialog).findByText(line(
      't7: thinking max -> high (set on the override, in place of the level it takes from tenant t)'))).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Fix levels' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('the object is at version 5, not 4');
    expect(screen.getByRole('dialog', { name: 'Fix thinking levels' })).toBeTruthy();
    expect(JSON.parse(puts(calls)[0].body!).spec).toEqual({ tenant: 't', settings: { thinking: 'high' } });
  });

  it('writes one object at a time and says which were written before an error', async () => {
    const stored = {
      'operation/a': { version: 3, spec: { group: 'g', settings: { thinking: 'max' } } },
      'operation/b': { version: 4, spec: { group: 'g', settings: { thinking: 'max' } } },
    };
    const calls: ApiRequest[] = [];
    const answer = fixtureTransport(objects(stored, ['b']));
    setTransport((req) => {
      calls.push(req);
      return answer(req);
    });
    const rows = [mismatch({ name: 'a' }), mismatch({ name: 'b' }), mismatch({ name: 'c', nearest: '' })];
    const res = await writeLevels(rows, '');
    expect(res).toEqual({ written: ['a'], failed: { name: 'b', message: 'the object is at version 5, not 4', error: expect.any(ApiError) } });
    expect(plain(problemParts(res))).toBe('Fixed a. b was not changed: the object is at version 5, not 4');
    expect(plain(problemParts({ written: [], failed: { name: 'b', message: 'refused' } }))).toBe('refused');
    expect(calls.filter((c) => c.method === 'PUT').map((c) => c.path)).toEqual(['/admin/v1/objects/operation/a', '/admin/v1/objects/operation/b']);
  });

  it('writes none for a model with no thinking control, which its calls get anyway', async () => {
    // support.classify sets low itself, and its model small-1 has no thinking control: the server raises an item for it.
    const item: InboxItem = {
      ...planItem(), id: 'thinking_level:support.classify:small-1:low', title: OWN_CLASSIFY, model: 'small-1',
      subject: { kind: 'operation', name: 'support.classify' }, touches: [{ kind: 'operation', name: 'support.classify' }, { kind: 'model', name: 'small-1' }],
    };
    const row = mismatch({ name: 'support.classify', level: 'low', level_from: 'operation support.classify', model: 'small-1', levels: [], nearest: '' });
    const stored = { 'operation/support.classify': { version: 3, spec: { group: 'support', type: 'chat', settings: { thinking: 'low' } } } };
    const { user, calls } = renderWithApp({ hash: '#/inbox?group=config', routes: [...objects(stored), ...levelRoutes([row]), ...inboxRoutes([item])] });
    await findTitle(OWN_CLASSIFY);
    await user.click(within(rowOf(OWN_CLASSIFY)).getByRole('button', { name: 'Fix levels' }));
    const dialog = screen.getByRole('dialog', { name: 'Fix thinking levels' });
    expect(await within(dialog).findByText(line('support.classify: thinking low -> none. small-1 has no thinking control, so its calls get no thinking either way.'))).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Fix levels' }));
    expect(await screen.findByText('Fixed the thinking level of support.classify.')).toBeTruthy();
    expect(JSON.parse(puts(calls)[0].body!)).toEqual({ spec: { group: 'support', type: 'chat', settings: { thinking: 'none' } }, expected_version: 3 });
  });

  it('says when there is nothing left to fix', async () => {
    const { user } = renderWithApp({ hash: '#/inbox?group=config', routes: [...levelRoutes([]), ...inboxRoutes()] });
    await findTitle(PLAN);
    await user.click(within(rowOf(PLAN)).getByRole('button', { name: 'Fix levels' }));
    const dialog = screen.getByRole('dialog', { name: 'Fix thinking levels' });
    expect(await within(dialog).findByText('Nothing to fix: this setting and its model match now.')).toBeTruthy();
    expect(within(dialog).queryByRole('button', { name: 'Fix levels' })).toBeNull();
    // The footer's Close, beside the title's.
    expect(within(dialog).getAllByRole('button', { name: 'Close' })).toHaveLength(2);
  });

  it('draws no Fix levels for a person who reads, and keeps Open', async () => {
    renderWithApp({ hash: '#/inbox?group=config', routes: [signedInAs('read'), ...levelRoutes(), ...inboxRoutes()] });
    await findTitle(PLAN);
    expect(within(rowOf(PLAN)).queryByRole('button', { name: 'Fix levels' })).toBeNull();
    expect(within(rowOf(PLAN)).getByRole('link', { name: 'Open operation' })).toBeTruthy();
  });
});
