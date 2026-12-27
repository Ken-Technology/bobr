// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RangeChip } from './RangeChip';

const OPTIONS = [
  { value: '1h', label: 'Last hour' },
  { value: '24h', label: 'Last 24 hours' },
  { value: '7d', label: 'Last 7 days' },
];

describe('RangeChip', () => {
  it('shows the chosen range on the chip and offers the others in a menu, the chosen one ticked and focused', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<RangeChip value="24h" options={OPTIONS} onChange={onChange} />);
    const chip = screen.getByRole('button', { name: 'Time range: Last 24 hours' });
    expect(chip.className).toBe('btn out pick');
    expect(chip.querySelector('.pick-v')!.textContent).toBe('Last 24 hours');
    await user.click(chip);
    const rows = within(screen.getByRole('menu', { name: 'Time range' })).getAllByRole('menuitemradio');
    expect(rows.map((r) => [r.textContent, r.getAttribute('aria-checked'), r.className])).toEqual([
      ['Last hour', 'false', 'menu-row'],
      ['Last 24 hours', 'true', 'menu-row on'],
      ['Last 7 days', 'false', 'menu-row'],
    ]);
    expect(rows[1].querySelector('svg.tick')).not.toBeNull();
    expect(document.activeElement).toBe(rows[1]);
    await user.click(rows[2]);
    expect(onChange).toHaveBeenCalledWith('7d');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(chip);
  });

  it('draws the caller\'s custom range under the list, in a dialog, and shows a value that is no option as it is', async () => {
    const user = userEvent.setup();
    render(<RangeChip label="Period" value="1 Dec to 7 Dec" options={OPTIONS} onChange={() => undefined}
      custom={<label>From <input type="date" aria-label="From" /></label>} />);
    const chip = screen.getByRole('button', { name: 'Period: 1 Dec to 7 Dec' });
    await user.click(chip);
    const panel = screen.getByRole('dialog', { name: 'Period' });
    // In a dialog the rows are plain buttons that say which one is pressed.
    expect(within(panel).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')])).toEqual([
      ['Last hour', 'false'], ['Last 24 hours', 'false'], ['Last 7 days', 'false'],
    ]);
    const custom = panel.querySelector('.pop-custom')!;
    expect(custom.previousElementSibling!.className).toBe('pop-sep');
    expect(within(custom as HTMLElement).getByLabelText('From')).toBeTruthy();
  });
});
