// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { DashBar } from './DashBar';

const GROUPS = [
  { value: 'none', label: 'Nothing' },
  { value: 'operation', label: 'Operation' },
  { value: 'vendor', label: 'Vendor' },
];
const ADDRESS = { name: 'overview', range: '7d', where: '' };

function bar(group: string, onGroup = vi.fn()) {
  render(<DashBar address={ADDRESS} group={group} groups={GROUPS} onRange={() => undefined} onGroup={onGroup} onWhere={() => undefined} />);
  return onGroup;
}

describe('the dashboard bar\'s Group by', () => {
  it('is the kit\'s menu chip: the label and the grouping on the chip, and a menu that says what a choice does', async () => {
    const user = userEvent.setup();
    const onGroup = bar('operation');
    const chip = screen.getByRole('button', { name: 'Group by: Operation' });
    expect(chip.className).toBe('btn out pick');
    expect(chip.querySelector('.pick-v')!.textContent).toBe('Group by: Operation');
    await user.click(chip);
    const menu = screen.getByRole('menu', { name: 'Group every chart by' });
    // The line over the choices names the menu, and is no item of it.
    expect(menu.querySelector('.pop-lbl')!.textContent).toBe('Group every chart by');
    expect(menu.querySelector('.pop-lbl')!.getAttribute('role')).toBe('presentation');
    const rows = within(menu).getAllByRole('menuitemradio');
    // A choice cut at the menu's width is read whole in its title, as in every menu chip.
    expect(rows.map((r) => [r.textContent, r.getAttribute('aria-checked'), r.title])).toEqual([
      ['Nothing', 'false', 'Nothing'], ['Operation', 'true', 'Operation'], ['Vendor', 'false', 'Vendor'],
    ]);
    expect(document.activeElement).toBe(rows[1]);
    await user.click(rows[2]);
    expect(onGroup).toHaveBeenCalledWith('vendor');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(chip);
  });

  it('shows a grouping the bar has no row for in words, as one more row, the chosen one', async () => {
    const user = userEvent.setup();
    bar('cache_status');
    const chip = screen.getByRole('button', { name: 'Group by: cache status' });
    await user.click(chip);
    const rows = screen.getAllByRole('menuitemradio');
    expect(rows.map((r) => [r.textContent, r.getAttribute('aria-checked')])).toEqual([
      ['Nothing', 'false'], ['Operation', 'false'], ['Vendor', 'false'], ['cache status', 'true'],
    ]);
    expect(document.activeElement).toBe(rows[3]);
  });
});
