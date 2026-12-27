// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MenuChip } from './MenuChip';

const GROUPS = [
  { value: 'none', label: 'Nothing' },
  { value: 'operation', label: 'Operation' },
  { value: 'model', label: 'Model' },
  { value: 'vendor', label: 'Vendor' },
];

describe('MenuChip', () => {
  it('shows its label, the chosen value and a chevron, and says both to a screen reader', () => {
    render(<MenuChip label="Group by" value="operation" options={GROUPS} onChange={() => undefined} />);
    const chip = screen.getByRole('button', { name: 'Group by: Operation' });
    expect(chip.className).toBe('btn out pick');
    expect(chip.querySelector('.pick-v')!.textContent).toBe('Group by: Operation');
    expect(chip.getAttribute('aria-haspopup')).toBe('menu');
    expect(chip.getAttribute('aria-expanded')).toBe('false');
    // The chevron is the last thing in it, and nothing is before the words unless an icon is asked for.
    expect(chip.lastElementChild!.getAttribute('class')).toContain('pick-chev');
    expect(chip.firstElementChild!.className).toBe('pick-v');
  });

  it('opens a menu of its choices, the chosen one ticked and focused, and reports the one picked', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<MenuChip label="Group by" value="operation" options={GROUPS} onChange={onChange} />);
    const chip = screen.getByRole('button', { name: 'Group by: Operation' });
    await user.click(chip);
    expect(chip.getAttribute('aria-expanded')).toBe('true');
    const rows = within(screen.getByRole('menu', { name: 'Group by' })).getAllByRole('menuitemradio');
    expect(rows.map((r) => [r.textContent, r.getAttribute('aria-checked'), r.className])).toEqual([
      ['Nothing', 'false', 'menu-row'], ['Operation', 'true', 'menu-row on'], ['Model', 'false', 'menu-row'], ['Vendor', 'false', 'menu-row'],
    ]);
    expect(rows[1].querySelector('svg.tick')).not.toBeNull();
    expect(rows[0].querySelector('svg.tick')).toBeNull();
    expect(document.activeElement).toBe(rows[1]);
    await user.click(rows[3]);
    expect(onChange).toHaveBeenCalledWith('vendor');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(chip);
  });

  it('is worked by keyboard as the other menus: Enter opens it, the arrows move, Enter picks, Escape closes it and gives the focus back', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<MenuChip label="Group by" value="operation" options={GROUPS} onChange={onChange} />);
    const chip = screen.getByRole('button', { name: 'Group by: Operation' });
    await user.tab();
    expect(document.activeElement).toBe(chip);
    await user.keyboard('{Enter}');
    const rows = () => screen.getAllByRole('menuitemradio');
    expect(document.activeElement).toBe(rows()[1]);
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(rows()[2]);
    // The arrows go round.
    await user.keyboard('{ArrowDown}{ArrowDown}');
    expect(document.activeElement).toBe(rows()[0]);
    await user.keyboard('{ArrowUp}');
    expect(document.activeElement).toBe(rows()[3]);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(chip);
    expect(onChange).not.toHaveBeenCalled();
    await user.keyboard('{Enter}{ArrowUp}{Enter}');
    expect(onChange).toHaveBeenCalledWith('none');
    expect(document.activeElement).toBe(chip);
  });

  it('heads its menu with a line that says what the choice does, which names the menu too', async () => {
    const user = userEvent.setup();
    render(<MenuChip label="Group by" heading="Group every chart by" value="model" options={GROUPS} onChange={() => undefined} />);
    await user.click(screen.getByRole('button', { name: 'Group by: Model' }));
    const menu = screen.getByRole('menu', { name: 'Group every chart by' });
    expect(menu.firstElementChild!.className).toBe('pop-lbl');
    expect(menu.firstElementChild!.textContent).toBe('Group every chart by');
    // The line is no row: the arrows pass it.
    expect(within(menu).getAllByRole('menuitemradio')).toHaveLength(4);
  });

  it('shows a value that is no choice as it is, and its label alone when there is none', () => {
    const { rerender } = render(<MenuChip label="Group by" value="cache_status" options={GROUPS} onChange={() => undefined} />);
    expect(screen.getByRole('button', { name: 'Group by: cache_status' }).querySelector('.pick-v')!.textContent).toBe('Group by: cache_status');
    rerender(<MenuChip label="Group by" value="" options={GROUPS} onChange={() => undefined} />);
    expect(screen.getByRole('button', { name: 'Group by' }).querySelector('.pick-v')!.textContent).toBe('Group by');
  });

  it('is small for a peek\'s bar, starts with an icon when given one, and shows the value alone when bare', () => {
    const { rerender } = render(<MenuChip size="sm" label="Group by" value="model" options={GROUPS} onChange={() => undefined} />);
    expect(screen.getByRole('button', { name: 'Group by: Model' }).className).toBe('btn out sm pick');
    rerender(<MenuChip icon="cal" bare label="Group by" value="model" options={GROUPS} onChange={() => undefined} className="pk-hide" />);
    const chip = screen.getByRole('button', { name: 'Group by: Model' });
    // The name a screen reader hears keeps the label; the chip shows the value.
    expect(chip.querySelector('.pick-v')!.textContent).toBe('Model');
    expect(chip.firstElementChild!.tagName).toBe('svg');
    expect(chip.closest('.pop-wrap')!.className).toBe('pop-wrap pk-hide');
    // With no value a bare chip still says what it picks.
    rerender(<MenuChip bare label="Group by" value="" options={GROUPS} onChange={() => undefined} />);
    expect(screen.getByRole('button', { name: 'Group by' }).querySelector('.pick-v')!.textContent).toBe('Group by');
  });

  it('shows other words in the value\'s place when told, whole and with the value as its title', () => {
    render(<MenuChip bare label="Time range" value="dates" text="Dec 21 to 27" whole
      options={[{ value: 'dates', label: 'Dec 21, 00:00 - Dec 27, 00:00' }]} onChange={() => undefined} />);
    const chip = screen.getByRole('button', { name: 'Time range: Dec 21, 00:00 - Dec 27, 00:00' });
    expect(chip.querySelector('.pick-v')!.textContent).toBe('Dec 21 to 27');
    expect(chip.querySelector('.pick-v')!.className).toBe('pick-v whole');
    expect(chip.getAttribute('title')).toBe('Dec 21, 00:00 - Dec 27, 00:00');
  });

  it('draws what it is given under its choices, after a separator, and is a dialog of plain buttons when told', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<MenuChip label="Group by" value="model" options={GROUPS} onChange={() => undefined}
      below={(close) => <button type="button" role="menuitem" className="menu-row" onClick={close}>Manage groups</button>} />);
    await user.click(screen.getByRole('button', { name: 'Group by: Model' }));
    const extra = within(screen.getByRole('menu', { name: 'Group by' })).getByRole('menuitem', { name: 'Manage groups' });
    expect(extra.previousElementSibling!.className).toBe('pop-sep');
    expect(extra.previousElementSibling!.getAttribute('role')).toBe('separator');
    // It is handed the way to close the menu.
    await user.click(extra);
    expect(screen.queryByRole('menu')).toBeNull();
    rerender(<MenuChip dialog label="Group by" value="model" options={GROUPS} onChange={() => undefined} below={<input aria-label="Another key" />} />);
    await user.click(screen.getByRole('button', { name: 'Group by: Model' }));
    const panel = screen.getByRole('dialog', { name: 'Group by' });
    expect(within(panel).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')])).toEqual([
      ['Nothing', 'false'], ['Operation', 'false'], ['Model', 'true'], ['Vendor', 'false'],
    ]);
    expect(within(panel).getByLabelText('Another key')).toBeTruthy();
    // With no choice there is no line over what is under them.
    rerender(<MenuChip dialog label="Group by" value="" options={[]} onChange={() => undefined} below={<input aria-label="Another key" />} />);
    expect(screen.getByRole('dialog', { name: 'Group by' }).querySelector('.pop-sep')).toBeNull();
  });

  it('gives each row its whole text as a title, for one too long for the panel', async () => {
    const user = userEvent.setup();
    const long = 'A grouping with a name a person typed that is far too long for the menu to hold';
    render(<MenuChip label="Group by" value="long" options={[...GROUPS, { value: 'long', label: long }]} onChange={() => undefined} />);
    await user.click(screen.getByRole('button', { name: `Group by: ${long}` }));
    const row = screen.getByRole('menuitemradio', { name: long });
    expect(row.getAttribute('title')).toBe(long);
    expect(row.querySelector('.pop-t')!.textContent).toBe(long);
  });
});
