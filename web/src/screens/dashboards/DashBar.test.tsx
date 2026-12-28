// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { PHONE } from '../../lib/usePhone';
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
    // Not "every chart": a chart pinned to a grouping of its own keeps it.
    const menu = screen.getByRole('menu', { name: 'Group charts by' });
    // The line over the choices names the menu, and is no item of it.
    expect(menu.querySelector('.pop-lbl')!.textContent).toBe('Group charts by');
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

describe('the dashboard bar on a phone', () => {
  afterEach(() => vi.unstubAllGlobals());
  const onPhone = () => vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === PHONE, addEventListener: () => {}, removeEventListener: () => {} }));
  function phoneBar(where = '', onGroup = vi.fn(), onWhere = vi.fn()) {
    onPhone();
    render(<DashBar address={{ ...ADDRESS, where }} group="operation" groups={GROUPS} onRange={() => undefined} onGroup={onGroup} onWhere={onWhere} />);
    return { onGroup, onWhere };
  }

  it('is one row, the range and Filters: Group by and Add filter are in the sheet the button opens', async () => {
    const user = userEvent.setup();
    const { onGroup } = phoneBar();
    const row = within(screen.getByRole('toolbar', { name: 'Dashboard' }));
    // The fold is the kit's toolbar's (phoneFold): the range and Filters are drawn, and the two other parts wait
    // in the row, drawn by nothing (styles/toolbar.css), until the sheet opens.
    const bar = screen.getByRole('toolbar', { name: 'Dashboard' });
    expect(bar.className).toBe('tb fold dash-tb');
    const parts = () => [...bar.children].map((c) => (c as HTMLElement).dataset.slot ?? c.className);
    expect(parts()).toEqual(['range', 'btn out tb-f', 'filter', 'group']);
    expect(bar.querySelector('.tb-k')!.getAttribute('data-slot')).toBe('range');
    const open = row.getByRole('button', { name: 'Filters' });
    expect(open.getAttribute('aria-haspopup')).toBe('dialog');
    await user.click(open);
    const sheet = within(screen.getByRole('dialog', { name: 'Filters' }));
    expect(parts()).toEqual(['range', 'btn out tb-f']);
    expect(sheet.getByRole('button', { name: 'Add filter' })).toBeTruthy();
    // Nothing narrows the dashboard yet: there is nothing to clear.
    expect(sheet.getByRole('button', { name: 'Clear filters' })).toHaveProperty('disabled', true);
    // A grouping is applied as it is picked, as in the row of a wide screen.
    await user.click(sheet.getByRole('button', { name: 'Group by: Operation' }));
    await user.click(screen.getByRole('menuitemradio', { name: 'Vendor' }));
    expect(onGroup).toHaveBeenCalledWith('vendor');
    await user.click(sheet.getByRole('button', { name: 'Done' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('counts the filter\'s terms on the button, and Clear filters takes them all off', async () => {
    const user = userEvent.setup();
    const { onWhere } = phoneBar('operation:support.reply status:error');
    const open = screen.getByRole('button', { name: 'Filters, 2 set' });
    expect(open.querySelector('.tb-fn')!.textContent).toBe('2');
    // The chips are the sheet's: on the page they are in a part that is drawn by nothing.
    expect([...document.querySelectorAll('.fchip')].every((c) => c.closest('.tb-p:not(.tb-k)') !== null)).toBe(true);
    await user.click(open);
    const sheet = screen.getByRole('dialog', { name: 'Filters' });
    expect(sheet.querySelectorAll('.fchip')).toHaveLength(2);
    await user.click(within(sheet).getByRole('button', { name: 'Clear filters' }));
    expect(onWhere).toHaveBeenCalledWith('');
  });

  it('keeps all three controls in the row on a wide screen', () => {
    bar('operation');
    const row = within(screen.getByRole('toolbar', { name: 'Dashboard' }));
    expect(row.getByRole('button', { name: 'Group by: Operation' })).toBeTruthy();
    expect(row.getByRole('button', { name: 'Add filter' })).toBeTruthy();
    expect(row.queryByRole('button', { name: 'Filters' })).toBeNull();
  });
});
