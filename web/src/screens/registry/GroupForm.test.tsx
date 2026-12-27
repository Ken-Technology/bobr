// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { unfold } from '../../test/unfold';

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

type Obj = ReturnType<typeof obj>;
type Objects = Record<string, Obj[]>;

const NAME_HINT = 'Like support: lowercase letters, digits, dots, dashes and underscores.';

// objects is a fresh registry for each test: support holds two operations; search has an operation and no
// group object; spare is a group no operation uses.
const objects = (): Objects => ({
  operation: [
    obj('operation', 'support.reply', { group: 'support', type: 'chat' }),
    obj('operation', 'search.embed', { group: 'search', type: 'embedding' }),
  ],
  group: [
    obj('group', 'support', {
      settings: { model: 'small-1', cache: { ttl_seconds: 60 }, future_knob: true }, owners: ['ana@example.com'],
    }, 2),
    obj('group', 'spare', {}, 3),
  ],
  model: [
    obj('model', 'large-1', {
      types: ['chat'], capabilities: { thinking_levels: ['low', 'medium', 'high'] }, price: { input: 3, output: 15 },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }],
    }),
    obj('model', 'small-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-small' }] }] }),
  ],
  settings: [obj('settings', 'project', { defaults: { model: 'large-1', thinking: 'low' } })],
});

// serve answers the registry reads and writes from store, as the server would: a write checks the version it
// was read at, a real one is stored, and a group an operation uses cannot be deleted.
function serve(store: Objects): FixtureRoute[] {
  const find = (kind: string, name: string) => store[kind]?.find((o) => o.name === name);
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: store[m![1]] ?? [] }) },
    {
      method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
      reply: (_req, m) => {
        const o = find(m![1], m![2]);
        return o ? { body: o } : { status: 404, body: { error: { code: 'not_found', message: `${m![1]} ${m![2]} does not exist` } } };
      },
    },
    {
      method: 'PUT', path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
      reply: (req, m) => {
        const [kind, name] = [m![1], m![2]];
        const body = JSON.parse(req.body!) as { spec: unknown; expected_version: number };
        const current = find(kind, name);
        if (body.expected_version !== (current?.version ?? 0)) {
          return { status: 409, body: { error: { code: 'conflict', message: `${kind} ${name} changed` } } };
        }
        const next = obj(kind, name, body.spec, (current?.version ?? 0) + 1);
        const dry = req.query.get('dry_run') === 'true';
        if (!dry) store[kind] = [...(store[kind] ?? []).filter((o) => o.name !== name), next];
        return {
          body: {
            object: next,
            change: {
              id: dry ? 0 : 99, project: 'demo', kind, name, version: next.version, before: current?.spec ?? null, after: body.spec,
              reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
    {
      method: 'DELETE', path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
      reply: (req, m) => {
        const [kind, name] = [m![1], m![2]];
        const current = find(kind, name)!;
        const users = (store.operation ?? []).filter((o) => (o.spec as { group?: string }).group === name);
        if (kind === 'group' && users.length) {
          return { status: 409, body: { error: { code: 'conflict', message: `group ${name} is still used by ${users.map((o) => `operation ${o.name}`).join(', ')}` } } };
        }
        if (Number(req.query.get('expected_version')) !== current.version) {
          return { status: 409, body: { error: { code: 'conflict', message: `${kind} ${name} changed` } } };
        }
        store[kind] = store[kind].filter((o) => o.name !== name);
        return {
          body: {
            object: { ...current, version: current.version + 1 },
            change: {
              id: 98, project: 'demo', kind, name, version: current.version + 1, before: current.spec, after: null,
              reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
  ];
}

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const deletes = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'DELETE');
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: unknown; expected_version: number };
const linesOf = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent ?? '');
// openGroup shows one group from the toolbar's Group by menu and returns its line, where its tools are.
async function openGroup(user: UserEvent, group: string): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: 'Group by: Group' }));
  await user.click(await screen.findByRole('menuitem', { name: new RegExp(`^${group}, `) }));
  return screen.findByRole('group', { name: `Group ${group}` });
}
const sourceOf = (drawer: HTMLElement, key: string) => drawer.querySelector(`[data-field="settings.${key}"] .sf-src`)?.textContent;
const errorOf = (drawer: HTMLElement, key: string) => drawer.querySelector(`[data-field="settings.${key}"] .field-err`)?.textContent;
const footerAlert = (drawer: HTMLElement) => within(drawer.querySelector('.oe-foot') as HTMLElement).getByRole('alert').textContent;
// A review line is a sentence: no brace, bracket or quote of a JSON value.
const expectWords = (lines: string[]) => {
  expect(lines.length).toBeGreaterThan(0);
  expect(lines.join(' ')).not.toMatch(/[{}[\]"]/);
};

async function editGroup(user: UserEvent, group: string): Promise<HTMLElement> {
  const line = await openGroup(user, group);
  await user.click(within(line).getByRole('button', { name: 'Edit group' }));
  const drawer = await screen.findByRole('dialog', { name: `group ${group}` });
  unfold(drawer);
  return drawer;
}

// review presses Review changes (Review and create on a new group), waits for the dry run's answer and returns the lines it says.
async function review(user: UserEvent, drawer: HTMLElement, label: 'Review changes' | 'Review and create' = 'Review changes'): Promise<string[]> {
  await user.click(within(drawer).getByRole('button', { name: label }));
  await within(drawer).findByText(/dry run/);
  return linesOf(drawer);
}

// deleteFrom picks Delete group in the drawer's More menu and confirms it with no note.
async function deleteFrom(user: UserEvent, drawer: HTMLElement, name: string): Promise<HTMLElement> {
  await user.click(within(drawer).getByRole('button', { name: 'More' }));
  await user.click(await screen.findByRole('menuitem', { name: /^Delete group/ }));
  const confirm = await screen.findByRole('dialog', { name: `Delete group ${name}?` });
  await user.click(within(confirm).getByRole('button', { name: 'Delete group' }));
  return confirm;
}

describe('group form', () => {
  it('creates a group in a form: a dry run, then the write with version 0 and no note', async () => {
    const store = objects();
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations' });
    await user.click(await screen.findByRole('button', { name: 'New group' }));
    const drawer = await screen.findByRole('dialog', { name: 'New group' });
    unfold(drawer);
    expectFormFirst(drawer);
    expect(within(drawer).queryByLabelText('Spec')).toBeNull();
    expect(within(drawer).getByText(NAME_HINT)).toBeTruthy();
    // The sentence ends the hint of the first section, Model and thinking.
    expect(within(drawer).getByText(/Every operation in the group starts from these, unless it sets its own\.$/)).toBeTruthy();
    expect(sourceOf(drawer, 'thinking')).toBe('Inherited: Low, from project defaults');
    await user.type(within(drawer).getByLabelText('Name'), 'demo2');
    await user.click(within(drawer).getByRole('combobox', { name: 'Model' }));
    await user.click(await within(drawer).findByRole('option', { name: /^small-1/ }));
    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Thinking' }), 'high');

    const lines = await review(user, drawer, 'Review and create');
    expectWords(lines);
    expect(lines.join(' ')).toContain('small-1');
    const spec = { settings: { model: 'small-1', thinking: 'high' } };
    const [dry] = puts(calls);
    expect(dry.path).toBe('/admin/v1/objects/group/demo2');
    expect(dry.query.get('dry_run')).toBe('true');
    expect(dry.headers['X-Bobr-Reason']).toBeUndefined();
    expect(bodyOf(dry)).toEqual({ spec, expected_version: 0 });
    expect(within(drawer).getByLabelText('Note (optional)')).toBeTruthy();

    await user.click(within(drawer).getByRole('button', { name: 'Create group' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New group' })).toBeNull());
    const real = puts(calls).at(-1)!;
    expect(real.query.has('dry_run')).toBe(false);
    expect(real.headers['X-Bobr-Reason']).toBeUndefined();
    expect(bodyOf(real)).toEqual({ spec, expected_version: 0 });
    // The page shows the new group's line itself.
    expect(await screen.findByRole('group', { name: 'Group demo2' })).toBeTruthy();
    expect(await screen.findByText('No operations in this group yet')).toBeTruthy();
  });

  it('opens Edit group on the line of a group with no group object on a new group of that name, with no Delete', async () => {
    const { user } = renderWithApp({ routes: serve(objects()), hash: '#/operations' });
    const line = await openGroup(user, 'search');
    expect(within(line).getByText('No group object')).toBeTruthy();
    await user.click(within(line).getByRole('button', { name: 'Edit group' }));
    const drawer = await screen.findByRole('dialog', { name: 'New group search' });
    unfold(drawer);
    expectFormFirst(drawer);
    expect(within(drawer).queryByLabelText('Name')).toBeNull();
    await user.click(within(drawer).getByRole('button', { name: 'More' }));
    expect(await screen.findByRole('menuitem', { name: /^Copy as JSON/ })).toBeTruthy();
    expect(screen.queryByRole('menuitem', { name: /^Delete/ })).toBeNull();
  });

  it('edits a group, writing back its owners and the settings the form does not show, with the note given', async () => {
    const store = objects();
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations' });
    const drawer = await editGroup(user, 'support');
    expectFormFirst(drawer);
    expect(within(drawer).queryByLabelText('Spec')).toBeNull();
    expect(sourceOf(drawer, 'model')).toBe('Set here, over large-1 from project defaults');
    expect(sourceOf(drawer, 'thinking')).toBe('Inherited: Low, from project defaults');
    expect(within(drawer).getByRole('button', { name: 'Remove ana@example.com' })).toBeTruthy();
    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Thinking' }), 'medium');
    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Eval gate' }), 'required');

    const lines = await review(user, drawer);
    expectWords(lines);
    expect(lines.join(' ')).toMatch(/medium/i);
    expect(lines.join(' ')).toMatch(/required/i);
    await user.type(within(drawer).getByLabelText('Note (optional)'), 'Think harder');
    await user.click(within(drawer).getByRole('button', { name: 'Save group' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'group support' })).toBeNull());
    const real = puts(calls).at(-1)!;
    expect(real.headers['X-Bobr-Reason']).toBe('Think harder');
    expect(bodyOf(real)).toEqual({
      spec: {
        settings: { model: 'small-1', cache: { ttl_seconds: 60 }, future_knob: true, thinking: 'medium', eval_gate: 'required' },
        owners: ['ana@example.com'],
      },
      expected_version: 2,
    });
  });

  it('holds the review while a value the server would refuse is set, in the footer and under the field', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations' });
    const drawer = await editGroup(user, 'support');
    await user.type(within(drawer).getByRole('spinbutton', { name: 'Max tokens' }), '-5');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerAlert(drawer)).toBe('Max tokens is a whole number, 0 or more.');
    expect(errorOf(drawer, 'max_tokens')).toBe('Max tokens is a whole number, 0 or more.');
    expect(puts(calls)).toHaveLength(0);
  });

  it('deletes an unused group with no note, and shows the refusal for a group operations still use as the server says it', async () => {
    const store = objects();
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations' });
    let drawer = await editGroup(user, 'support');
    const confirm = await deleteFrom(user, drawer, 'support');
    expect(await within(confirm).findByText('group support is still used by operation support.reply')).toBeTruthy();
    const refused = deletes(calls).at(-1)!;
    expect(refused.path).toBe('/admin/v1/objects/group/support');
    expect(refused.query.get('expected_version')).toBe('2');
    await user.click(within(confirm).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Delete group support?' })).toBeNull());
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'group support' })).toBeNull());
    expect(screen.getByRole('group', { name: 'Group support' })).toBeTruthy();

    drawer = await editGroup(user, 'spare');
    await deleteFrom(user, drawer, 'spare');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'group spare' })).toBeNull());
    const done = deletes(calls).at(-1)!;
    expect(done.path).toBe('/admin/v1/objects/group/spare');
    expect(done.query.get('expected_version')).toBe('3');
    expect(done.headers['X-Bobr-Reason']).toBeUndefined();
    // The list showed the group that is gone: it goes back to every group.
    await waitFor(() => expect(location.hash).toBe('#/operations'));
    expect(screen.queryByRole('group', { name: 'Group spare' })).toBeNull();
  });

  it('gives a change user New group, New operation and Edit group, and creates a group as them', async () => {
    const store = objects();
    const { user, calls } = renderWithApp({ routes: [signedInAs('change'), ...serve(store)], hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    expect(screen.getByRole('button', { name: 'New operation' })).toBeTruthy();
    expect(within(await openGroup(user, 'support')).getByRole('button', { name: 'Edit group' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'New group' }));
    const drawer = await screen.findByRole('dialog', { name: 'New group' });
    unfold(drawer);
    await user.type(within(drawer).getByLabelText('Name'), 'billing');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    // A new group's review reviews the group: nothing of it changes yet.
    const review = await screen.findByRole('dialog', { name: 'Review the group' });
    await within(review).findByText(/dry run/);
    await user.click(within(review).getByRole('button', { name: 'Create group' }));
    expect(await screen.findByRole('group', { name: 'Group billing' })).toBeTruthy();
    const real = puts(calls).at(-1)!;
    expect(real.path).toBe('/admin/v1/objects/group/billing');
    expect(bodyOf(real)).toEqual({ spec: {}, expected_version: 0 });
  });

  it('writes back a key the form does not draw when only the owners change', async () => {
    const store = objects();
    store.group[0] = obj('group', 'support', { owners: ['ana@example.com'], future_top: { tier: 'gold' } }, 2);
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations' });
    const drawer = await editGroup(user, 'support');
    await user.type(within(drawer).getByRole('combobox', { name: 'Owners' }), 'team-billing{Enter}');
    await review(user, drawer);
    await user.click(screen.getByRole('button', { name: 'Save group' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Review changes' })).toBeNull());
    expect(bodyOf(puts(calls).at(-1)!)).toEqual({
      spec: { owners: ['ana@example.com', 'team-billing'], future_top: { tier: 'gold' } },
      expected_version: 2,
    });
  });

  it('adds no owners key to a group that had none when an owner is added and taken away again', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations' });
    const drawer = await editGroup(user, 'spare');
    await user.type(within(drawer).getByRole('combobox', { name: 'Owners' }), 'team-billing{Enter}');
    await user.click(within(drawer).getByRole('button', { name: 'Remove team-billing' }));
    // The form is the stored group again, with no owners key: there is nothing to review.
    expect((within(drawer).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    expect(puts(calls)).toHaveLength(0);
  });

  it('shows a reader no New group button and no group tools', async () => {
    const { user } = renderWithApp({ routes: [signedInAs('read'), ...serve(objects())], hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    expect(screen.queryByRole('button', { name: 'New group' })).toBeNull();
    expect(within(await openGroup(user, 'support')).queryByRole('button')).toBeNull();
    expect(screen.queryByRole('button', { name: 'New operation' })).toBeNull();
  });

  it('opens on Model and thinking and folds the blocks the group does not set, with Owners last', async () => {
    const { user } = renderWithApp({ routes: serve(objects()), hash: '#/operations' });
    // Opened as the page draws it, with no unfold: this test is about the folds.
    await user.click(within(await openGroup(user, 'support')).getByRole('button', { name: 'Edit group' }));
    const drawer = await screen.findByRole('dialog', { name: 'group support' });
    const titles = [...drawer.querySelectorAll('.fsec-h h3')].map((h) => h.textContent);
    expect(titles).toEqual(['Model and thinking', 'Answer', 'Cache', 'Text and evals', 'Privacy and picks', 'Owners']);
    expect(within(drawer).queryByRole('heading', { name: 'Settings' })).toBeNull();
    expect(within(drawer).getByText(/Every operation in the group starts from these, unless it sets its own\./)).toBeTruthy();
    expect(within(drawer).getByRole('combobox', { name: 'Model' })).toBeTruthy();
    // A fold is open exactly when the group sets one of its fields: support sets a cache block.
    const toggle = (title: string) => within(drawer).getByRole('button', { name: title });
    const expanded = ['Answer', 'Cache', 'Text and evals', 'Privacy and picks'].filter((t) => toggle(t).getAttribute('aria-expanded') === 'true');
    expect(expanded).toEqual(['Cache']);
    expect(within(drawer).queryByRole('spinbutton', { name: 'Max tokens' })).toBeNull();
    expect(within(drawer).getByRole('combobox', { name: 'Owners' })).toBeTruthy();
    await user.click(toggle('Cache'));
    expect(toggle('Cache').closest('.fsec')!.querySelector('.fsec-h .chip')?.textContent).toBe('1 set');
  });
});
