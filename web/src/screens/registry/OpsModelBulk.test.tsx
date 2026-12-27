// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Change model and Set thinking on the demo's own fixtures, through the change-set route and the thinking route.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { api } from '../../api/client';
import type { ApiObject, OperationSpec } from '../../api/types';
import { changeSetFixtures, sets } from '../../fixtures/changeSets';
import { thinkingFixtures } from '../../fixtures/thinking';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';

const ROUTES: FixtureRoute[] = [...changeSetFixtures, ...thinkingFixtures(), ...fixtures];

const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const bar = () => screen.getByRole('group', { name: 'Selected operations' });
const pressed = (group: HTMLElement) => within(group).getAllByRole('button').find((b) => b.getAttribute('aria-pressed') === 'true')?.textContent;
const lastSet = () => [...sets.values()].at(-1)!;
const afterOf = (name: string) => lastSet().changes.find((c) => c.name === name)!.after as unknown as { settings: Record<string, unknown> };
// banner is the applied set's sentence, found by its whole text, as names in it are drawn in mono.
const banner = (re: RegExp) => screen.findByText((_, el) => Boolean(el?.classList.contains('set-done-t') && re.test(el.textContent ?? '')));

async function open(user: UserEvent, names: string[], action: string, title: string) {
  await screen.findByRole('link', { name: names[0] });
  for (const n of names) await user.click(box(n));
  await user.click(within(bar()).getByRole('button', { name: action }));
  return screen.getByRole('dialog', { name: title });
}

async function pickModel(user: UserEvent, dialog: HTMLElement, name: string) {
  const input = within(dialog).getByRole('combobox', { name: 'Model' });
  await user.click(input);
  await user.type(input, name);
  await user.click(await screen.findByRole('option', { name: new RegExp(`^${name}`) }));
}

describe('operations: set thinking', () => {
  it('puts Change model and Set thinking first, and maps a level each model lacks to the nearest it has', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['support.reply', 'search.rerank'], 'Set thinking', 'Set thinking · 2 operations');
    const names = within(bar()).getAllByRole('button').map((b) => b.textContent);
    expect(names.slice(0, 2)).toEqual(['Change model', 'Set thinking']);
    expect(within(dialog).getByText('Pick a level.')).toBeTruthy();
    await user.selectOptions(within(dialog).getByLabelText('Level'), 'max');
    await waitFor(() => expect(dialog.textContent).toContain('support.reply runs large-1, which has only Low, Medium and High.'));
    expect(dialog.textContent).toContain('search.rerank runs small-2, which has only None and Low.');
    expect(pressed(within(dialog).getByRole('group', { name: 'Level for support.reply' }))).toBe('High');
    expect(pressed(within(dialog).getByRole('group', { name: 'Level for search.rerank' }))).toBe('Low');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('support.reply')).toBeTruthy();
    expect(within(list).getByText('search.rerank')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    expect((await screen.findByText(/Set the thinking level of 2 operations\./)).closest('[role="status"]')).toBeTruthy();
    expect(lastSet().set.title).toBe('Set thinking to Max on 2 operations');
    expect(afterOf('support.reply').settings.thinking).toBe('high');
    expect(afterOf('search.rerank').settings.thinking).toBe('low');
  });

  it("offers one model's own levels when every ticked operation runs it, and clears a level", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['support.reply'], 'Set thinking', 'Set thinking · 1 operation');
    await waitFor(() => {
      const select = within(dialog).getByLabelText('Level') as HTMLSelectElement;
      expect([...select.options].filter((o) => !o.hidden).map((o) => o.text)).toEqual(['Not set', 'Low', 'Medium', 'High']);
    });
    await user.click(within(within(dialog).getByRole('group', { name: 'Thinking' })).getByRole('button', { name: 'Clear the level' }));
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('support.reply')).toBeTruthy();
    expect(within(dialog).getByRole('button', { name: 'Apply 1 change' })).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Back' }));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  });
});

describe('operations: change model', () => {
  it('asks for each own level the new model lacks, drops an order its route lacks, and applies one change set', async () => {
    const before = sets.size;
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['support.reply', 'agents.plan'], 'Change model', 'Change model · 2 operations');
    expect(within(dialog).getByText('Pick a model.')).toBeTruthy();
    await pickModel(user, dialog, 'small-2');
    expect(within(dialog).getByText(/Served by fake-a, fake-b/)).toBeTruthy();
    const thinking = await within(dialog).findByRole('group', { name: 'Thinking' });
    expect(within(thinking).getAllByRole('button').map((b) => b.textContent)).toEqual(["Keep each one's level", 'None', 'Low']);
    expect(pressed(thinking)).toBe("Keep each one's level");
    expect(dialog.textContent).toContain('support.reply asks for High: small-2 has only None and Low.');
    expect(dialog.textContent).toContain('agents.plan asks for Max: small-2 has only None and Low.');
    expect(dialog.textContent).toContain('agents.plan sets its own vendor order, which the route of small-2 lacks: the order is removed.');
    const row = within(dialog).getByRole('group', { name: 'Level for support.reply' });
    expect(pressed(row)).toBe('Low');
    await user.click(within(row).getByRole('button', { name: 'None' }));
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('support.reply')).toBeTruthy();
    expect(within(list).getByText('agents.plan')).toBeTruthy();
    expect(within(dialog).queryByRole('heading', { name: 'Thinking levels the model lacks' })).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    const done = await banner(/Changed the model of 2 operations to small-2\./);
    expect(done.closest('[role="status"]')).toBeTruthy();
    expect(done.textContent).toContain('One entry in history.');
    expect(sets.size).toBe(before + 1);
    expect(lastSet().set.title).toBe('Change the model of 2 operations to small-2');
    expect(afterOf('support.reply').settings).toMatchObject({ model: 'small-2', thinking: 'none' });
    expect(afterOf('agents.plan').settings).toMatchObject({ model: 'small-2', thinking: 'low' });
    expect(afterOf('agents.plan').settings.vendors).toBeUndefined();
  });

  it('says that operations following their group will keep their own model, and sets none where they would take a level the model lacks', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['support.classify'], 'Change model', 'Change model · 1 operation');
    await pickModel(user, dialog, 'mid-1');
    await waitFor(() => expect(dialog.textContent).toContain('mid-1 has no thinking control.'));
    expect(within(dialog).queryByRole('group', { name: 'Thinking' })).toBeNull();
    // support.classify sets no level, and group support sets none: it would take the project defaults' low.
    expect(dialog.textContent).toContain('support.classify takes a thinking level from its group or the project, which mid-1 cannot take: '
      + 'its level is set to None, which is what its calls get.');
    // Its variant small runs small-2 and set no level: it ran low from the project, and keeps it.
    expect(dialog.textContent).toContain('Variant small of support.classify runs its own model, small-2, and keeps it, and its thinking level, Low.');
    expect(dialog.textContent).toContain('support.classify takes its model from its group or the project today. After this it keeps its own, so a later change there skips it.');
    expect(within(dialog).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    // None asks for nothing mid-1 lacks: the review has no thinking warning.
    expect(within(dialog).queryByRole('heading', { name: 'Thinking levels the model lacks' })).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    expect(await banner(/Changed the model of 1 operation to mid-1\./)).toBeTruthy();
    await waitFor(() => expect(within(screen.getByRole('link', { name: 'support.classify' }).closest('tr')!).getByText('mid-1')).toBeTruthy());
    // One change is no set: read the operation back.
    const after = (await api.get<ApiObject>('/admin/v1/objects/operation/support.classify')).spec as unknown as OperationSpec;
    expect(after.settings).toMatchObject({ model: 'mid-1', thinking: 'none' });
    expect(after.variants?.find((x) => x.name === 'small')?.settings).toEqual({ model: 'small-2', max_tokens: 64, thinking: 'low' });
  });

  it('offers only the models every ticked operation can run', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['search.rerank', 'support.reply'], 'Change model', 'Change model · 2 operations');
    expect(dialog.textContent).toContain('Lists the models that serve chat and rerank calls.');
    await user.click(within(dialog).getByRole('combobox', { name: 'Model' }));
    const names = (await screen.findAllByRole('option')).map((o) => o.textContent ?? '');
    expect(names.some((n) => n.startsWith('small-2'))).toBe(true);
    expect(names.filter((n) => /^(large-1|mid-1|embed-1|small-1)/.test(n))).toEqual([]);
  });

  it('offers no model when none serves every ticked type, and says so in the empty list', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['search.embed', 'support.classify'], 'Change model', 'Change model · 2 operations');
    expect(dialog.textContent).toContain('Lists the models that serve chat and embedding calls.');
    await user.click(within(dialog).getByRole('combobox', { name: 'Model' }));
    expect(await screen.findByText('No model serves chat and embedding calls together: tick operations of one call type.')).toBeTruthy();
    expect(screen.queryAllByRole('option')).toEqual([]);
  });

  it('lists small-1 for an evaluation and a chat operation, since it serves both', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['lead.fit', 'support.classify'], 'Change model', 'Change model · 2 operations');
    await user.click(within(dialog).getByRole('combobox', { name: 'Model' }));
    const names = (await screen.findAllByRole('option')).map((o) => o.textContent ?? '');
    expect(names.some((n) => n.startsWith('small-1'))).toBe(true);
  });

  it('titles the history entry with the changes it makes, not the rows ticked', async () => {
    // support.classify runs mid-1 since the test above, so of the three only agents.plan and support.reply change.
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['agents.plan', 'support.classify', 'support.reply'], 'Change model', 'Change model · 3 operations');
    await pickModel(user, dialog, 'mid-1');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 2 changes' }));
    expect(await banner(/Changed the model of 2 operations to mid-1\./)).toBeTruthy();
    expect(lastSet().set.title).toBe('Change the model of 2 operations to mid-1');
  });
});

// Last in the file: the tests share the demo's store, and the ones above read agents.plan as the fixtures set it.
describe('operations: set thinking shows its column', () => {
  it('shows the Thinking column after the apply, so the result is on the page, and leaves it shown when it already was', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const heads = () => within(screen.getByRole('table', { name: 'Operations' })).getAllByRole('columnheader').map((h) => h.textContent);
    const row = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
    const setTo = async (level: string, word: string) => {
      const dialog = await open(user, ['agents.plan'], 'Set thinking', 'Set thinking · 1 operation');
      await waitFor(() => expect(within(dialog).getByRole('option', { name: word })).toBeTruthy());
      await user.selectOptions(within(dialog).getByLabelText('Level'), level);
      await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
      await within(dialog).findByRole('list', { name: 'What changes' });
      await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
      await waitFor(() => expect(screen.queryByRole('dialog', { name: /^Set thinking/ })).toBeNull());
    };
    await screen.findByRole('link', { name: 'agents.plan' });
    // The column starts hidden: until now the list showed nothing of what Set thinking changed.
    expect(heads()).not.toContain('Thinking');
    await setTo('medium', 'Medium');
    await waitFor(() => expect(heads()).toContain('Thinking'));
    await waitFor(() => expect(within(row('agents.plan')).getByText('Medium')).toBeTruthy());
    // It is the person's column now, as if ticked in the columns menu: it stays, and the menu can hide it again.
    expect(localStorage.getItem('bobr-cols:operations')).toContain('+thinking');
    // A second apply finds the column shown and leaves it so.
    await setTo('low', 'Low');
    await waitFor(() => expect(within(row('agents.plan')).getByText('Low')).toBeTruthy());
    expect(heads()).toContain('Thinking');
  });
});
