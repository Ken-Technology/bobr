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

  it('draws no custom section for a custom that is nothing, and never starts the panel with a separator', async () => {
    const user = userEvent.setup();
    for (const custom of [false, null, undefined, '']) {
      const { unmount } = render(<RangeChip value="24h" options={OPTIONS} onChange={() => undefined} custom={custom} />);
      await user.click(screen.getByRole('button', { name: 'Time range: Last 24 hours' }));
      const panel = screen.getByRole('menu', { name: 'Time range' });
      expect([panel.querySelector('.pop-custom'), panel.querySelector('.pop-sep')]).toEqual([null, null]);
      unmount();
    }
    // Only the caller's fields: no list above them, so no line above them either.
    render(<RangeChip value="1 Dec to 7 Dec" options={[]} onChange={() => undefined} custom={<input type="date" aria-label="From" />} />);
    await user.click(screen.getByRole('button', { name: 'Time range: 1 Dec to 7 Dec' }));
    const panel = screen.getByRole('dialog', { name: 'Time range' });
    expect(panel.firstElementChild!.className).toBe('pop-custom');
    expect(panel.querySelector('.pop-sep')).toBeNull();
  });

  it('marks the line above the custom range as a separator', async () => {
    const user = userEvent.setup();
    render(<RangeChip value="24h" options={OPTIONS} onChange={() => undefined} custom={<input type="date" aria-label="From" />} />);
    await user.click(screen.getByRole('button', { name: 'Time range: Last 24 hours' }));
    expect(within(screen.getByRole('dialog')).getByRole('separator').className).toBe('pop-sep');
  });

  it('shows its label alone when no range is chosen', () => {
    render(<RangeChip value="" options={OPTIONS} onChange={() => undefined} />);
    const chip = screen.getByRole('button', { name: 'Time range' });
    expect(chip.getAttribute('aria-label')).toBe('Time range');
    expect(chip.querySelector('.pick-v')!.textContent).toBe('Time range');
  });

  it('gives each row its full text as a title, for a label too long for the panel', async () => {
    const user = userEvent.setup();
    const long = `Since the release of ${'support.reply '.repeat(6)}on fake-a`;
    expect(long.length).toBeGreaterThan(100);
    render(<RangeChip value="24h" options={[...OPTIONS, { value: 'long', label: long }]} onChange={() => undefined} />);
    await user.click(screen.getByRole('button', { name: 'Time range: Last 24 hours' }));
    const row = screen.getByRole('menuitemradio', { name: long });
    expect(row.title).toBe(long);
    // The text is in a box of its own that ends in an ellipsis (styles/menus.css); the tick stays beside it.
    expect(row.querySelector('.pop-t')!.textContent).toBe(long);
    expect(screen.getByRole('menuitemradio', { name: 'Last 24 hours' }).querySelector('.pop-t + svg.tick')).not.toBeNull();
  });
});
