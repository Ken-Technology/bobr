// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// More of Change model and Set thinking on the demo's fixtures: a model with no thinking control, one level for
// every operation, and what the drawers leave alone. The tests share the demo store and run in order.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { api, setTransport } from '../../api/client';
import type { ChangeSetResult } from '../../api/types';
import { changeSetFixtures, sets } from '../../fixtures/changeSets';
import { thinkingFixtures } from '../../fixtures/thinking';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';

const ROUTES: FixtureRoute[] = [...changeSetFixtures, ...thinkingFixtures(), ...fixtures];

const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const bar = () => screen.getByRole('group', { name: 'Selected operations' });
const pressed = (group: HTMLElement) => within(group).getAllByRole('button').find((b) => b.getAttribute('aria-pressed') === 'true')?.textContent;
const lastSet = () => [...sets.values()].at(-1)!;
interface OpAfter { settings: Record<string, unknown>; variants?: { name: string; weight: number; settings?: Record<string, unknown> }[] }
const afterOf = (name: string) => lastSet().changes.find((c) => c.name === name)!.after as unknown as OpAfter;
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

describe('the demo thinking warning', () => {
  it('warns as the server does: a level a model lacks, never none on a model with no thinking control', async () => {
    setTransport(fixtureTransport(ROUTES));
    const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'operation', name: 'search.rerank', patch: { settings: { model: 'mid-1', thinking: 'none' } } },
      { kind: 'operation', name: 'lead.fit', patch: { settings: { model: 'mid-1' } } },
    ] }, { dryRun: true });
    expect(res.changes.map((c) => c.name).sort()).toEqual(['lead.fit', 'search.rerank']);
    expect((res.warnings ?? []).map((w) => w.message)).toEqual([
      'operation lead.fit asks for thinking low, but model mid-1 has no thinking control: no level is sent',
    ]);
  });
});

describe('operations: set thinking, more', () => {
  it('asks to clear the level, in one sentence, when every ticked operation runs a model with no thinking control', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['lead.fit', 'support.classify'], 'Set thinking', 'Set thinking · 2 operations');
    expect(await within(dialog).findByText('Clear the level instead.')).toBeTruthy();
    expect(dialog.textContent!.match(/has no thinking control/g)).toHaveLength(1);
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  });

  it("sets the operations' own level and leaves each variant's own level as it is", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['support.reply', 'agents.plan'], 'Set thinking', 'Set thinking · 2 operations');
    await waitFor(() => {
      const select = within(dialog).getByLabelText('Level') as HTMLSelectElement;
      expect([...select.options].filter((o) => !o.hidden).map((o) => o.text)).toEqual(['Not set', 'Low', 'Medium', 'High']);
    });
    await user.selectOptions(within(dialog).getByLabelText('Level'), 'low');
    expect(dialog.textContent).not.toContain('which has only');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    expect(await banner(/^Set thinking to Low on 2 operations\. One entry in history\.$/)).toBeTruthy();
    expect(lastSet().set.title).toBe('Set thinking to Low on 2 operations');
    expect(afterOf('support.reply').settings.thinking).toBe('low');
    expect(afterOf('support.reply').variants).toEqual([{ name: 'default', weight: 80 }, { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } }]);
    expect(afterOf('agents.plan').settings).toMatchObject({ model: 'large-1', thinking: 'low', vendors: ['fake-c', 'fake-a'] });
  });
});

describe('operations: change model, more', () => {
  it('leaves a level the model has and an order its route has, and names the model in mono in the banner', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['agents.plan', 'support.classify'], 'Change model', 'Change model · 2 operations');
    await pickModel(user, dialog, 'large-1');
    await within(dialog).findByRole('group', { name: 'Thinking' });
    expect(dialog.textContent).not.toContain('asks for');
    expect(dialog.textContent).not.toContain('vendor order');
    expect(dialog.textContent).toContain('support.classify takes its model from its group or the project today. After this it keeps its own, so a later change there skips it.');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('support.classify')).toBeTruthy();
    expect(within(list).queryByText('agents.plan')).toBeNull();
    expect(dialog.textContent).toContain('Already as asked, left as is: agents.plan.');
    expect(within(dialog).queryByRole('heading', { name: 'Thinking levels the model lacks' })).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    const done = await banner(/^Changed the model of 1 operation to large-1\.$/);
    expect(within(done).getByText('large-1').classList.contains('mono')).toBe(true);
  });

  it('sets one level on every ticked operation', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['lead.fit', 'support.classify'], 'Change model', 'Change model · 2 operations');
    await pickModel(user, dialog, 'large-1');
    const thinking = await within(dialog).findByRole('group', { name: 'Thinking' });
    expect(within(thinking).getAllByRole('button').map((b) => b.textContent)).toEqual(["Keep each one's level", 'Low', 'Medium', 'High']);
    await user.click(within(thinking).getByRole('button', { name: 'High' }));
    expect(pressed(thinking)).toBe('High');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    expect(await banner(/^Changed the model of 2 operations to large-1\. One entry in history\.$/)).toBeTruthy();
    expect(lastSet().set.title).toBe('Change the model of 2 operations to large-1');
    expect(afterOf('lead.fit').settings).toMatchObject({ model: 'large-1', thinking: 'high' });
    expect(afterOf('support.classify').settings).toMatchObject({ model: 'large-1', thinking: 'high' });
  });

  it("clears each own level, a variant's too, on a model with no thinking control, and keeps an order its route has", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['support.reply', 'agents.plan'], 'Change model', 'Change model · 2 operations');
    await pickModel(user, dialog, 'mid-1');
    await waitFor(() => expect(dialog.textContent).toContain('mid-1 has no thinking control.'));
    expect(dialog.textContent).toContain('agents.plan asks for Low: mid-1 has no thinking control, so the level is cleared.');
    expect(dialog.textContent).toContain('support.reply asks for Low: mid-1 has no thinking control, so the level is cleared.');
    expect(dialog.textContent).toContain('Variant low-thinking of support.reply asks for Low: mid-1 has no thinking control, so the level is cleared.');
    expect(within(dialog).queryAllByRole('group', { name: /^Level for/ })).toHaveLength(0);
    expect(dialog.textContent).not.toContain('vendor order');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    await banner(/^Changed the model of 2 operations to mid-1\./);
    expect(afterOf('agents.plan').settings).toMatchObject({ model: 'mid-1', vendors: ['fake-c', 'fake-a'] });
    expect(afterOf('agents.plan').settings.thinking).toBeUndefined();
    expect(afterOf('support.reply').settings.thinking).toBeUndefined();
    expect(afterOf('support.reply').variants?.find((x) => x.name === 'low-thinking')?.settings?.thinking).toBeUndefined();
  });
});
