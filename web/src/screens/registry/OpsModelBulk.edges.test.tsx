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
