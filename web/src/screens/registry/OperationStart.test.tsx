// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// New operation on the demo's own fixtures: it opens on the template step, a template fills the form, suggests a
// name and leaves Review and create live, and the scratch card opens the empty form, whose button waits for a group.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import { thinkingFixtures } from '../../fixtures/thinking';
import type { FixtureRoute } from '../../fixtures/transport';
import { expectFormFirst } from '../../test/formFirst';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry } from './fixtures';
import { OPERATION_TEMPLATES } from './operationTemplates';

const all = [...registry, ...capacity, ...catalog, ...spend, ...thinkingFixtures()];
const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: Record<string, unknown>; expected_version: number };
// toasts is what the toasts on the page say, oldest first.
const toasts = () => [...document.querySelectorAll('.toasts .toast-m')].map((m) => m.textContent ?? '');
const opener = () => screen.getAllByRole('button', { name: 'New operation' })[0];
// go is the form's filled button, which a new operation's form names Review and create.
const go = (drawer: HTMLElement) => within(drawer).getByRole('button', { name: 'Review and create' }) as HTMLButtonElement;
// titles is the template cards of the step, in order.
const titles = (grid: HTMLElement) => within(within(grid).getByRole('group', { name: 'Start from a template' })).getAllByRole('button')
  .map((b) => b.querySelector('b')?.textContent);

// openGrid opens New operation on the Operations list and returns the sheet it opens on. extra answers before the demo.
async function openGrid(extra: FixtureRoute[] = []) {
  const app = await renderSettled({ routes: [...extra, ...all], hash: '#/operations' });
  await app.user.click(opener());
  return { ...app, grid: await screen.findByRole('dialog', { name: 'New operation' }) };
}

// form is the New operation dialog once it holds the editor's form: the step has the same name and no form.
const form = () => waitFor(() => {
  const drawer = screen.getByRole('dialog', { name: 'New operation' });
  if (!drawer.querySelector('fieldset.oe-fields')) throw new Error('New operation has not drawn its form yet.');
  return drawer;
});

describe('new operation: start from a template', () => {
  it('opens on the template step: the question, seven templates and the scratch card, and no form yet', async () => {
    const { grid } = await openGrid();
    expect(grid.querySelector('fieldset.oe-fields')).toBeNull();
    expect(within(grid).getByRole('heading', { level: 3, name: 'What should it do?' })).toBeTruthy();
    // The question stands beside the icon of an operation, in the square a card's icon has.
    expect(grid.querySelector('.stf-intro > .tcard-kind svg')).toBeTruthy();
    expect(within(grid).getByText(/^A template fills the form: the type, the thinking level, the token limit and the cache\./)).toBeTruthy();
    // The demo has a model of type evaluation, so Judge is offered too.
    expect(titles(grid)).toEqual(OPERATION_TEMPLATES.map((t) => t.title));
    expect(within(grid).getByRole('button', { name: 'Judge' }).getAttribute('aria-disabled')).toBeNull();
    const own = within(grid).getByRole('group', { name: 'Start from scratch' });
    expect(within(own).getAllByRole('button').map((b) => b.querySelector('b')?.textContent)).toEqual(['Empty operation']);
    // The step has Cancel and Close, and no filled button: a card is the way on.
    expect(within(grid).getByRole('button', { name: 'Cancel' })).toBeTruthy();
    expect(grid.querySelector('.btn.pri')).toBeNull();
    expect(grid.contains(document.activeElement)).toBe(true);
  });

  it('draws Judge off, with the reason, on a project with no model of type evaluation: a press opens nothing', async () => {
    const noModels: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: [] }) };
    const { user, grid } = await openGrid([noModels]);
    expect(titles(grid)).toEqual(OPERATION_TEMPLATES.map((t) => t.title));
    const judge = within(grid).getByRole('button', { name: 'Judge' });
    expect(judge.getAttribute('aria-disabled')).toBe('true');
    expect(judge.querySelector('small')?.textContent).toBe('Needs a model of type evaluation.');
    await user.click(judge);
    expect(grid.isConnected).toBe(true);
    expect(grid.querySelector('fieldset.oe-fields')).toBeNull();
    // The other six are live.
    expect(within(grid).getAllByRole('button').filter((b) => b.getAttribute('aria-disabled') === 'true')).toHaveLength(1);
  });

  it('fills the form from Classifier, suggests a name and can be reviewed at once; renamed, it is created in the group unsorted', async () => {
    const { user, calls, grid } = await openGrid();
    await user.click(within(grid).getByRole('button', { name: 'Classifier' }));
    const drawer = await form();
    expectFormFirst(drawer);
    const name = within(drawer).getByLabelText('Name') as HTMLInputElement;
    expect(name.value).toBe('tickets.classify');
    expect(name.readOnly).toBe(false);
    // Beside the title, outside the dialog's name: which template filled the form.
    expect(drawer.querySelector('.oe-sub')?.textContent).toBe('From the template Classifier');
    expect(drawer.querySelector('.of p.note')).toBeNull();
    // The template filled every required field, so the filled button is live before anything is typed.
    expect(go(drawer).disabled).toBe(false);
    // The form took the step's place, so the focus is in its first field.
    expect(document.activeElement).toBe(name);
    await user.clear(name);
    await user.type(name, 'mail.classify');
    await user.click(go(drawer));
    await within(drawer).findByText(/dry run/);
    const dry = puts(calls).at(-1)!;
    expect(dry.path).toBe('/admin/v1/objects/operation/mail.classify');
    expect(dry.query.get('dry_run')).toBe('true');
    expect(bodyOf(dry)).toEqual({
      spec: { group: 'unsorted', type: 'chat', settings: { thinking: 'none', max_tokens: 16, temperature: 0, cache: { response: true } } },
      expected_version: 0,
    });
    // The review step's bar: Back, then the filled Create.
    expect(within(drawer).getByRole('button', { name: 'Back' })).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: 'Create operation' }));
    await waitFor(() => expect(toasts()).toContain('Created the operation mail.classify.'));
    expect(puts(calls).at(-1)!.query.has('dry_run')).toBe(false);
  });

  it('says in the form Extraction filled which suite template checks the shape, as one note under its first fields', async () => {
    const { user, grid } = await openGrid();
    // The card itself says one sentence, as every card does.
    expect(within(grid).getByRole('button', { name: 'Extraction' }).querySelector('small')?.textContent).toBe('Fields out of a text, as JSON.');
    await user.click(within(grid).getByRole('button', { name: 'Extraction' }));
    const drawer = await form();
    const note = drawer.querySelector('.of p.note');
    expect(note?.textContent).toBe('An operation holds no schema: the Structured output suite template checks the shape of the fields.');
    expect(note?.querySelector('svg')).toBeTruthy();
  });

  it('opens the empty form from the scratch card, where Review and create waits for a name and a group', async () => {
    const { user, calls, grid } = await openGrid();
    await user.click(within(grid).getByRole('button', { name: 'Empty operation' }));
    const drawer = await form();
    expectFormFirst(drawer);
    expect((within(drawer).getByLabelText('Name') as HTMLInputElement).value).toBe('');
    expect(drawer.querySelector('.oe-sub')).toBeNull();
    expect(go(drawer).disabled).toBe(true);
    expect(go(drawer).title).toBe('Give it a name first.');
    await user.type(within(drawer).getByLabelText('Name'), 'mail.route');
    // Named, with no group yet: the button still waits and says for what.
    expect(go(drawer).disabled).toBe(true);
    expect(go(drawer).title).toBe('Fill in the required fields first.');
    await user.click(within(drawer).getByRole('combobox', { name: 'Group' }));
    await user.click(await within(drawer).findByRole('option', { name: /^support/ }));
    expect(go(drawer).disabled).toBe(false);
    expect(puts(calls)).toHaveLength(0);
  });

  it('closes the step on Cancel and on Escape, and an untouched template without asking; the focus goes back to the button', async () => {
    const { user, calls, grid } = await openGrid();
    await user.click(within(grid).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(document.activeElement).toBe(opener());

    await user.click(opener());
    await screen.findByRole('dialog', { name: 'New operation' });
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());

    await user.click(opener());
    await user.click(await screen.findByRole('button', { name: 'Rerank' }));
    const drawer = await form();
    expect((within(drawer).getByLabelText('Name') as HTMLInputElement).value).toBe('docs.rerank');
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.queryByText('Discard your changes?')).toBeNull();
    // The form took over the step's opener, so closing it gives the focus back to New operation.
    expect(document.activeElement).toBe(opener());
    expect(puts(calls)).toHaveLength(0);
  });
});
