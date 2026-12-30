// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { api, type ApiRequest, ApiError } from '../../api/client';
import { thinkingFixtures } from '../../fixtures/thinking';
import type { FixtureRoute } from '../../fixtures/transport';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

type Obj = ReturnType<typeof obj>;
type Objects = Record<string, Obj[]>;

const NAME_HINT = 'Like acme-support-reply: lowercase letters, digits, dots, dashes and underscores.';

// STORED is an override with a privacy requirement, a setting this app does not know and a field of the
// spec it does not know: an edit writes all three back as they were.
const STORED = {
  tenant: 'tenant-7', operation: 'support.reply', settings: { thinking: 'low', privacy: { zdr: true }, future_knob: true }, future_field: 'kept',
};

// objects is a fresh registry for each test: support.reply has an override of its own (tenant-7) and one
// on its group (acme, entity user-42); support.classify has none of its own.
const objects = (): Objects => ({
  operation: [
    obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { model: 'large-1' } }),
    obj('operation', 'support.classify', { group: 'support', type: 'chat' }),
  ],
  group: [obj('group', 'support', { settings: { max_tokens: 1024 } })],
  model: [
    obj('model', 'large-1', {
      types: ['chat'], capabilities: { thinking_levels: ['low', 'medium', 'high'] },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }],
    }),
  ],
  vendor: [],
  family: [],
  settings: [obj('settings', 'project', { defaults: { thinking: 'medium' } })],
  override: [
    obj('override', 'tenant-7.support.reply', STORED, 3),
    obj('override', 'acme.support', { tenant: 'acme', entity: 'user-42', group: 'support', settings: { max_tokens: 512 } }),
  ],
});

const empty = { rows: [], total: { calls: 0, cost_usd: 0 } };

// serve answers the registry reads and writes from store, as the server would: a write checks the version it
// was read at and a real one is stored. It also answers what the operation page reads besides.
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
    { method: 'GET', path: '/admin/v1/privacy/check', reply: () => ({ body: { requirements: [], unmet: [] } }) },
    { method: 'GET', path: '/admin/v1/spend', reply: () => ({ body: empty }) },
  ];
}

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const deletes = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'DELETE');
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: unknown; expected_version: number };
const linesOf = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent ?? '');
const wordsOf = (drawer: HTMLElement) => within(drawer).getByRole('region', { name: 'In words' }).querySelector('p')?.textContent;
const alertOf = (drawer: HTMLElement) => within(drawer.querySelector('.oe-foot') as HTMLElement).getByRole('alert').textContent;
const card = async (title: string) => (await screen.findByText(title, { selector: '.card-h *' })).closest('.card') as HTMLElement;
// rowText is a table row as a person reads it on a wide screen: its cells' text, without the column name a cell
// carries for a phone and a screen reader.
const rowText = (r: Element) => {
  const row = r.cloneNode(true) as Element;
  row.querySelectorAll('.dtbl-lbl').forEach((l) => l.remove());
  return row.textContent;
};
const opRows = () => [...document.querySelectorAll('.ov-row')].map(rowText);
// A review line is a sentence: no brace, bracket or quote of a JSON value.
const expectWords = (lines: string[]) => {
  expect(lines.length).toBeGreaterThan(0);
  expect(lines.join(' ')).not.toMatch(/[{}[\]"]/);
};

// review presses Review changes (Review and create on a new override), waits for the dry run's answer and returns the lines it says.
async function review(user: UserEvent, drawer: HTMLElement, label: 'Review changes' | 'Review and create' = 'Review changes'): Promise<string[]> {
  await user.click(within(drawer).getByRole('button', { name: label }));
  await within(drawer).findByText(/dry run/);
  return linesOf(drawer);
}

// deleteFrom picks Delete override in the drawer's More menu and confirms it with no note.
async function deleteFrom(user: UserEvent, drawer: HTMLElement, name: string) {
  await user.click(within(drawer).getByRole('button', { name: 'More' }));
  await user.click(await screen.findByRole('menuitem', { name: /^Delete override/ }));
  const confirm = await screen.findByRole('dialog', { name: `Delete override ${name}?` });
  await user.click(within(confirm).getByRole('button', { name: 'Delete override' }));
}

describe('override form: the operation page', () => {
  it('creates an override for this operation: a dry run, then the write with version 0 and no note, listed after', async () => {
    const store = objects();
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations/support.reply' });
    const overrides = await card('Overrides');
    await user.click(within(overrides).getByRole('button', { name: 'New override' }));
    const drawer = await screen.findByRole('dialog', { name: 'New override' });
    expectFormFirst(drawer);
    expect(within(drawer).queryByLabelText('Spec')).toBeNull();
    expect(within(drawer).getByText(NAME_HINT)).toBeTruthy();
    expect(within(drawer).getByText('Set at least one. An entity is one end user or account inside a tenant.')).toBeTruthy();
    expect((within(drawer).getByRole('combobox', { name: 'Applies to' }) as HTMLSelectElement).value).toBe('operation');
    expect((within(drawer).getByRole('combobox', { name: 'Operation' }) as HTMLInputElement).value).toBe('support.reply');
    expect(wordsOf(drawer)).toBe('Name it and pick a tenant to start. This override changes nothing until you set a field.');
    // The inherited lines come from the operation, its group and the project, in that order.
    expect(drawer.querySelector('[data-field="settings.thinking"] .sf-src')?.textContent).toBe('Inherited: Medium, from project defaults');
    expect(drawer.querySelector('[data-field="settings.max_tokens"] .sf-src')?.textContent).toBe('Inherited: 1,024, from group support');
    // The override level has no eval gate: the server refuses one there.
    expect(drawer.querySelector('[data-field="settings.eval_gate"]')).toBeNull();

    await user.type(within(drawer).getByLabelText('Name'), 't-1-support-reply');
    await user.type(within(drawer).getByRole('combobox', { name: 'Tenant' }), 't-1{Enter}');
    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Thinking' }), 'low');
    expect(wordsOf(drawer)).toBe('For tenant t-1 on operation support.reply: thinking low.');

    const lines = await review(user, drawer, 'Review and create');
    expectWords(lines);
    expect(lines.join(' ')).toContain('t-1');
    const spec = { tenant: 't-1', operation: 'support.reply', settings: { thinking: 'low' } };
    const [dry] = puts(calls);
    expect(dry.path).toBe('/admin/v1/objects/override/t-1-support-reply');
    expect(dry.query.get('dry_run')).toBe('true');
    expect(bodyOf(dry)).toEqual({ spec, expected_version: 0 });
    await user.click(within(drawer).getByRole('button', { name: 'Create override' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New override' })).toBeNull());
    const real = puts(calls).at(-1)!;
    expect(real.query.has('dry_run')).toBe(false);
    expect(real.headers['X-Bobr-Reason']).toBeUndefined();
    expect(bodyOf(real)).toEqual({ spec, expected_version: 0 });
    await waitFor(() => expect(opRows()).toContain('Tenant t-1thinking lowEdit'));
  });

  it('switching Applies to removes the operation, and Every operation removes the group too', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    await user.click(within(await card('Overrides')).getByRole('button', { name: 'New override' }));
    const drawer = await screen.findByRole('dialog', { name: 'New override' });
    await user.type(within(drawer).getByLabelText('Name'), 'acme-every');
    await user.type(within(drawer).getByRole('combobox', { name: 'Tenant' }), 'acme{Enter}');

    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Applies to' }), 'One group');
    expect(within(drawer).queryByRole('combobox', { name: 'Operation' })).toBeNull();
    expect(wordsOf(drawer)).toBe('For tenant acme on a group not picked yet: sets nothing yet.');
    await user.click(within(drawer).getByRole('combobox', { name: 'Group' }));
    await user.click(await within(drawer).findByRole('option', { name: /^support/ }));
    expect(wordsOf(drawer)).toBe('For tenant acme on group support: sets nothing yet.');
    expect(drawer.querySelector('[data-field="settings.max_tokens"] .sf-src')?.textContent).toBe('Inherited: 1,024, from group support');
    await review(user, drawer, 'Review and create');
    expect(bodyOf(puts(calls).at(-1)!).spec).toEqual({ tenant: 'acme', group: 'support' });
    await user.click(within(drawer).getByRole('button', { name: 'Back' }));

    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Applies to' }), 'Every operation');
    expect(within(drawer).queryByRole('combobox', { name: 'Group' })).toBeNull();
    expect(wordsOf(drawer)).toBe('For tenant acme on every operation: sets nothing yet.');
    expectWords(await review(user, drawer, 'Review and create'));
    expect(bodyOf(puts(calls).at(-1)!).spec).toEqual({ tenant: 'acme' });
  });

  it('says what is missing before any request: a tenant or an entity, an entity with a space, the group', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    await user.click(within(await card('Overrides')).getByRole('button', { name: 'New override' }));
    const drawer = await screen.findByRole('dialog', { name: 'New override' });
    await user.type(within(drawer).getByLabelText('Name'), 'nobody');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    expect(alertOf(drawer)).toBe('Set a tenant, an entity or both.');

    await user.type(within(drawer).getByLabelText('Entity'), ' user-42');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    expect(alertOf(drawer)).toBe('An entity is at most 256 bytes, with no space at either end.');
    expect(document.activeElement).toBe(within(drawer).getByLabelText('Entity'));

    await user.clear(within(drawer).getByLabelText('Entity'));
    await user.type(within(drawer).getByLabelText('Entity'), 'user-42');
    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Applies to' }), 'One group');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    expect(alertOf(drawer)).toBe('Pick the group.');
    expect(drawer.querySelector('[data-field="group"] .field-err')?.textContent).toBe('Pick the group.');

    // A settings field the server would refuse is said under that field too, named by its full path, and
    // with the group still to pick, both problems are marked at once.
    await user.type(within(drawer).getByRole('spinbutton', { name: 'Max tokens' }), '-5');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    expect(alertOf(drawer)).toBe('Max tokens is a whole number, 0 or more. 1 more problem to fix.');
    expect(drawer.querySelector('[data-field="settings.max_tokens"] .field-err')?.textContent).toBe('Max tokens is a whole number, 0 or more.');
    expect(drawer.querySelector('[data-field="group"] .field-err')?.textContent).toBe('Pick the group.');
    expect(puts(calls)).toHaveLength(0);
  });

  it('offers the six thinking levels on an override with no model of its own, and asks for no model\'s levels', async () => {
    const { user, calls } = renderWithApp({ routes: [...serve(objects()), ...thinkingFixtures()], hash: '#/operations/support.reply' });
    await card('Overrides');
    // The page's Thinking card reads the operation's model's levels; the drawer reads none.
    const levels = (from = 0) => calls.slice(from).filter((c) => c.path === '/admin/v1/thinking/levels');
    await waitFor(() => expect(levels().map((c) => c.query.get('model'))).toEqual(['large-1']));
    const before = calls.length;
    await user.click(screen.getByRole('button', { name: 'Edit override tenant-7.support.reply' }));
    const drawer = await screen.findByRole('dialog', { name: 'override tenant-7.support.reply' });
    const select = within(drawer).getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;
    expect([...select.options].map((o) => o.textContent)).toEqual(['Not set', 'None', 'Minimal', 'Low', 'Medium', 'High', 'Max']);
    expect(select.value).toBe('low');
    expect(levels(before)).toEqual([]);
  });

  it('edits an override in the form, keeping its privacy and what the app does not know, then deletes it', async () => {
    const store = objects();
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations/support.reply' });
    await card('Overrides');
    expect(opRows()).toEqual([
      'Tenant tenant-7thinking low, requires zero data retention, future_knob setEdit',
      'Tenant acme, entity user-42 for group supportmax tokens 512Edit',
    ]);
    await user.click(screen.getByRole('button', { name: 'Edit override tenant-7.support.reply' }));
    let drawer = await screen.findByRole('dialog', { name: 'override tenant-7.support.reply' });
    expectFormFirst(drawer);
    expect(within(drawer).queryByLabelText('Spec')).toBeNull();
    expect(wordsOf(drawer)).toBe('For tenant tenant-7 on operation support.reply: thinking low, requires zero data retention, future_knob set.');
    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Thinking' }), 'high');
    const lines = await review(user, drawer);
    expectWords(lines);
    expect(lines.join(' ')).toMatch(/high/i);
    await user.type(within(drawer).getByLabelText('Note (optional)'), 'Think harder');
    await user.click(within(drawer).getByRole('button', { name: 'Save override' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'override tenant-7.support.reply' })).toBeNull());
    const saved = puts(calls).at(-1)!;
    expect(saved.headers['X-Bobr-Reason']).toBe('Think harder');
    expect(bodyOf(saved)).toEqual({ spec: { ...STORED, settings: { ...STORED.settings, thinking: 'high' } }, expected_version: 3 });
    await waitFor(() => expect(opRows()).toContain('Tenant tenant-7thinking high, requires zero data retention, future_knob setEdit'));

    await user.click(screen.getByRole('button', { name: 'Edit override tenant-7.support.reply' }));
    drawer = await screen.findByRole('dialog', { name: 'override tenant-7.support.reply' });
    await deleteFrom(user, drawer, 'tenant-7.support.reply');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'override tenant-7.support.reply' })).toBeNull());
    const del = deletes(calls).at(-1)!;
    expect(del.path).toBe('/admin/v1/objects/override/tenant-7.support.reply');
    expect(del.query.get('expected_version')).toBe('4');
    expect(del.headers['X-Bobr-Reason']).toBeUndefined();
    await waitFor(() => expect(opRows()).toEqual(['Tenant acme, entity user-42 for group supportmax tokens 512Edit']));
  });

  it('shows one New override on a card with no overrides, and fills in this operation', async () => {
    const store = { ...objects(), override: [] };
    const { user } = renderWithApp({ routes: serve(store), hash: '#/operations/support.classify' });
    const overrides = await card('Overrides');
    // The empty card says what an override is, and its one New override stands under that sentence.
    const empty = within(overrides).getByText('No overrides').closest('.empty')!;
    expect(empty.querySelector('.empty-b')!.textContent).toBe("An override changes this operation's settings for one tenant or entity.");
    const buttons = within(overrides).getAllByRole('button', { name: 'New override' });
    expect(buttons).toHaveLength(1);
    expect(buttons[0].closest('.empty-a')).toBeTruthy();
    await user.click(buttons[0]);
    const drawer = await screen.findByRole('dialog', { name: 'New override' });
    expect((within(drawer).getByRole('combobox', { name: 'Operation' }) as HTMLInputElement).value).toBe('support.classify');
  });

  it('tells a reader what an override is on a card with none, with no New override', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...serve({ ...objects(), override: [] })], hash: '#/operations/support.classify' });
    const empty = within(await card('Overrides')).getByText('No overrides').closest('.empty')!;
    expect(empty.querySelector('.empty-b')!.textContent).toBe("An override changes this operation's settings for one tenant or entity.");
    expect(empty.querySelector('.empty-a')).toBeNull();
    expect(screen.queryByRole('button', { name: 'New override' })).toBeNull();
  });

  it('shows a reader the overrides in words, with no New override and no Edit', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...serve(objects())], hash: '#/operations/support.reply' });
    await card('Overrides');
    expect(opRows()).toHaveLength(2);
    expect(opRows().join(' ')).not.toMatch(/[{}"]/);
    expect(screen.queryByRole('button', { name: 'New override' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Edit override/ })).toBeNull();
  });
});

describe('override form: who may edit, the other checks, and what the card lists', () => {
  it('shows a change user New override and Edit on every row', async () => {
    renderWithApp({ routes: [signedInAs('change'), ...serve(objects())], hash: '#/operations/support.reply' });
    const overrides = await card('Overrides');
    expect(within(overrides).getByRole('button', { name: 'New override' }).closest('.card-h')).toBeTruthy();
    expect(within(overrides).getByRole('button', { name: 'Edit override tenant-7.support.reply' })).toBeTruthy();
    expect(within(overrides).getByRole('button', { name: 'Edit override acme.support' })).toBeTruthy();
  });

  it('says the other problems before any request: the operation to pick, a stored tenant with a space, operation and group both', async () => {
    const store = objects();
    store.override.push(
      obj('override', 'spaced.reply', { tenant: 'acme ', operation: 'support.reply' }),
      obj('override', 'both.support', { tenant: 'acme', operation: 'support.reply', group: 'support' }),
    );
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations/support.reply' });
    await user.click(within(await card('Overrides')).getByRole('button', { name: 'New override' }));
    let drawer = await screen.findByRole('dialog', { name: 'New override' });
    await user.type(within(drawer).getByLabelText('Name'), 'acme-any');
    // The tenant picker trims what is typed, so the form gets the name with no space at either end.
    await user.type(within(drawer).getByRole('combobox', { name: 'Tenant' }), 'acme {Enter}');
    expect(wordsOf(drawer)).toBe('For tenant acme on operation support.reply: sets nothing yet.');

    // Every operation, then One operation again: the operation is to pick, and nothing is filled in for it.
    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Applies to' }), 'Every operation');
    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Applies to' }), 'One operation');
    expect((within(drawer).getByRole('combobox', { name: 'Operation' }) as HTMLInputElement).value).toBe('');
    expect(wordsOf(drawer)).toBe('For tenant acme on an operation not picked yet: sets nothing yet.');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    expect(alertOf(drawer)).toBe('Pick the operation.');
    expect(drawer.querySelector('[data-field="operation"] .field-err')?.textContent).toBe('Pick the operation.');
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    const discard = screen.queryByRole('button', { name: /^Discard/ });
    if (discard) await user.click(discard);
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New override' })).toBeNull());

    // Stored overrides the server would now refuse are said under their field.
    await user.click(screen.getByRole('button', { name: 'Edit override spaced.reply' }));
    drawer = await screen.findByRole('dialog', { name: 'override spaced.reply' });
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer)).toBe('A tenant is at most 256 bytes, with no space at either end.');
    expect(drawer.querySelector('[data-field="tenant"] .field-err')?.textContent).toBe('A tenant is at most 256 bytes, with no space at either end.');
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'override spaced.reply' })).toBeNull());

    await user.click(screen.getByRole('button', { name: 'Edit override both.support' }));
    drawer = await screen.findByRole('dialog', { name: 'override both.support' });
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer)).toBe('An override applies to one operation or one group, not both. Pick one.');
    expect(drawer.querySelector('[data-field="scope"] .field-err')?.textContent)
      .toBe('An override applies to one operation or one group, not both. Pick one.');
    expect(puts(calls)).toHaveLength(0);
  });

  it('creates an override for an entity alone, with no tenant, and says it in words', async () => {
    const store = objects();
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations/support.reply' });
    await user.click(within(await card('Overrides')).getByRole('button', { name: 'New override' }));
    const drawer = await screen.findByRole('dialog', { name: 'New override' });
    await user.type(within(drawer).getByLabelText('Name'), 'user-42-reply');
    await user.type(within(drawer).getByLabelText('Entity'), 'user-42');
    await user.type(within(drawer).getByRole('spinbutton', { name: 'Max tokens' }), '512');
    expect(wordsOf(drawer)).toBe('For entity user-42 on operation support.reply: max tokens 512.');
    expectWords(await review(user, drawer, 'Review and create'));
    const spec = bodyOf(puts(calls).at(-1)!).spec as Record<string, unknown>;
    expect(spec).toMatchObject({ entity: 'user-42', operation: 'support.reply', settings: { max_tokens: 512 } });
    expect(spec.tenant ?? '').toBe('');
    await user.click(within(drawer).getByRole('button', { name: 'Create override' }));
    await waitFor(() => expect(opRows()).toContain('entity user-42max tokens 512Edit'));
  });

  it('keeps the card to what reaches this operation, and says Sets nothing for an override with no settings', async () => {
    const store = objects();
    store.override.push(
      obj('override', 'acme.classify', { tenant: 'acme', operation: 'support.classify', settings: { thinking: 'high' } }),
      obj('override', 'acme.other', { tenant: 'acme', group: 'search', settings: { thinking: 'high' } }),
      obj('override', 'acme.every', { tenant: 'acme' }),
    );
    renderWithApp({ routes: serve(store), hash: '#/operations/support.reply' });
    await card('Overrides');
    expect(opRows()).toEqual([
      'Tenant tenant-7thinking low, requires zero data retention, future_knob setEdit',
      'Tenant acme, entity user-42 for group supportmax tokens 512Edit',
      'Tenant acme for every operationSets nothingEdit',
    ]);
  });
});

describe('override form: a thinking level the server would refuse', () => {
  it('holds the review when the override names a model that lacks its own level', async () => {
    const store = objects();
    store.model.push(obj('model', 'small-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-small' }] }] }));
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations/support.reply' });
    await card('Overrides');
    await user.click(screen.getByRole('button', { name: 'Edit override tenant-7.support.reply' }));
    const drawer = await screen.findByRole('dialog', { name: 'override tenant-7.support.reply' });
    await user.click(within(drawer).getByRole('combobox', { name: 'Model' }));
    await user.click(await screen.findByRole('option', { name: /^small-1/ }));
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const field = drawer.querySelector('[data-field="settings.thinking"]') as HTMLElement;
    expect(await within(field).findByText('small-1 has no thinking control. Clear the thinking level to save.')).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);
  });

  // support.reply runs small-1 here, so tenant-7's calls already ran small-1 at its own low: the server knows that
  // mismatch, and naming small-1 on the override adds none.
  it('saves an override that names the model its calls already ran, at the level they already asked', async () => {
    const store = objects();
    store.model.push(obj('model', 'small-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-small' }] }] }));
    store.operation[0] = obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { model: 'small-1' } });
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations/support.reply' });
    await card('Overrides');
    await user.click(screen.getByRole('button', { name: 'Edit override tenant-7.support.reply' }));
    const drawer = await screen.findByRole('dialog', { name: 'override tenant-7.support.reply' });
    await user.click(within(drawer).getByRole('combobox', { name: 'Model' }));
    await user.click(await screen.findByRole('option', { name: /^small-1/ }));
    const field = drawer.querySelector('[data-field="settings.thinking"]') as HTMLElement;
    expect(field.querySelector('.sf-src')!.textContent).not.toMatch(/does not take/);
    expect(within(field).queryByText(/to save/)).toBeNull();
    await review(user, drawer);
    expect((bodyOf(puts(calls)[0]).spec as { settings: unknown }).settings).toMatchObject({ model: 'small-1', thinking: 'low' });
  });

  it('is refused by the demo in the server\'s words, and a model with the level is not', async () => {
    renderWithApp({ routes: fixtures, hash: '#/operations/support.reply' });
    const path = '/admin/v1/objects/override/tenant-7.support.reply';
    const o = await api.get<{ version: number; spec: { settings: object } }>(path);
    const put = (model: string) => api.send('PUT', path, { spec: { ...o.spec, settings: { ...o.spec.settings, model } }, expected_version: o.version },
      { dryRun: true }).then(() => undefined, (e: unknown) => e);
    const err = await put('small-1');
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).status).toBe(400);
    expect((err as ApiError).message).toBe('override tenant-7.support.reply asks for thinking low, but model small-1 has no thinking control: leave the level unset');
    expect(await put('small-2')).toBeUndefined();
  });
});
