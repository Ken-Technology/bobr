// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../api/client';
import type { Change } from '../api/types';
import { type FixtureRoute, fixtureTransport } from '../fixtures/transport';
import type { RenameTarget } from '../lib/rename';
import { RenameDrawer, renameAction } from './RenameDrawer';

const change = (kind: string, name: string, before: unknown, after: unknown, more: Partial<Change> = {}): Change => ({
  id: 0, project: 'demo', kind, name, version: 5, before, after, reason: '', actor: 'ana@example.com', actor_kind: 'user',
  created_at: '2026-12-15T10:00:00Z', ...more,
}) as Change;

const SPEC = { types: ['chat', 'rerank'], price: { input: 0.4, output: 1.6 } };
const answer = (dry: boolean) => ({
  change_set: { id: dry ? 0 : 21, project: 'demo', title: 'Rename model small-2 to small-3', note: '', actor: 'ana@example.com', actor_kind: 'user', size: 2, created_at: '2026-12-15T10:00:00Z' },
  changes: [
    change('model', 'small-3', SPEC, SPEC, { renamed_from: 'small-2' }),
    change('operation', 'search.rerank', { group: 'search', settings: { model: 'small-2' } }, { group: 'search', settings: { model: 'small-3' } }),
  ],
  warnings: [],
});

let calls: ApiRequest[] = [];
function serve(routes: FixtureRoute[]) {
  calls = [];
  const reply = fixtureTransport(routes);
  setTransport((req) => {
    calls.push(req);
    return reply(req);
  });
}
const modelRename = (reply: FixtureRoute['reply']): FixtureRoute => ({ method: 'POST', path: '/admin/v1/objects/model/small-2/rename', reply });
beforeEach(() => serve([modelRename((req) => ({ body: answer(req.query.get('dry_run') === 'true') }))]));

function open(target: RenameTarget = { kind: 'model', name: 'small-2' }) {
  const onRenamed = vi.fn();
  const onClose = vi.fn();
  render(<RenameDrawer target={target} onClose={onClose} onRenamed={onRenamed} />);
  return { onRenamed, onClose, user: userEvent.setup() };
}
const field = () => screen.getByLabelText('New name') as HTMLInputElement;
const topItems = (list: HTMLElement) => [...list.children] as HTMLElement[];

describe('RenameDrawer', () => {
  it('starts from the current name and asks for a valid other one', async () => {
    const { user } = open();
    expect(screen.getByRole('dialog', { name: 'Rename · model small-2' })).toBeTruthy();
    expect(field().value).toBe('small-2');
    const review = screen.getByRole('button', { name: 'Review changes' }) as HTMLButtonElement;
    expect(screen.getByText('Type a name other than the one it has.')).toBeTruthy();
    expect(review.disabled).toBe(true);
    await user.clear(field());
    expect(screen.getByText('Type the new name.')).toBeTruthy();
    await user.type(field(), 'Small 3');
    expect(screen.getByText('A name is 1 to 128 characters of a-z, 0-9, dots, dashes and underscores, starting with a letter or a digit.')).toBeTruthy();
    expect(review.disabled).toBe(true);
    await user.clear(field());
    await user.type(field(), 'small-3');
    expect(review.disabled).toBe(false);
    expect(calls).toHaveLength(0);
  });

  it('says what keeps working after a model rename', () => {
    open();
    const notes = screen.getByRole('list', { name: 'What renaming does' }).textContent;
    expect(notes).toContain('Everything that names small-2 changes to the new name in the same step; the review lists each one.');
    expect(notes).toContain('Callers that still use small-2 keep working: bobr sends them to the new name.');
    expect(notes).toContain('Past calls stay under small-2 in Analytics until the window passes.');
  });

  it('leaves out the notes that do not hold for a group', () => {
    open({ kind: 'group', name: 'agents' });
    const notes = screen.getByRole('list', { name: 'What renaming does' }).textContent;
    expect(notes).not.toContain('keep working');
    expect(notes).toContain('Past calls stay under agents in Analytics until the window passes.');
  });

  it('names a kind with an underscore in words', () => {
    open({ kind: 'rate_limit', name: 'tenant-7-rpm' });
    expect(screen.getByRole('dialog', { name: 'Rename · rate limit tenant-7-rpm' })).toBeTruthy();
  });

  it('reviews the rename from its dry run, then renames once with the note', async () => {
    const { onRenamed, user } = open();
    await user.clear(field());
    await user.type(field(), 'small-3');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    const list = await screen.findByRole('list', { name: 'What changes' });
    expect(calls[0].query.get('dry_run')).toBe('true');
    expect(JSON.parse(calls[0].body!)).toEqual({ to: 'small-3' });
    const [renamed, holder] = topItems(list);
    expect(within(renamed).getByText('small-3')).toBeTruthy();
    expect(renamed.textContent).toContain('Renames it from small-2.');
    expect(renamed.textContent).toContain('Keeps its settings and its history.');
    expect(within(holder).getByText('search.rerank')).toBeTruthy();
    expect(screen.getByText('One entry in history, undone in one step')).toBeTruthy();
    await user.type(screen.getByLabelText('Note (optional)'), 'clearer name');
    await user.click(screen.getByRole('button', { name: 'Apply 2 changes' }));
    await waitFor(() => expect(onRenamed).toHaveBeenCalledWith('small-3', expect.objectContaining({ change_set: expect.objectContaining({ id: 21 }) })));
    expect(calls[1].query.get('dry_run')).toBeNull();
    expect(calls[1].headers['X-Bobr-Reason']).toBe('clearer name');
  });

  it('shows a refusal on the form step', async () => {
    serve([modelRename(() => ({ status: 409, body: { error: { code: 'conflict', message: 'model small-1 already exists' } } }))]);
    const { user } = open();
    await user.clear(field());
    await user.type(field(), 'small-1');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect((await screen.findByRole('alert')).textContent).toBe('model small-1 already exists');
    expect(field().value).toBe('small-1');
  });

  it('words a key rename, and says a key is renamed back to undo it', async () => {
    serve([{
      method: 'POST', path: '/admin/v1/keys/key_7/rename',
      reply: () => ({ body: { change_set: null, key: { id: 'key_7', name: 'ci-runner' }, changes: [change('key', 'ci-runner', { name: 'ci-bot', role: 'change' }, { name: 'ci-runner', role: 'change' }, { renamed_from: 'ci-bot' })], warnings: [] } }),
    }]);
    const { user } = open({ kind: 'key', id: 'key_7', name: 'ci-bot' });
    expect(screen.getByRole('list', { name: 'What renaming does' }).textContent).toContain('The key keeps its secret, so apps that use it keep working.');
    await user.clear(field());
    await user.type(field(), 'ci-runner');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    const list = await screen.findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Renames it from ci-bot.');
    expect(list.textContent).toContain('Keeps its secret, its role and its spend.');
    expect(screen.getByText('One entry in history. Rename it back to undo it.')).toBeTruthy();
  });
});

describe('renameAction', () => {
  it('greys Rename with no row picked, and opens the drawer on one row', async () => {
    const onRenamed = vi.fn();
    const action = renameAction<{ name: string }>({ target: (m) => ({ kind: 'model', name: m.name }), onRenamed });
    expect(action.key).toBe('rename');
    expect(action.label).toBe('Rename');
    expect(action.why!([])).toBe('Rename one at a time');
    expect(action.why!([{ name: 'small-1' }, { name: 'small-2' }])).toBeUndefined();
    expect(action.why!([{ name: 'small-2' }])).toBeUndefined();
    const onApplied = vi.fn();
    const Drawer = action.Drawer;
    render(<Drawer picked={[{ name: 'small-2' }]} onClose={() => {}} onApplied={onApplied} />);
    const user = userEvent.setup();
    await user.clear(field());
    await user.type(field(), 'small-3');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await screen.findByRole('list', { name: 'What changes' });
    await user.click(screen.getByRole('button', { name: 'Apply 2 changes' }));
    await waitFor(() => expect(onApplied).toHaveBeenCalledWith(expect.objectContaining({ changes: expect.any(Array) }), 'Renamed model `small-2` to `small-3`.'));
    expect(onRenamed).toHaveBeenCalledWith('small-3');
  });

  it('takes many rows, unless the list renames one at a time', async () => {
    serve([{ method: 'GET', path: '/admin/v1/objects/alert', reply: () => ({ body: [] }) }]);
    const many = renameAction<{ name: string }>({ target: (r) => ({ kind: 'alert', name: r.name }) });
    const keys = renameAction<{ name: string }>({ target: (r) => ({ kind: 'key', id: r.name, name: r.name }), oneAtATime: true });
    expect(many.why!([{ name: 'a' }, { name: 'b' }])).toBeUndefined();
    expect(keys.why!([])).toBe('Rename one at a time');
    expect(keys.why!([{ name: 'a' }])).toBeUndefined();
    expect(keys.why!([{ name: 'a' }, { name: 'b' }])).toBe('Rename one at a time');
    const { container } = render(<keys.Drawer picked={[{ name: 'a' }, { name: 'b' }]} onClose={() => {}} onApplied={() => {}} />);
    expect(container.textContent).toBe('');
    render(<many.Drawer picked={[{ name: 'support-errors' }, { name: 'support-latency' }]} onClose={() => {}} onApplied={() => {}} />);
    expect(screen.getByRole('dialog', { name: 'Rename · 2 alerts' })).toBeTruthy();
    expect(screen.getByRole('table', { name: 'New names' })).toBeTruthy();
  });

  it('says how many were renamed in the banner', async () => {
    serve([
      { method: 'GET', path: '/admin/v1/objects/alert', reply: () => ({ body: [] }) },
      { method: 'POST', path: '/admin/v1/renames', reply: () => ({ body: {
        change_set: { id: 0, project: 'demo', title: 'Rename 3 alerts', note: '', actor: 'ana@example.com', actor_kind: 'user', size: 3, created_at: '2026-12-15T10:00:00Z' },
        changes: ['a', 'b', 'c'].map((n) => change('alert', `shop-${n}`, {}, {}, { renamed_from: n })), warnings: [],
      } }) },
    ]);
    const onApplied = vi.fn();
    const many = renameAction<{ name: string }>({ target: (r) => ({ kind: 'alert', name: r.name }) });
    render(<many.Drawer picked={[{ name: 'a' }, { name: 'b' }, { name: 'c' }]} onClose={() => {}} onApplied={onApplied} />);
    const user = userEvent.setup();
    await user.type(screen.getByLabelText('Add a prefix'), 'shop-');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await screen.findByRole('list', { name: 'What changes' });
    await user.click(screen.getByRole('button', { name: 'Apply 3 changes' }));
    await waitFor(() => expect(onApplied).toHaveBeenCalledWith(expect.objectContaining({ changes: expect.any(Array) }), 'Renamed 3 alerts.'));
  });
});
