// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RangeChip, shortRange } from './RangeChip';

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

  it('writes a custom range short: the day once, the month once, the time only where it says something', () => {
    // A drill-through into one hour: the day once.
    expect(shortRange('2026-12-26T10:00:00Z', '2026-12-26T12:00:00Z')).toBe('Dec 26, 10:00 to 12:00');
    // Whole days of one month, then of two.
    expect(shortRange('2026-12-21T00:00:00Z', '2026-12-27T00:00:00Z')).toBe('Dec 21 to 27');
    expect(shortRange('2026-12-21T00:00:00Z', '2027-01-03T00:00:00Z')).toBe('Dec 21 to Jan 3');
    // The same day and month a year on is no single day and no single month.
    expect(shortRange('2025-12-21T00:00:00Z', '2026-12-21T00:00:00Z')).toBe('Dec 21 to Dec 21');
    expect(shortRange('2025-12-21T00:00:00Z', '2026-12-27T00:00:00Z')).toBe('Dec 21 to Dec 27');
    // Days apart with a time of day: both are kept, or an hour over midnight would read as two days.
    expect(shortRange('2026-12-26T23:00:00Z', '2026-12-27T00:30:00Z')).toBe('Dec 26, 23:00 to Dec 27, 00:30');
    expect(shortRange('2026-12-21T00:00:00Z')).toBe('Since Dec 21');
    expect(shortRange('2026-12-21T09:30:00Z')).toBe('Since Dec 21, 09:30');
    expect(shortRange(undefined, '2026-12-27T00:00:00Z')).toBe('Until Dec 27');
    // Nothing to write: no dates, or text that is no date.
    expect([shortRange(), shortRange('soon', '2026-12-27T00:00:00Z'), shortRange('2026-12-21T00:00:00Z', 'later')]).toEqual(['', '', '']);
  });

  it("never cuts a custom range's dates on the closed chip: it shows them short, with the whole text as its title", async () => {
    const user = userEvent.setup();
    const dates = { value: 'dates', label: 'Dec 26, 10:00 - Dec 26, 12:00', since: '2026-12-26T10:00:00Z', until: '2026-12-26T12:00:00Z' };
    const { rerender } = render(<RangeChip value="dates" options={[...OPTIONS, dates]} onChange={() => undefined} />);
    // The name a screen reader gets is the whole text; the chip shows the short one in a box that is not cut.
    const chip = screen.getByRole('button', { name: 'Time range: Dec 26, 10:00 - Dec 26, 12:00' });
    expect([chip.querySelector('.pick-v')!.textContent, chip.querySelector('.pick-v')!.className, chip.title])
      .toEqual(['Dec 26, 10:00 to 12:00', 'pick-v whole', 'Dec 26, 10:00 - Dec 26, 12:00']);
    // The open menu lists the range as the caller wrote it.
    await user.click(chip);
    expect(screen.getByRole('menuitemradio', { name: 'Dec 26, 10:00 - Dec 26, 12:00' }).getAttribute('aria-checked')).toBe('true');
    await user.keyboard('{Escape}');
    // A preset is cut at the chip's width and needs no title.
    rerender(<RangeChip value="24h" options={[...OPTIONS, dates]} onChange={() => undefined} />);
    const preset = screen.getByRole('button', { name: 'Time range: Last 24 hours' });
    expect([preset.querySelector('.pick-v')!.className, preset.title]).toEqual(['pick-v', '']);
    // The caller's own text for a custom range is shown whole too.
    rerender(<RangeChip value="1 Dec to 7 Dec" options={OPTIONS} onChange={() => undefined} />);
    expect(screen.getByRole('button', { name: 'Time range: 1 Dec to 7 Dec' }).querySelector('.pick-v')!.className).toBe('pick-v whole');
  });

  it('is hidden beside an open peek, as the rest of a toolbar but its search', () => {
    render(<RangeChip value="24h" options={OPTIONS} onChange={() => undefined} />);
    expect(screen.getByRole('button', { name: 'Time range: Last 24 hours' }).parentElement!.className).toBe('pop-wrap pk-hide');
  });
});
