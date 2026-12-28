// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { api, type ApiRequest, ApiError } from '../../api/client';
import { thinkingFixtures } from '../../fixtures/thinking';
import type { FixtureReply, FixtureRoute } from '../../fixtures/transport';
import { asReview, describeChange } from '../../lib/describeChange';
import { LADDER } from '../../lib/thinking';
import { expectFormFirst } from '../../test/formFirst';
import { renderSettled, renderWithApp } from '../../test/render';
import { unfold } from '../../test/unfold';
import { fixtures } from './fixtures';

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

type Obj = ReturnType<typeof obj>;
type Objects = Record<string, Obj[]>;

// REPLY holds what the form does not draw (future_knob) and the settings blocks it draws as a whole (cache,
// privacy), so a write shows each of them kept. Its two variants are the arms of the running experiment
// reply-thinking.
const REPLY = {
  group: 'support', type: 'chat', future_knob: true,
  settings: { model: 'large-1', thinking: 'medium', max_tokens: 1024, cache: { ttl_seconds: 60 }, privacy: { zdr: true } },
  variants: [{ name: 'default', weight: 80 }, { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } }],
};

// objects is a fresh registry for each test: support.reply runs an A/B test, support.classify has no variants.
const objects = (): Objects => ({
  operation: [obj('operation', 'support.reply', REPLY, 3), obj('operation', 'support.classify', { group: 'support', type: 'chat' })],
  group: [obj('group', 'support', { settings: { model: 'small-1' } }, 2), obj('group', 'demo', {})],
  model: [
    obj('model', 'large-1', {
      types: ['chat'], capabilities: { thinking_levels: ['low', 'medium', 'high'] }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }],
    }),
    obj('model', 'small-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-small' }] }] }),
  ],
  settings: [obj('settings', 'project', { defaults: { thinking: 'low' } })],
});

// USERS are the objects that still name an operation, as the server's refusal of a delete names them.
const USERS: Record<string, string[]> = { 'support.reply': ['experiment reply-thinking'] };

// serve answers the registry reads and writes from store, as the server would: a write checks the version it
// was read at and a real one is stored; an operation an experiment uses cannot be deleted. reply-thinking runs
// on support.reply.
function serve(store: Objects): FixtureRoute[] {
  const find = (kind: string, name: string) => store[kind]?.find((o) => o.name === name);
  return [
    {
      method: 'GET', path: '/admin/v1/experiments',
      reply: (req) => ({
        body: {
          experiments: req.query.get('operation') === 'support.reply' && req.query.get('state') === 'running'
            ? [{ name: 'reply-thinking', spec: { operation: 'support.reply', state: 'running' } }] : [],
        },
      }),
    },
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
              reason: req.headers['X-Bobr-Reason'], actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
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
        if (USERS[name]) return { status: 409, body: { error: { code: 'conflict', message: `${kind} ${name} is still used by ${USERS[name].join(', ')}` } } };
        if (Number(req.query.get('expected_version')) !== current.version) {
          return { status: 409, body: { error: { code: 'conflict', message: `${kind} ${name} changed` } } };
        }
        store[kind] = store[kind].filter((o) => o.name !== name);
        return {
          body: {
            object: { ...current, version: current.version + 1 },
            change: {
              id: 98, project: 'demo', kind, name, version: current.version + 1, before: current.spec, after: null,
              reason: req.headers['X-Bobr-Reason'], actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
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
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: Record<string, unknown>; expected_version: number };
const linesOf = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent);
const footOf = (drawer: HTMLElement) => drawer.querySelector('.oe-foot') as HTMLElement;
const nameOf = (drawer: HTMLElement, n: number) => within(drawer).getByLabelText(`Name of variant ${n}`) as HTMLInputElement;
const weightOf = (drawer: HTMLElement, n: number) => within(drawer).getByLabelText(`Weight of variant ${n}`) as HTMLInputElement;
const rowOf = (drawer: HTMLElement, n: number) => nameOf(drawer, n).closest('tr') as HTMLElement;

// said is what the review says for a change, as describeChange words it, with the backticks
// ChangeLine draws as mono taken out.
const said = (...change: Parameters<typeof describeChange>) => asReview(savedAs(...change));
// savedAs is what the history says for it once it is stored.
const savedAs = (...change: Parameters<typeof describeChange>) => describeChange(...change).map((l) => l.replace(/`/g, ''));

// noJson: what a person reads holds no JSON, no braces and no quoted keys.
const noJson = (el: HTMLElement) => expect(el.textContent).not.toMatch(/[{}]|"\w+":/);

// fromMore opens the drawer's More menu and picks the item whose name matches label.
async function fromMore(user: UserEvent, drawer: HTMLElement, label: RegExp) {
  await user.click(within(drawer).getByRole('button', { name: 'More' }));
  await user.click(await screen.findByRole('menuitem', { name: label }));
}

async function openEdit(user: UserEvent, name: string, button = 'Edit'): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: button }));
  const drawer = await screen.findByRole('dialog', { name: `operation ${name}` });
  // The tests through this helper reach fields in every section. "what is open and what is folded" below tests
  // the folds as the form draws them.
  unfold(drawer);
  return drawer;
}

async function review(user: UserEvent, drawer: HTMLElement) {
  await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
  await within(drawer).findByText(/dry run/);
  return linesOf(drawer);
}

async function reviewAndSave(user: UserEvent, drawer: HTMLElement, verb: string) {
  const lines = await review(user, drawer);
  await user.click(within(drawer).getByRole('button', { name: verb }));
  return lines;
}

async function setNumber(user: UserEvent, input: HTMLElement, value: string) {
  await user.clear(input);
  await user.type(input, value);
}

describe('operation form', () => {
  it('takes a group typed in, and says the server refuses a group with no object until it is added', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.classify' });
    const drawer = await openEdit(user, 'support.classify');
    await user.clear(within(drawer).getByRole('combobox', { name: 'Group' }));
    await user.type(within(drawer).getByRole('combobox', { name: 'Group' }), 'billing');
    await user.click(await within(drawer).findByRole('option', { name: 'Use "billing"' }));
    expect(within(drawer).getByText(
      'There is no group billing yet, and bobr refuses an operation in a group that does not exist. Add the group first, with New group on the Operations screen.',
    )).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);
  });

  it('edits an operation and writes back the cache, the privacy and a key the form does not show', async () => {
    const store = objects();
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    expectFormFirst(drawer);
    await user.click(within(drawer).getByRole('switch', { name: 'Refuse batch jobs' }));
    const lines = await reviewAndSave(user, drawer, 'Save operation');
    expect(lines).toEqual(said('operation', REPLY, { ...REPLY, no_batch: true }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(bodyOf(puts(calls).at(-1)!)).toEqual({ spec: { ...REPLY, no_batch: true }, expected_version: 3 });
    // The save is said once, by the toast: the page has no status line of its own.
    expect(screen.getAllByRole('status').map((el) => el.textContent).filter(Boolean)).toEqual(['Saved the operation support.reply.']);
    expect(screen.getByText('support.reply', { selector: '.toast .nm' })).toBeTruthy();
    expect(document.querySelector('.rg-done')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Edit' }));
  });

  it('offers only the levels of the model the operation and its variants run, in the vendors\' words', async () => {
    // The demo's levels: large-1 has low, medium and high, and fake-c is sent High for medium.
    const { user } = renderWithApp({ routes: [...serve(objects()), ...thinkingFixtures()], hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    const levels = (el: HTMLElement) => [...(el.querySelector('[data-field$="settings.thinking"] select') as HTMLSelectElement).options].map((o) => o.textContent);
    await waitFor(() => expect(levels(drawer)).toEqual(['Not set', 'Low', 'Medium', 'High']));
    expect(within(drawer.querySelector('[data-field="settings.thinking"]') as HTMLElement)
      .getByText('fake-a gets Medium, fake-b gets Medium, fake-c gets High')).toBeTruthy();
    // A variant runs the model it inherits from the operation.
    await user.click(within(drawer).getByRole('button', { name: 'Settings of variant 2' }));
    const own = within(drawer).getByRole('group', { name: 'Settings of variant low-thinking' });
    await waitFor(() => expect(levels(own)).toEqual(['Not set', 'Low', 'Medium', 'High']));
  });

  it('marks the pickers whose values are model names, so they draw them in mono, and leaves the group in the text face', async () => {
    const { user } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    for (const f of ['budget_model', 'settings.model']) {
      expect(drawer.querySelector(`[data-field="${f}"] .combo`)?.classList.contains('sf-name')).toBe(true);
    }
    // A group's name is a name, as the page's header writes it: no code font.
    expect((within(drawer).getByRole('combobox', { name: 'Group' }) as HTMLInputElement).value).toBe('support');
    expect(drawer.querySelector('[data-field="group"] .combo')?.classList.contains('sf-name')).toBe(false);
  });

  it('picks a thinking level and a max tokens, and says both in the review', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Thinking' }), 'High');
    await setNumber(user, within(drawer).getByLabelText('Max tokens'), '2048');
    const after = { ...REPLY, settings: { ...REPLY.settings, thinking: 'high', max_tokens: 2048 } };
    expect(await review(user, drawer)).toEqual(said('operation', REPLY, after));
    expect(drawer.querySelector('.oe-notice')).toBeNull();
    expect(bodyOf(puts(calls)[0]).spec.settings).toEqual(after.settings);
  });

  it('turns thinking off on a model with no thinking control: the form says a stored level is ignored, and Clear removes it', async () => {
    const store = objects();
    // support.tag runs small-1, which lists no thinking level, and sets thinking low anyway (the CLI wrote it).
    const tag = { group: 'support', type: 'chat', settings: { model: 'small-1', thinking: 'low' } };
    store.operation.push(obj('operation', 'support.tag', tag));
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations/support.tag' });
    // The Settings card leaves the model and the level to the cards above it, so the page says each once.
    const settings = (await screen.findByRole('heading', { name: 'Settings' })).closest('.card') as HTMLElement;
    const rows = [...settings.querySelectorAll('.rg-kvr dt')].map((dt) => dt.textContent);
    expect(rows).not.toContain('Thinking');
    expect(rows).not.toContain('Model');

    const drawer = await openEdit(user, 'support.tag');
    const select = within(drawer).getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;
    await waitFor(() => expect(select.disabled).toBe(true));
    expect(select.value).toBe('low');
    const thinking = drawer.querySelector('[data-field="settings.thinking"]') as HTMLElement;
    expect(within(thinking).getByText('bobr sends small-1 no thinking level. Pick a model that lists thinking levels to set one.')).toBeTruthy();
    expect(thinking.querySelector('.sf-src')!.textContent).toBe('Set here: Low, but this model ignores it');
    await user.click(within(drawer).getByRole('button', { name: 'Clear Thinking' }));
    expect(await review(user, drawer)).toEqual(said('operation', tag, { ...tag, settings: { model: 'small-1' } }));
    expect(bodyOf(puts(calls)[0]).spec.settings).toEqual({ model: 'small-1' });
  });

  it('saves another change to an operation whose stored level its model lacks, and keeps the level', async () => {
    // The server knows a mismatch already stored, so it never holds an unrelated write: nor does the form.
    const store = objects();
    const tag = { group: 'support', type: 'chat', settings: { model: 'small-1', thinking: 'low' } };
    store.operation.push(obj('operation', 'support.tag', tag));
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations/support.tag' });
    const drawer = await openEdit(user, 'support.tag');
    const thinking = drawer.querySelector('[data-field="settings.thinking"]') as HTMLElement;
    await waitFor(() => expect(thinking.querySelector('.sf-src')!.textContent).toBe('Set here: Low, but this model ignores it'));
    await setNumber(user, within(drawer).getByLabelText('Max tokens'), '2048');
    await review(user, drawer);
    expect(within(thinking).queryByText(/to save/)).toBeNull();
    expect(bodyOf(puts(calls)[0]).spec.settings).toEqual({ model: 'small-1', thinking: 'low', max_tokens: 2048 });
  });

  it('adds a variant to an empty table as default and a new row at weight 1 each, half the calls each, and writes both', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.classify' });
    const drawer = await openEdit(user, 'support.classify');
    expect(within(drawer).getByText('No variants: one variant named default gets every call.')).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: 'Add variant' }));
    expect(nameOf(drawer, 1).value).toBe('default');
    expect(weightOf(drawer, 1).value).toBe('1');
    expect(nameOf(drawer, 2).value).toBe('');
    expect(weightOf(drawer, 2).value).toBe('1');
    expect(document.activeElement).toBe(nameOf(drawer, 2));
    expect(within(rowOf(drawer, 1)).getByText('50%')).toBeTruthy();
    expect(within(rowOf(drawer, 2)).getByText('50%')).toBeTruthy();
    expect(within(rowOf(drawer, 1)).getByText("Runs the operation's settings")).toBeTruthy();
    await user.type(nameOf(drawer, 2), 'b');

    const lines = await reviewAndSave(user, drawer, 'Save operation');
    expect(lines).toEqual(said('operation', { group: 'support', type: 'chat' }, bodyOf(puts(calls).at(-1)!).spec));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(bodyOf(puts(calls).at(-1)!).spec).toEqual({
      group: 'support', type: 'chat', variants: [{ name: 'default', weight: 1 }, { name: 'b', weight: 1 }],
    });
  });

  it('adds one row at weight 1 to a table that has rows, and an emptied table writes no variants', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    await user.click(within(drawer).getByRole('button', { name: 'Add variant' }));
    expect(within(drawer).getAllByRole('textbox', { name: /^Name of variant/ })).toHaveLength(3);
    expect(weightOf(drawer, 3).value).toBe('1');
    for (const n of [3, 2, 1]) await user.click(within(drawer).getByRole('button', { name: `Remove variant ${n}` }));
    expect(document.activeElement).toBe(within(drawer).getByRole('button', { name: 'Add variant' }));
    await review(user, drawer);
    expect(bodyOf(puts(calls)[0]).spec).not.toHaveProperty('variants');
  });

  it('refuses an empty or repeated variant name, a name that is no name and weights adding up to 0 before any request', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.classify' });
    const drawer = await openEdit(user, 'support.classify');
    await user.click(within(drawer).getByRole('button', { name: 'Add variant' }));
    const go = () => user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const alert = () => within(footOf(drawer)).getByRole('alert').textContent;

    await go();
    expect(alert()).toBe('Name variant 2, or remove it.');
    expect(document.activeElement).toBe(nameOf(drawer, 2));
    await user.type(nameOf(drawer, 2), 'default');
    await go();
    expect(alert()).toBe('Two variants are named default. Give each its own name.');
    expect(nameOf(drawer, 2).getAttribute('aria-invalid')).toBe('true');
    await user.clear(nameOf(drawer, 2));
    await user.type(nameOf(drawer, 2), 'Big B');
    await go();
    expect(alert()).toBe('A variant name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.');
    await user.clear(nameOf(drawer, 2));
    await user.type(nameOf(drawer, 2), 'b');
    await setNumber(user, weightOf(drawer, 1), '0');
    await setNumber(user, weightOf(drawer, 2), '0');
    expect(within(rowOf(drawer, 1)).getByText('0%')).toBeTruthy();
    await go();
    expect(alert()).toBe('The weights must add up to more than 0: give at least one variant a weight.');
    expect(document.activeElement).toBe(weightOf(drawer, 1));
    expect(puts(calls)).toHaveLength(0);
  });

  it('says every problem at once: the footer shows the first and how many more, and marks each field', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.classify' });
    const drawer = await openEdit(user, 'support.classify');
    await user.click(within(drawer).getByRole('button', { name: 'Add variant' }));
    await setNumber(user, weightOf(drawer, 1), '0');
    await setNumber(user, weightOf(drawer, 2), '0');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const alert = within(footOf(drawer)).getByRole('alert');
    expect(alert.textContent).toContain('Name variant 2, or remove it.');
    expect(alert.textContent).toContain('1 more problem to fix.');
    expect(nameOf(drawer, 2).getAttribute('aria-invalid')).toBe('true');
    expect(weightOf(drawer, 1).getAttribute('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(nameOf(drawer, 2));
    // Both show under the table in the rows' order, and each marked field points at them.
    const err = drawer.querySelector('.of-vars > .field-err') as HTMLElement;
    expect([...err.children].map((c) => c.textContent)).toEqual([
      'The weights must add up to more than 0: give at least one variant a weight.', 'Name variant 2, or remove it.',
    ]);
    expect(nameOf(drawer, 2).getAttribute('aria-describedby')).toBe(err.id);
    expect(weightOf(drawer, 1).getAttribute('aria-describedby')).toContain(err.id);
    expect(puts(calls)).toHaveLength(0);
  });

  it('opens a variant\'s own settings under its row, inheriting from the operation, with no eval gate', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    expect(within(rowOf(drawer, 2)).getByText('Thinking low')).toBeTruthy();
    const toggle = within(drawer).getByRole('button', { name: 'Settings of variant 2' });
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    await user.click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    const own = within(drawer).getByRole('group', { name: 'Settings of variant low-thinking' });
    // Each field of a variant's form is marked with its full path, apart from the operation's own fields.
    expect(own.querySelector('[data-field="variants.1.settings.thinking"] .sf-src')?.textContent).toBe('Set here, over Medium from the operation');
    expect(own.querySelector('[data-field="variants.1.settings.model"]')).toBeTruthy();
    expect(own.querySelector('[data-field="settings.model"], [data-field="model"]')).toBeNull();
    expect(drawer.querySelectorAll('[data-field="settings.model"]')).toHaveLength(1);
    expect(own.querySelector('[data-field$="eval_gate"]')).toBeNull();
    await user.selectOptions(within(own).getByRole('combobox', { name: 'Thinking' }), 'High');
    expect(within(rowOf(drawer, 2)).getByText('Thinking high')).toBeTruthy();
    const lines = await review(user, drawer);
    expect(lines).toEqual(said('operation', REPLY, bodyOf(puts(calls).at(-1)!).spec));
    expect((bodyOf(puts(calls)[0]).spec.variants as unknown[])[1]).toEqual({ name: 'low-thinking', weight: 20, settings: { thinking: 'high' } });
  });

  it('renames a variant that has settings and a key the form does not know, and writes the whole variant', async () => {
    const store = objects();
    const arm = { name: 'low-thinking', weight: 20, settings: { thinking: 'low', max_tokens: 512, future_setting: 'x' }, future_arm: { on: true } };
    store.operation[0] = obj('operation', 'support.reply', { ...REPLY, variants: [REPLY.variants[0], arm] }, 3);
    const { user, calls } = renderWithApp({ routes: serve(store), hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    await user.clear(nameOf(drawer, 2));
    await user.type(nameOf(drawer, 2), 'low-think');
    await review(user, drawer);
    expect(bodyOf(puts(calls)[0]).spec.variants).toEqual([{ name: 'default', weight: 80 }, { ...arm, name: 'low-think' }]);
  });

  it('warns in the review that a running experiment\'s split changes, and that turning on sensitive deletes stored text', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    await setNumber(user, weightOf(drawer, 2), '60');
    expect(within(rowOf(drawer, 2)).getByText('43%')).toBeTruthy();
    await user.click(within(drawer).getByRole('switch', { name: 'Sensitive' }));
    const lines = await review(user, drawer);
    expect(lines).toEqual(said('operation', REPLY, bodyOf(puts(calls).at(-1)!).spec));
    expect([...drawer.querySelectorAll('.oe-notice p')].map((p) => p.textContent)).toEqual([
      'Experiment reply-thinking is running on this operation: changing variants or weights changes its split.',
      'Turning on sensitive deletes the text already stored for this operation.',
    ]);
  });

  it('warns a running experiment when a variant\'s settings change, and not when nothing of the variants does', async () => {
    const { user } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    let drawer = await openEdit(user, 'support.reply');
    await user.click(within(drawer).getByRole('switch', { name: 'Refuse batch jobs' }));
    await review(user, drawer);
    expect(drawer.querySelector('.oe-notice')).toBeNull();
    await user.click(within(drawer).getByRole('button', { name: 'Back' }));
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await user.click(await screen.findByRole('button', { name: 'Discard changes' }));

    drawer = await openEdit(user, 'support.reply');
    await user.click(within(drawer).getByRole('button', { name: 'Settings of variant 2' }));
    await user.selectOptions(within(within(drawer).getByRole('group', { name: 'Settings of variant low-thinking' })).getByRole('combobox', { name: 'Thinking' }), 'High');
    await review(user, drawer);
    expect(drawer.querySelector('.oe-notice')?.textContent)
      .toBe('Experiment reply-thinking is running on this operation: changing variants or weights changes its split.');
  });

  it('deletes an operation from the More menu with the version and no note, then goes to the list', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.classify' });
    const drawer = await openEdit(user, 'support.classify');
    await fromMore(user, drawer, /^Delete operation/);
    const confirm = await screen.findByRole('dialog', { name: 'Delete operation support.classify?' });
    expect(within(confirm).getByLabelText('Note (optional)')).toBeTruthy();
    await user.click(within(confirm).getByRole('button', { name: 'Delete operation' }));
    await waitFor(() => expect(location.hash).toBe('#/operations'));
    const del = calls.filter((c) => c.method === 'DELETE').at(-1)!;
    expect(del.path).toBe('/admin/v1/objects/operation/support.classify');
    expect(del.query.get('expected_version')).toBe('1');
    expect(del.headers['X-Bobr-Reason'] ?? '').toBe('');
    expect(await screen.findByRole('link', { name: 'support.reply' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'support.classify' })).toBeNull();
  });

  it('shows the refusal of a delete as the server says it, and stays on the page', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    await fromMore(user, drawer, /^Delete operation/);
    const confirm = await screen.findByRole('dialog', { name: 'Delete operation support.reply?' });
    await user.click(within(confirm).getByRole('button', { name: 'Delete operation' }));
    expect(await within(confirm).findByText('operation support.reply is still used by experiment reply-thinking')).toBeTruthy();
    expect(calls.filter((c) => c.method === 'DELETE').at(-1)!.query.get('expected_version')).toBe('3');
    expect(location.hash).toBe('#/operations/support.reply');
  });

  it('locks Sensitive and Model when a budget runs out below the admin role', async () => {
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...serve(objects())], hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    expect((within(drawer).getByRole('switch', { name: 'Sensitive' }) as HTMLButtonElement).disabled).toBe(true);
    expect((within(drawer).getByRole('combobox', { name: 'Model when a budget runs out' }) as HTMLInputElement).disabled).toBe(true);
    expect((within(drawer).getByRole('switch', { name: 'Refuse batch jobs' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('opens the editor at the model, the thinking level or the variants from the cards', async () => {
    const { user } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const closed = () => waitFor(() => expect(screen.queryByRole('dialog', { name: 'operation support.reply' })).toBeNull());
    const field = () => document.activeElement?.closest('[data-field]')?.getAttribute('data-field');
    let drawer = await openEdit(user, 'support.reply', 'Change thinking');
    await waitFor(() => expect(document.activeElement).toBe(within(drawer).getByRole('combobox', { name: 'Thinking' })));
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await closed();
    drawer = await openEdit(user, 'support.reply', 'Change model');
    await waitFor(() => expect(field()).toBe('settings.model'));
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await closed();
    drawer = await openEdit(user, 'support.reply', 'Change settings');
    await waitFor(() => expect(field()).toBe('settings.model'));
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await closed();
    drawer = await openEdit(user, 'support.reply', 'Edit variants');
    await waitFor(() => expect(document.activeElement).toBe(nameOf(drawer, 1)));
  });

  it('refuses on the demo to delete an operation an experiment and overrides still name, as the server does', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    await fromMore(user, drawer, /^Delete operation/);
    const confirm = await screen.findByRole('dialog', { name: 'Delete operation support.reply?' });
    await user.click(within(confirm).getByRole('button', { name: 'Delete operation' }));
    expect(await within(confirm).findByText(
      'operation support.reply is still used by experiment reply-thinking, override tenant-7.support.reply, override tenant-ap.support.reply',
    )).toBeTruthy();
  });

  it('copies the stored operation as JSON from the More menu, and keeps the drawer and its edits', async () => {
    const { user } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const writeText = vi.fn<(text: string) => Promise<void>>(async () => undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    const drawer = await openEdit(user, 'support.reply');
    await user.click(within(drawer).getByRole('switch', { name: 'Refuse batch jobs' }));
    await user.click(within(drawer).getByRole('button', { name: 'More' }));
    const items = within(await screen.findByRole('menu')).getAllByRole('menuitem');
    expect(items).toHaveLength(2);
    expect(items[0].textContent).toContain('Copy as JSON');
    expect(items[0].textContent).toContain('A read-only copy, for the API');
    expect(items[1].textContent).toContain('Delete operation');
    await user.click(items[0]);
    // The stored spec, not the draft: the copy is what the API holds.
    expect(writeText).toHaveBeenCalledWith(JSON.stringify(REPLY, null, 2));
    expect(await within(drawer).findByText('Copied the operation as JSON.')).toBeTruthy();
    expect(within(drawer).getByRole('switch', { name: 'Refuse batch jobs' }).getAttribute('aria-checked')).toBe('true');
  });

  it('runs acceptance step 3 on the demo: change the model in the form, no note, save; history says it in a sentence; no JSON on the way', async () => {
    const { user, calls } = renderWithApp({ routes: fixtures, hash: '#/operations/support.classify' });
    const drawer = await openEdit(user, 'support.classify', 'Change model');
    expectFormFirst(drawer);
    noJson(drawer);
    await user.click(within(drawer).getByRole('combobox', { name: 'Model' }));
    await user.click(await screen.findByRole('option', { name: /^large-1/ }));
    const lines = await review(user, drawer);
    noJson(drawer);
    const dry = puts(calls).at(-1)!;
    expect(dry.query.get('dry_run')).toBe('true');
    expect(dry.headers['X-Bobr-Reason']).toBeUndefined();
    const after = bodyOf(dry).spec as { settings: Record<string, unknown> };
    expect(after.settings.model).toBe('large-1');
    const before = JSON.parse(JSON.stringify(after)) as typeof after;
    delete before.settings.model;
    expect(lines).toEqual(said('operation', before, after));
    expect(lines.join(' ')).toContain('large-1');
    // The model is a name: the text face, and no link, which would leave the form. Nothing of the review is in the code font.
    expect([...drawer.querySelectorAll('.oe-lines .nm')].map((n) => n.textContent)).toEqual(['large-1']);
    expect(drawer.querySelector('.oe-lines .mono, .oe-lines a')).toBeNull();
    expect((within(drawer).getByLabelText('Note (optional)') as HTMLInputElement).value).toBe('');
    await user.click(within(drawer).getByRole('button', { name: 'Save operation' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const saved = puts(calls).at(-1)!;
    expect(saved.query.has('dry_run')).toBe(false);
    expect(saved.headers['X-Bobr-Reason'] ?? '').toBe('');
    expect(screen.getAllByRole('status').map((el) => el.textContent).filter(Boolean)).toEqual(['Saved the operation support.classify.']);
    // A toast names what it saved in the text face too.
    expect(screen.getAllByRole('status').flatMap((el) => [...el.querySelectorAll('.nm, .mono')].map((n) => [n.className, n.textContent]))).toEqual([['nm', 'support.classify']]);

    await user.click(screen.getAllByRole('link', { name: 'Changes' })[0]);
    await waitFor(() => expect(document.querySelector('.chg')?.textContent).toContain('v5'));
    const entry = document.querySelector('.chg') as HTMLElement;
    for (const l of savedAs('operation', before, after)) expect(entry.textContent).toContain(l);
    expect(entry.textContent).not.toContain('Note:');
    noJson(entry);
  });

  it('deletes an operation nothing uses on the demo, and keeps it in the history', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/operations/search.embed' });
    const drawer = await openEdit(user, 'search.embed');
    await fromMore(user, drawer, /^Delete operation/);
    const confirm = await screen.findByRole('dialog', { name: 'Delete operation search.embed?' });
    await user.click(within(confirm).getByRole('button', { name: 'Delete operation' }));
    await waitFor(() => expect(location.hash).toBe('#/operations'));
    await screen.findByRole('link', { name: 'support.reply' });
    expect(screen.queryByRole('link', { name: 'search.embed' })).toBeNull();
    // The history keeps the delete as a change to nothing, with no note, so it can be reverted.
    const log = fixtures.find((f) => f.method === 'GET' && f.path === '/admin/v1/changes')!;
    const query = new URLSearchParams({ kind: 'operation', name: 'search.embed' });
    const { body } = await log.reply({ method: 'GET', path: '/admin/v1/changes', query, headers: {} }, null) as { body: { changes: { after: unknown; reason?: string }[] } };
    expect(body.changes[0].after).toBeNull();
    expect(body.changes[0].reason ?? '').toBe('');
  });
});

// LEVELS is this file's own answer of GET /admin/v1/thinking/levels, so the words on the Thinking card are these
// and not the demo's: large-1 has four levels and its two vendors word max apart, small-1 has two, mid-1 none,
// off-1 only none.
// send words each level asked as the vendor does, a level it lacks as high.
const send = (words: Record<string, string>) =>
  LADDER.map((level) => ({ level, sent: level in words ? level : 'high', word: words[level] ?? words.high ?? '', wire: '' }));
const LEVELS = {
  models: [
    {
      name: 'large-1', model: 'large-1', levels: ['low', 'medium', 'high', 'max'], vendors: [
        { vendor: 'fake-a', vendor_model: 'a-large', tier: 0, lane: 'sync', sends: send({ low: 'Low', medium: 'Medium', high: 'High', max: 'Xhigh' }) },
        { vendor: 'fake-b', vendor_model: 'b-large', tier: 0, lane: 'sync', sends: send({ low: 'Low', medium: 'Medium', high: 'High', max: 'Max' }) },
      ],
    },
    {
      name: 'small-1', model: 'small-1', levels: ['low', 'high'], vendors: [
        { vendor: 'fake-c', vendor_model: 'c-small', tier: 0, lane: 'sync', sends: send({ low: 'Low', high: 'High' }) },
      ],
    },
    { name: 'mid-1', model: 'mid-1', levels: [], vendors: [{ vendor: 'fake-a', vendor_model: 'a-mid', tier: 0, lane: 'sync', sends: send({}) }] },
    {
      name: 'off-1', model: 'off-1', levels: ['none'], vendors: [{
        vendor: 'fake-a', vendor_model: 'a-off', tier: 0, lane: 'sync',
        sends: LADDER.map((level) => (level === 'none'
          ? { level, sent: 'none', word: 'None', wire: '' } : { level, sent: '', word: '', wire: '' })),
      }],
    },
  ],
};
const levelsRoute = (status = 200): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/thinking/levels',
  reply: (req: ApiRequest) => {
    if (status !== 200) return { status, body: { error: { code: 'internal', message: 'levels are down' } } };
    const m = LEVELS.models.find((x) => x.name === req.query.get('model'));
    return m ? { body: { models: [m] } } : { status: 404, body: { error: { code: 'not_found', message: 'no such model' } } };
  },
});

// thinkingCard renders an operation on model at thinking level, with the levels route first, once every answer
// is drawn, and finds its Thinking card.
async function thinkingCard(model: string, level: string, levels = levelsRoute()) {
  const store = objects();
  store.model.push(obj('model', 'mid-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-mid' }] }] }));
  store.operation.push(obj('operation', 'agents.plan', { group: 'support', type: 'chat', settings: { model, thinking: level } }));
  const { calls } = await renderSettled({ routes: [levels, ...serve(store)], hash: '#/operations/agents.plan' });
  const card = (await screen.findByText('Thinking', { selector: 'h2' })).closest('.card') as HTMLElement;
  return { card, asked: calls.filter((c) => c.path === '/admin/v1/thinking/levels').map((c) => c.query.get('model')) };
}

const steps = (card: HTMLElement) => [...card.querySelectorAll('.lad-l span')].map((s) => s.textContent);
// filled is which segments of the card's scale are filled, by place: the picked level's alone, never the ones under it.
const filled = (card: HTMLElement) => [...card.querySelectorAll('.ladder i')].flatMap((s, i) => (s.classList.contains('f') ? [i] : []));

describe('operation page in words', () => {
  it("links the names in a drawer's source line: the inherited model and the group it comes from", async () => {
    // A fresh registry: the demo store keeps what the tests above wrote to support.classify.
    const { user } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.classify' });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'operation support.classify' });
    const src = drawer.querySelector('[data-field="settings.model"] .sf-src') as HTMLElement;
    expect(src.textContent).toBe('Inherited: small-1, from group support');
    expect(within(src).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
    expect(within(src).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
    // The model and the group are names, both plain.
    expect([...src.querySelectorAll('a')].map((a) => a.className)).toEqual(['ent', 'ent']);
  });

  it("links the model the Thinking card's warning names, and keeps the line of what each vendor is sent plain", async () => {
    const { card } = await thinkingCard('small-1', 'medium');
    const warn = await within(card).findByText((_, el) => el?.textContent === 'small-1 does not have Medium. Calls send High.');
    const link = within(warn).getByRole('link', { name: 'small-1' });
    expect([link.getAttribute('href'), link.className]).toEqual(['#/models/small-1', 'ent']);
    cleanup();
    const other = (await thinkingCard('large-1', 'max')).card;
    expect((await within(other).findByText('fake-a gets Xhigh, fake-b gets Max')).querySelector('a')).toBeNull();
  });

  it("links each vendor of an operation's settings", async () => {
    renderWithApp({ routes: fixtures, hash: '#/operations/lead.fit' });
    // In the Settings card a vendor order is names in a line; the Model card over it draws the route's vendors as tags.
    await waitFor(() => expect(document.querySelector('.rg-set:not(.op-model) a[href="#/vendors/fake-b"]')).not.toBeNull());
    expect(document.querySelector('.rg-set:not(.op-model) a[href="#/vendors/fake-b"]')?.className).toBe('ent');
    expect(document.querySelector('.op-model a[href="#/vendors/fake-b"]')?.className).toBe('chip ol');
  });

  it("draws the model's levels in its vendor's words on the Thinking card, and what each vendor is sent", async () => {
    const { card, asked } = await thinkingCard('large-1', 'max');
    expect(asked).toContain('large-1');
    await waitFor(() => expect(steps(card)).toEqual(['Low', 'Medium', 'High', 'Xhigh']));
    expect(card.querySelector('.rg-level')?.textContent).toBe('Xhigh');
    expect(within(card).getByText('fake-a gets Xhigh, fake-b gets Max')).toBeTruthy();
    expect(card.querySelectorAll('.ladder i')).toHaveLength(4);
    expect(filled(card)).toEqual([3]);
    expect((card.querySelector('.ladder') as HTMLElement).style.getPropertyValue('--n')).toBe('4');
    expect(card.querySelector('.rg-warn')).toBeNull();
  });

  it('says on the Thinking card when the level set is not one the model has, and what calls send', async () => {
    const { card } = await thinkingCard('small-1', 'medium');
    const warn = await within(card).findByText((_, el) => el?.textContent === 'small-1 does not have Medium. Calls send High.');
    expect(warn.querySelector('a.ent')?.textContent).toBe('small-1');
    expect(steps(card)).toEqual(['Low', 'High']);
    expect(card.querySelector('.rg-level')?.textContent).toBe('High');
    expect(within(card).getByText('Sent as High')).toBeTruthy();
    expect(filled(card)).toEqual([1]);
  });

  it('says on the Thinking card that a level set on a model with no thinking control is not sent', async () => {
    const { card } = await thinkingCard('mid-1', 'low');
    await within(card).findByText('This model has no thinking control. The level set here is not sent.');
    expect(card.querySelector('.ladder')).toBeNull();
  });

  it('says nothing is unsent on the Thinking card for none on a model with no thinking control', async () => {
    // None is what such a model gets, as the Operations list says (levelShown in web/src/lib/thinking.ts).
    const { card } = await thinkingCard('mid-1', 'none');
    await within(card).findByText('This model has no thinking control.');
    expect(card.textContent).not.toContain('not sent');
  });

  it('says on the Thinking card that an inherited level on a model with no thinking control is not sent', async () => {
    // agents.plan sets no level of its own: the project defaults' low reaches it.
    const store = objects();
    store.model.push(obj('model', 'mid-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-mid' }] }] }));
    store.operation.push(obj('operation', 'agents.plan', { group: 'support', type: 'chat', settings: { model: 'mid-1' } }));
    await renderSettled({ routes: [levelsRoute(), ...serve(store)], hash: '#/operations/agents.plan' });
    const card = (await screen.findByText('Thinking', { selector: 'h2' })).closest('.card') as HTMLElement;
    await within(card).findByText('This model has no thinking control. The level it inherits is not sent.');
  });

  it('says on the Thinking card that the level its only variant sets is set here, not inherited', async () => {
    // One variant: every call runs it, so the card reads its settings, and its level is the operation's own.
    const store = objects();
    store.model.push(obj('model', 'mid-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-mid' }] }] }));
    store.operation.push(obj('operation', 'agents.plan', {
      group: 'support', type: 'chat', settings: { model: 'mid-1' }, variants: [{ name: 'only', weight: 1, settings: { thinking: 'low' } }],
    }));
    await renderSettled({ routes: [levelsRoute(), ...serve(store)], hash: '#/operations/agents.plan' });
    const card = (await screen.findByText('Thinking', { selector: 'h2' })).closest('.card') as HTMLElement;
    await within(card).findByText('This model has no thinking control. The level set here is not sent.');
  });

  it("draws the Thinking card in the operation's vendor order: the first vendor's words, and only the vendors it calls", async () => {
    // fake-b first: its word for max is Max, where fake-a's is Xhigh.
    const store = objects();
    store.model[0] = obj('model', 'large-1', {
      types: ['chat'], capabilities: { thinking_levels: ['low', 'medium', 'high', 'max'] },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }, { vendor: 'fake-b', vendor_model: 'b-large' }] }],
    });
    store.operation.push(obj('operation', 'agents.plan', {
      group: 'support', type: 'chat', settings: { model: 'large-1', vendors: ['fake-b', 'fake-a'], thinking: 'max' },
    }));
    await renderSettled({ routes: [levelsRoute(), ...serve(store)], hash: '#/operations/agents.plan' });
    const card = (await screen.findByText('Thinking', { selector: 'h2' })).closest('.card') as HTMLElement;
    await waitFor(() => expect(steps(card)).toEqual(['Low', 'Medium', 'High', 'Max']));
    expect(card.querySelector('.rg-level')?.textContent).toBe('Max');
    expect(within(card).getByText('fake-b gets Max, fake-a gets Xhigh')).toBeTruthy();
  });

  it("names on the demo's agents.plan Thinking card only the vendors its order calls", async () => {
    // agents.plan sets fake-c, then fake-a: fake-c sends medium as high, so medium reads bobr's Medium, and high is
    // sent High by both.
    await renderSettled({ routes: [...fixtures, ...thinkingFixtures()], hash: '#/operations/agents.plan' });
    const card = (await screen.findByText('Thinking', { selector: 'h2' })).closest('.card') as HTMLElement;
    await waitFor(() => expect(steps(card)).toEqual(['Low', 'Medium', 'High']));
    expect(within(card).getByText('Sent as High')).toBeTruthy();
    expect(card.textContent).not.toContain('fake-b');
  });

  it("keeps bobr's six levels on the Thinking card while the levels cannot be read", async () => {
    const { card, asked } = await thinkingCard('large-1', 'high', levelsRoute(500));
    // The levels were asked for and refused before the card is read.
    expect(asked).toContain('large-1');
    expect(card.querySelector('.rg-level')?.textContent).toBe('High');
    expect(steps(card)).toEqual(['None', 'Minimal', 'Low', 'Medium', 'High', 'Max']);
    expect(filled(card)).toEqual([4]);
    expect(within(card).queryByText(/Sent as|gets/)).toBeNull();
  });

  it("keeps the Thinking card's source hint and Change on the model's levels, and Change opens the level", async () => {
    // support.classify takes large-1 from its group here, and thinking low from the project.
    const store = objects();
    store.group[0] = obj('group', 'support', { settings: { model: 'large-1' } }, 2);
    const { user } = await renderSettled({ routes: [levelsRoute(), ...serve(store)], hash: '#/operations/support.classify' });
    const card = (await screen.findByText('Thinking', { selector: 'h2' })).closest('.card') as HTMLElement;
    await waitFor(() => expect(steps(card)).toEqual(['Low', 'Medium', 'High', 'Xhigh']));
    expect(within(card).getByText('from project')).toBeTruthy();
    expect(card.querySelector('.rg-level')?.textContent).toBe('Low');
    expect(within(card).getByText('Sent as Low')).toBeTruthy();
    await user.click(within(card).getByRole('button', { name: 'Change thinking' }));
    const drawer = await screen.findByRole('dialog', { name: 'operation support.classify' });
    await waitFor(() => expect(document.activeElement).toBe(within(drawer).getByRole('combobox', { name: 'Thinking' })));
  });

  it("draws bobr's six levels on the Thinking card while the model's levels load, then the model's", async () => {
    let answer: (() => void) | undefined;
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/thinking/levels',
      reply: (req) => new Promise((done) => {
        answer = () => done(levelsRoute().reply(req, null) as FixtureReply);
      }),
    };
    const { card } = await thinkingCard('small-1', 'medium', slow);
    await waitFor(() => expect(answer).toBeDefined());
    expect(steps(card)).toEqual(['None', 'Minimal', 'Low', 'Medium', 'High', 'Max']);
    expect(card.querySelector('.rg-level')?.textContent).toBe('Medium');
    await act(async () => answer!());
    // The card is drawn anew once the levels come.
    const now = () => (screen.getByText('Thinking', { selector: 'h2' }).closest('.card') as HTMLElement);
    await waitFor(() => expect(steps(now())).toEqual(['Low', 'High']));
    expect(now().querySelector('.rg-level')?.textContent).toBe('High');
  });

  it('asks for no levels and keeps bobr\'s six levels on the Thinking card when the operation names no model', async () => {
    const store = objects();
    store.operation.push(obj('operation', 'agents.plan', { group: 'demo', type: 'chat', settings: { thinking: 'max' } }));
    const { calls } = await renderSettled({ routes: [levelsRoute(), ...serve(store)], hash: '#/operations/agents.plan' });
    const card = (await screen.findByText('Thinking', { selector: 'h2' })).closest('.card') as HTMLElement;
    expect(steps(card)).toEqual(['None', 'Minimal', 'Low', 'Medium', 'High', 'Max']);
    expect(card.querySelector('.rg-level')?.textContent).toBe('Max');
    expect(filled(card)).toEqual([5]);
    expect(calls.filter((c) => c.path === '/admin/v1/thinking/levels')).toEqual([]);
  });

  it('warns on the Thinking card that no level is sent when the model has only none and the level set is another', async () => {
    const { card } = await thinkingCard('off-1', 'high');
    await within(card).findByText((_, el) => el?.textContent === 'off-1 does not have High. No level is sent.');
    expect(steps(card)).toEqual(['None']);
    expect(filled(card)).toEqual([]);
    expect(within(card).queryByText(/Sent as|gets/)).toBeNull();
  });

  it('says the Settings rows, the A/B card and the type in words, with no JSON', async () => {
    const store = objects();
    store.operation.push(
      obj('operation', 'support.tag', {
        group: 'support', type: 'transcription',
        settings: {
          vendors: ['fake-a', 'fake-b'], max_tokens: 2048, temperature: 0.7, capture: false,
          cache: { response: true, ttl_seconds: 3600, scope: 'project' },
        },
        variants: [
          { name: 'default', weight: 1 },
          { name: 'small', weight: 1, settings: { model: 'small-1', capture: false } },
          { name: 'cached', weight: 1, settings: { cache: { response: true } } },
        ],
      }),
      obj('operation', 'support.live', { group: 'support', type: 'realtime' }),
    );
    renderWithApp({ routes: serve(store), hash: '#/operations/support.tag' });
    const settings = (await screen.findByRole('heading', { name: 'Settings' })).closest('.card') as HTMLElement;
    // The model and the thinking level are the cards above; every other row is said in words.
    expect([...settings.querySelectorAll('.rg-kvr')].map((row) => row.textContent)).toEqual([
      'Vendorsfake-a, fake-b', 'Max tokens2,048', 'Temperature0.7', 'PromptNot set',
      'CacheResponse cache on, kept 1 hour, shared by every tenant', 'CaptureOff', 'Eval gateNot set: off',
    ]);
    // Each vendor is its name, plain, a link to its page.
    expect([...settings.querySelector('.rg-kvr dd')!.querySelectorAll('a')].map((a) => [a.className, a.textContent])).toEqual([['ent', 'fake-a'], ['ent', 'fake-b']]);
    noJson(settings);
    const ab = screen.getByText('A/B test').closest('.card') as HTMLElement;
    expect([...ab.querySelectorAll('.var .spec')].map((s) => s.textContent)).toEqual([
      "Runs the operation's settings.", 'Model small-1, Capture off', 'Cache set',
    ]);
    noJson(ab);
    const type = () => [...document.querySelectorAll('header.hdr .hdr-facts .op-fl')].find((l) => l.textContent === 'Type')?.nextElementSibling?.textContent;
    expect(type()).toBe('Transcription (speech to text)');
    cleanup();

    renderWithApp({ routes: serve(store), hash: '#/operations/support.live' });
    // The Settings card's Vendors row: the Model card has one too, the route's vendors as tags.
    const live = (await screen.findByRole('heading', { name: 'Settings' })).closest('.card') as HTMLElement;
    const vendors = within(live).getByText('Vendors', { selector: 'dt' }).parentElement as HTMLElement;
    expect(vendors.textContent).toBe("VendorsNot set: the model's route");
    expect(type()).toBe('Realtime');
  });

  it("shows a reader none of the operation's edit buttons", async () => {
    renderWithApp({ routes: [signedInAs('read'), ...serve(objects())], hash: '#/operations/support.reply' });
    expect(await screen.findByText('A/B test')).toBeTruthy();
    for (const name of ['Edit', 'Change model', 'Change thinking', 'Edit variants', 'Change settings',
      'Change privacy and picks']) {
      expect(screen.queryByRole('button', { name })).toBeNull();
    }
  });

  it("opens an override's Edit in the override form, not the operation's form", async () => {
    const store = objects();
    store.override = [obj('override', 'tenant-7.support.reply', { tenant: 'tenant-7', operation: 'support.reply', settings: { thinking: 'low' } })];
    const { user } = renderWithApp({ routes: serve(store), hash: '#/operations/support.reply' });
    await user.click(await screen.findByRole('button', { name: 'Edit override tenant-7.support.reply' }));
    const drawer = await screen.findByRole('dialog', { name: 'override tenant-7.support.reply' });
    expect(within(drawer).queryByLabelText('Spec')).toBeNull();
    expect((within(drawer).getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement).value).toBe('low');
    expect(screen.queryByRole('dialog', { name: 'operation support.reply' })).toBeNull();
  });
});

describe('operation form: a thinking level the server would refuse', () => {
  const SMALL2 = obj('model', 'small-2', {
    types: ['chat'], capabilities: { thinking_levels: ['none', 'low'] }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-small-2' }] }],
  });
  const pickModel = async (user: UserEvent, drawer: HTMLElement, model: string) => {
    await user.click(within(drawer).getByRole('combobox', { name: 'Model' }));
    await user.click(await screen.findByRole('option', { name: new RegExp(`^${model}`) }));
  };
  const thinkingOf = (drawer: HTMLElement) => drawer.querySelector('[data-field="settings.thinking"]') as HTMLElement;

  it('holds the review on a level the new model lacks, says what to pick, and saves once a level it has is picked', async () => {
    const store = objects();
    store.model.push(SMALL2);
    const { user, calls } = renderWithApp({ routes: [...serve(store), ...thinkingFixtures()], hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    await pickModel(user, drawer, 'small-2');
    expect(await within(thinkingOf(drawer)).findByText(/does not have Medium: pick a level it has to save\./)).toBeTruthy();
    expect(thinkingOf(drawer).querySelector('.sf-src')!.textContent).toBe('Set here: Medium, which small-2 does not take');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(await within(thinkingOf(drawer)).findByText('small-2 does not have Medium. Pick None or Low, or clear the level.')).toBeTruthy();
    // Said once: the select's own sentence goes once the form shows the refusal; its button stays.
    expect(within(thinkingOf(drawer)).queryByText(/pick a level it has to save/)).toBeNull();
    expect(within(thinkingOf(drawer)).getAllByText(/does not have Medium/)).toHaveLength(1);
    expect(within(thinkingOf(drawer)).getByRole('button', { name: 'Use Low' })).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);
    await user.click(within(thinkingOf(drawer)).getByRole('button', { name: 'Use Low' }));
    await review(user, drawer);
    expect(bodyOf(puts(calls)[0]).spec.settings).toMatchObject({ model: 'small-2', thinking: 'low' });
  });

  it('holds a variant\'s own level too, and shows it in the variants table before the review', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const drawer = await openEdit(user, 'support.reply');
    await pickModel(user, drawer, 'small-1');
    const cell = rowOf(drawer, 2).querySelector('[data-k="Own settings"]') as HTMLElement;
    expect(await within(cell).findByText('Variant low-thinking: small-1 has no thinking control. Clear the thinking level to save.')).toBeTruthy();
    // The stored level is changed by the model, so the form no longer calls it ignored.
    expect(thinkingOf(drawer).querySelector('.sf-src')!.textContent).toBe('Set here: Medium, which small-1 does not take');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(await within(thinkingOf(drawer)).findByText('small-1 has no thinking control. Clear the thinking level to save.')).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);
    // The variant's own form says the same: its level will not save, and its select stays on to clear it.
    await user.click(within(drawer).getByRole('button', { name: 'Settings of variant 2' }));
    const own = within(drawer).getByRole('group', { name: 'Settings of variant low-thinking' });
    const field = own.querySelector('[data-field="variants.1.settings.thinking"]') as HTMLElement;
    expect(field.querySelector('.sf-src')!.textContent).toBe('Set here: Low, which small-1 does not take');
    expect((within(field).getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement).disabled).toBe(false);
  });

  it('says a refused operation level once, however many variants take it', async () => {
    // Two variants that set no level of their own both run the operation's Medium on small-2.
    const store = objects();
    store.model.push(SMALL2);
    store.operation.push(obj('operation', 'support.ab', {
      group: 'support', type: 'chat', settings: { model: 'large-1', thinking: 'medium' }, variants: [{ name: 'a', weight: 1 }, { name: 'b', weight: 1 }],
    }));
    const { user, calls } = renderWithApp({ routes: [...serve(store), ...thinkingFixtures()], hash: '#/operations/support.ab' });
    const drawer = await openEdit(user, 'support.ab');
    await pickModel(user, drawer, 'small-2');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await waitFor(() => expect(within(footOf(drawer)).getByRole('alert').textContent).toBe('small-2 does not have Medium. Pick None or Low, or clear the level.'));
    expect(within(thinkingOf(drawer)).getAllByText('small-2 does not have Medium. Pick None or Low, or clear the level.')).toHaveLength(1);
    expect(puts(calls)).toHaveLength(0);
  });

  it('refuses the same write on the demo, in the server\'s words', async () => {
    renderWithApp({ routes: fixtures, hash: '#/operations/support.reply' });
    const o = await api.get<{ version: number; spec: Record<string, unknown> }>('/admin/v1/objects/operation/support.reply');
    const spec = { ...o.spec, settings: { ...(o.spec.settings as object), model: 'small-2' } };
    const err = await api.send('PUT', '/admin/v1/objects/operation/support.reply', { spec, expected_version: o.version }, { dryRun: true })
      .catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).status).toBe(400);
    expect((err as ApiError).message).toBe('operation support.reply variant default asks for thinking medium, but model small-2 has only none and low');
  });

  it('names the operation once when its variants are refused the same way, as the server does', async () => {
    renderWithApp({ routes: fixtures, hash: '#/operations/support.reply' });
    const o = await api.get<{ version: number; spec: Record<string, unknown> }>('/admin/v1/objects/operation/support.reply');
    const put = (variants: unknown[]) => api.send('PUT', '/admin/v1/objects/operation/support.reply',
      { spec: { ...o.spec, settings: { ...(o.spec.settings as object), model: 'small-2' }, variants }, expected_version: o.version }, { dryRun: true })
      .then(() => { throw new Error('the write was not refused'); }, (e: unknown) => e as ApiError);
    const all = await put([{ name: 'default', weight: 80 }, { name: 'low-thinking', weight: 20, settings: { thinking: 'medium' } }]);
    expect(all.message).toBe('operation support.reply asks for thinking medium, but model small-2 has only none and low');
    const some = await put([{ name: 'default', weight: 60 }, { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } }, { name: 'b', weight: 20 }]);
    expect(some.message).toBe('operation support.reply (variants default and b) asks for thinking medium, but model small-2 has only none and low');
  });
});

describe('operation form: what is open and what is folded', () => {
  const FOLDS = ['Answer', 'Cache', 'Text and evals', 'Privacy and picks', 'Variants', 'Storage, batch and budget'];
  // asIs opens the editor and leaves its folds as the form drew them.
  async function asIs(user: UserEvent, name: string, button = 'Edit'): Promise<HTMLElement> {
    await user.click(await screen.findByRole('button', { name: button }));
    return screen.findByRole('dialog', { name: `operation ${name}` });
  }
  const toggle = (drawer: HTMLElement, title: string) => within(drawer).getByRole('button', { name: title });
  const open = (drawer: HTMLElement) => FOLDS.filter((t) => toggle(drawer, t).getAttribute('aria-expanded') === 'true');
  const chip = (drawer: HTMLElement, title: string) => toggle(drawer, title).closest('.fsec')!.querySelector('.fsec-h .chip')?.textContent;

  it('opens on the group, the type and the model, with everything nobody set folded', async () => {
    const { user } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.classify' });
    const drawer = await asIs(user, 'support.classify');
    expect([...drawer.querySelectorAll('.of h3')].map((h) => h.textContent)).toEqual(['Operation', 'Model and thinking', ...FOLDS]);
    expect(open(drawer)).toEqual([]);
    for (const name of ['Group', 'Type', 'Model', 'Thinking']) expect(within(drawer).getByRole('combobox', { name })).toBeTruthy();
    expect(within(drawer).queryByRole('switch', { name: 'Sensitive' })).toBeNull();
    expect(within(drawer).queryByRole('button', { name: 'Add variant' })).toBeNull();
    // The settings blocks are the sheet's own sections: no Settings section wraps them, and its sentence is kept.
    expect(within(drawer).queryByRole('heading', { name: 'Settings' })).toBeNull();
    expect(within(drawer).getByText(/Each field set here wins over the group and the project defaults\./)).toBeTruthy();
  });

  it('opens the folds that hold what the operation sets, and a closed one says what it holds', async () => {
    // support.reply sets max tokens, a cache block, a privacy requirement and two variants.
    const { user } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const drawer = await asIs(user, 'support.reply');
    expect(open(drawer)).toEqual(['Answer', 'Cache', 'Privacy and picks', 'Variants']);
    await user.click(toggle(drawer, 'Variants'));
    await user.click(toggle(drawer, 'Answer'));
    expect([chip(drawer, 'Variants'), chip(drawer, 'Answer'), chip(drawer, 'Text and evals')]).toEqual(['2 variants', '1 set', undefined]);
    // Closed, the table stays drawn: the names typed are still there.
    expect(nameOf(drawer, 2).value).toBe('low-thinking');
  });

  it('opens Variants when the page asks for the variants, with the focus in the table', async () => {
    // The page offers Edit variants only for an operation that has variants, so the fold holds them and is open
    // either way; FoldSection's own test (SettingsForm.test.tsx) covers startOpen on a fold that holds nothing.
    const { user } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const drawer = await asIs(user, 'support.reply', 'Edit variants');
    expect(open(drawer)).toContain('Variants');
    await waitFor(() => expect(document.activeElement).toBe(nameOf(drawer, 1)));
  });

  it('opens a closed fold when the review finds a problem in it, with the focus in the field', async () => {
    const { user, calls } = renderWithApp({ routes: serve(objects()), hash: '#/operations/support.reply' });
    const drawer = await asIs(user, 'support.reply');
    await setNumber(user, weightOf(drawer, 1), '0');
    await setNumber(user, weightOf(drawer, 2), '0');
    await user.click(toggle(drawer, 'Variants'));
    expect(open(drawer)).not.toContain('Variants');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(open(drawer)).toContain('Variants');
    expect(within(footOf(drawer)).getByRole('alert').textContent).toContain('The weights must add up to more than 0');
    expect(document.activeElement).toBe(weightOf(drawer, 1));
    expect(puts(calls)).toHaveLength(0);
  });

  it('keeps the three rarely set fields together, open when one of them is set', async () => {
    const store = objects();
    store.operation[1] = obj('operation', 'support.classify', { group: 'support', type: 'chat', no_batch: true, budget_model: 'small-1' });
    const { user } = renderWithApp({ routes: serve(store), hash: '#/operations/support.classify' });
    const drawer = await asIs(user, 'support.classify');
    expect(open(drawer)).toEqual(['Storage, batch and budget']);
    const fold = toggle(drawer, 'Storage, batch and budget').closest('.fsec') as HTMLElement;
    expect([...fold.querySelectorAll<HTMLElement>('[data-field]')].map((el) => el.dataset.field)).toEqual(['sensitive', 'no_batch', 'budget_model']);
    expect(within(fold).getByRole('switch', { name: 'Refuse batch jobs' }).getAttribute('aria-checked')).toBe('true');
    await user.click(toggle(drawer, 'Storage, batch and budget'));
    expect(chip(drawer, 'Storage, batch and budget')).toBe('2 set');
  });
});
