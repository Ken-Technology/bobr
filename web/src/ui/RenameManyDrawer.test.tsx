// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../api/client';
import type { Change } from '../api/types';
import { type FixtureRoute, fixtureTransport } from '../fixtures/transport';
import { RenameManyDrawer } from './RenameManyDrawer';

const change = (name: string, from: string): Change => ({
  id: 0, project: 'demo', kind: 'alert', name, version: 3, before: { where: 'operation:support.reply' }, after: { where: 'operation:support.reply' },
  reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-12-15T10:00:00Z', renamed_from: from,
}) as unknown as Change;
const ALERTS = ['support-errors', 'support-latency', 'help-latency'].map((name) => ({
  project: 'demo', kind: 'alert', name, version: 1, spec: {}, updated_at: '2026-12-15T10:00:00Z', updated_by: 'ana@example.com',
}));

let calls: ApiRequest[] = [];
// serve answers the drawer's reads and its bulk rename; refuse answers every rename with that conflict, and behalf
// refuses one that does not say on whose behalf it writes, as the server answers a change key.
function serve(refuse?: string, behalf = false) {
  calls = [];
  const routes: FixtureRoute[] = [
    { method: 'GET', path: '/admin/v1/objects/alert', reply: () => ({ body: ALERTS }) },
    {
      method: 'POST', path: '/admin/v1/renames',
      reply: (req) => {
        if (refuse) return { status: 409, body: { error: { code: 'conflict', message: refuse } } };
        if (behalf && !req.headers['X-Bobr-On-Behalf-Of']) {
          return { status: 400, body: { error: { code: 'invalid', message: 'a change key must name on whose behalf it writes: send X-Bobr-On-Behalf-Of' } } };
        }
        const dry = req.query.get('dry_run') === 'true';
        return { body: {
          change_set: { id: dry ? 0 : 31, project: 'demo', title: 'Rename 2 alerts', note: '', actor: 'ana@example.com', actor_kind: 'user', size: 2, created_at: '2026-12-15T10:00:00Z' },
          changes: [change('shop-errors', 'support-errors'), change('shop-latency', 'support-latency')], warnings: [],
        } };
      },
    },
  ];
  const reply = fixtureTransport(routes);
  setTransport((req) => {
    calls.push(req);
    return reply(req);
  });
}
beforeEach(() => serve());

function open(names = ['support-errors', 'support-latency']) {
  const onRenamed = vi.fn();
  render(<RenameManyDrawer kind="alert" names={names} onClose={() => undefined} onRenamed={onRenamed} />);
  return { onRenamed, user: userEvent.setup() };
}
const table = () => screen.getByRole('table', { name: 'New names' });
const rowsOf = () => within(table()).getAllByRole('row').slice(1).map((r) => [...r.querySelectorAll('td')].map((c) => c.textContent));
const posts = () => calls.filter((c) => c.method === 'POST');

describe('RenameManyDrawer', () => {
  it('previews each old name and its new one, and marks the ones that cannot be used', async () => {
    const { user } = open();
    expect(screen.getByRole('dialog', { name: 'Rename · 2 alerts' })).toBeTruthy();
    const review = screen.getByRole('button', { name: 'Review changes' }) as HTMLButtonElement;
    expect(review.disabled).toBe(true);
    expect(screen.getByText('Type what to find, or a prefix or a suffix.')).toBeTruthy();
    expect(rowsOf()).toEqual([['support-errors', 'support-errors', ''], ['support-latency', 'support-latency', '']]);
    // The old and the new names are names: the text face.
    expect(table().querySelector('td.mono, td .mono')).toBeNull();
    await user.type(screen.getByLabelText('Find'), 'support');
    await user.type(screen.getByLabelText('Replace with'), 'help');
    // help-latency exists: once the list has loaded, the second row is marked and Review stays off.
    expect(await within(table()).findByText('Already in use')).toBeTruthy();
    expect(rowsOf()).toEqual([['support-errors', 'help-errors', ''], ['support-latency', 'help-latency', 'Already in use']]);
    expect(review.disabled).toBe(true);
    expect(screen.getByText('1 new name cannot be used: see the list.')).toBeTruthy();
    // A name the rule refuses says the rule under the table.
    await user.type(screen.getByLabelText('Add a prefix'), 'Shop ');
    expect(rowsOf().map((r) => r[2])).toEqual(['Not a valid name', 'Not a valid name']);
    expect(screen.getByText('2 new names cannot be used: see the list.')).toBeTruthy();
    expect(screen.getByText(/^A name is 1 to 128 characters/)).toBeTruthy();
    expect(posts()).toHaveLength(0);
  });

  it('sends every pair in one dry run, then applies them as one change set', async () => {
    const { user, onRenamed } = open();
    await user.type(screen.getByLabelText('Find'), 'support-');
    await user.type(screen.getByLabelText('Replace with'), 'shop-');
    await waitFor(() => expect(calls.some((c) => c.method === 'GET')).toBe(true));
    expect(rowsOf()).toEqual([['support-errors', 'shop-errors', ''], ['support-latency', 'shop-latency', '']]);
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    const list = await screen.findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Renames it from support-errors.');
    expect(screen.getByText('One entry in history, undone in one step')).toBeTruthy();
    await user.type(screen.getByLabelText('Note (optional)'), 'shop names');
    await user.click(screen.getByRole('button', { name: 'Apply 2 changes' }));
    await waitFor(() => expect(onRenamed).toHaveBeenCalledTimes(1));
    expect(posts().map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    const body = { kind: 'alert', renames: [{ from: 'support-errors', to: 'shop-errors' }, { from: 'support-latency', to: 'shop-latency' }] };
    expect(posts().map((c) => JSON.parse(c.body!))).toEqual([body, body]);
    expect(posts()[1].path).toBe('/admin/v1/renames');
    expect(posts()[1].headers['X-Bobr-Reason']).toBe('shop names');
    expect(onRenamed.mock.calls[0][0].change_set.id).toBe(31);
  });

  it('shows a refusal only the server sees under the table', async () => {
    serve('alert shop-errors was deleted, and its history keeps the name; pick another name');
    const { user } = open();
    await user.type(screen.getByLabelText('Add a prefix'), 'shop-');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect((await screen.findByRole('alert')).textContent).toBe('alert shop-errors was deleted, and its history keeps the name; pick another name');
    expect(table()).toBeTruthy();
  });

  it('sends on whose behalf it renames when the server asks, on the dry run and the write', async () => {
    serve(undefined, true);
    const { user, onRenamed } = open();
    await user.type(screen.getByLabelText('Add a prefix'), 'shop-');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await user.type(await screen.findByLabelText('On behalf of'), 'OPS-1');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await screen.findByRole('list', { name: 'What changes' });
    await user.click(screen.getByRole('button', { name: 'Apply 2 changes' }));
    await waitFor(() => expect(onRenamed).toHaveBeenCalledTimes(1));
    expect(posts().map((c) => [c.query.get('dry_run'), c.headers['X-Bobr-On-Behalf-Of']])).toEqual([['true', undefined], ['true', 'OPS-1'], [null, 'OPS-1']]);
  });

  it('says what keeps working, for many', () => {
    render(<RenameManyDrawer kind="operation" names={['support.reply', 'support.classify']} onClose={() => undefined} onRenamed={() => undefined} />);
    const notes = screen.getByRole('list', { name: 'What renaming does' }).textContent;
    expect(notes).toContain('Everything that names them changes to the new names in the same step; the review lists each one.');
    expect(notes).toContain('Callers that still use an old name keep working: bobr sends them to the new one.');
    expect(notes).toContain('Past calls stay under the old names in Analytics until the window passes.');
  });

  it('leaves out the notes that do not hold for alerts', () => {
    open();
    const notes = screen.getByRole('list', { name: 'What renaming does' }).textContent;
    expect(notes).not.toContain('keep working');
    expect(notes).not.toContain('Analytics');
  });
});
