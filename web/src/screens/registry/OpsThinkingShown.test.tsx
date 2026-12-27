// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Set thinking on the Operations list changes a column that starts hidden. A file of its own: the demo's store is
// one per file, and this reads agents.plan as the fixtures set it.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { thinkingFixtures } from '../../fixtures/thinking';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';

const ROUTES: FixtureRoute[] = [...changeSetFixtures, ...thinkingFixtures(), ...fixtures];

const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const bar = () => screen.getByRole('group', { name: 'Selected operations' });

async function open(user: UserEvent, names: string[], action: string, title: string) {
  await screen.findByRole('link', { name: names[0] });
  for (const n of names) await user.click(box(n));
  await user.click(within(bar()).getByRole('button', { name: action }));
  return screen.getByRole('dialog', { name: title });
}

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
