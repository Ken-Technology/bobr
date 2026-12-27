// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, onTestFinished, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RangeChip, shortRange } from './RangeChip';

// NOW is the day the dates below are read on: a range inside its year says no year.
const NOW = new Date('2026-12-27T12:00:00Z');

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
    const short = (since?: string, until?: string) => shortRange(since, until, NOW);
    // A drill-through into one hour: the day once.
    expect(short('2026-12-26T10:00:00Z', '2026-12-26T12:00:00Z')).toBe('Dec 26, 10:00 to 12:00');
    // Whole days of one month, then of two. until is the first moment left out (the lists ask for what started
    // before it), so the last day written is the day before it: nothing of Dec 28 is in a range that ends there.
    expect(short('2026-12-21T00:00:00Z', '2026-12-28T00:00:00Z')).toBe('Dec 21 to 27');
    expect(short('2026-12-01T00:00:00Z', '2026-12-08T00:00:00Z')).toBe('Dec 1 to 7');
    expect(short('2026-11-21T00:00:00Z', '2026-12-04T00:00:00Z')).toBe('Nov 21 to Dec 3');
    expect(short('2026-11-21T00:00:00Z', '2026-12-01T00:00:00Z')).toBe('Nov 21 to 30');
    // One whole day (a chart's day bucket) is that day alone.
    expect(short('2026-12-26T00:00:00Z', '2026-12-27T00:00:00Z')).toBe('Dec 26');
    // An end with a time of day is written as it is: the minute says where it stops.
    expect(short('2026-12-21T00:00:00Z', '2026-12-27T12:00:00Z')).toBe('Dec 21, 00:00 to Dec 27, 12:00');
    // Days apart with a time of day: both are kept, or an hour over midnight would read as two days.
    expect(short('2026-12-26T23:00:00Z', '2026-12-27T00:30:00Z')).toBe('Dec 26, 23:00 to Dec 27, 00:30');
    expect(short('2026-12-21T00:00:00Z')).toBe('Since Dec 21');
    expect(short('2026-12-21T09:30:00Z')).toBe('Since Dec 21, 09:30');
    expect(short(undefined, '2026-12-27T00:00:00Z')).toBe('Until Dec 27');
    // Nothing to write: no dates, or text that is no date.
    expect([short(), short('soon', '2026-12-27T00:00:00Z'), short('2026-12-21T00:00:00Z', 'later')]).toEqual(['', '', '']);
  });

  it('keeps the year when the two ends are in different years, or the range is not in the current year', () => {
    const short = (since?: string, until?: string) => shortRange(since, until, NOW);
    // The same day and month a year on: each end says its year, or it would read as one day.
    expect(short('2025-12-21T00:00:00Z', '2026-12-22T00:00:00Z')).toBe('Dec 21, 2025 to Dec 21, 2026');
    expect(short('2025-12-21T00:00:00Z', '2026-12-28T00:00:00Z')).toBe('Dec 21, 2025 to Dec 27, 2026');
    expect(short('2026-12-21T00:00:00Z', '2027-01-04T00:00:00Z')).toBe('Dec 21, 2026 to Jan 3, 2027');
    // The year is the last day's: a range that ends with its year stays inside it.
    expect(short('2026-12-21T00:00:00Z', '2027-01-01T00:00:00Z')).toBe('Dec 21 to 31');
    expect(short('2025-12-21T00:00:00Z', '2026-01-01T00:00:00Z')).toBe('Dec 21 to 31, 2025');
    expect(short('2025-12-31T00:00:00Z', '2026-01-01T00:00:00Z')).toBe('Dec 31, 2025');
    expect(short('2025-12-31T22:00:00Z', '2026-01-01T02:00:00Z')).toBe('Dec 31, 2025, 22:00 to Jan 1, 2026, 02:00');
    // One year that is not this one: said once, with the last date.
    expect(short('2025-12-21T00:00:00Z', '2025-12-28T00:00:00Z')).toBe('Dec 21 to 27, 2025');
    expect(short('2025-11-21T00:00:00Z', '2025-12-04T00:00:00Z')).toBe('Nov 21 to Dec 3, 2025');
    expect(short('2025-12-26T10:00:00Z', '2025-12-26T12:00:00Z')).toBe('Dec 26, 2025, 10:00 to 12:00');
    expect(short('2025-12-26T23:00:00Z', '2025-12-27T00:30:00Z')).toBe('Dec 26, 23:00 to Dec 27, 2025, 00:30');
    expect(short('2027-01-04T00:00:00Z', '2027-01-09T00:00:00Z')).toBe('Jan 4 to 8, 2027');
    // One end alone.
    expect(short('2025-12-21T00:00:00Z')).toBe('Since Dec 21, 2025');
    expect(short('2025-12-21T09:30:00Z')).toBe('Since Dec 21, 2025, 09:30');
    expect(short(undefined, '2025-12-27T00:00:00Z')).toBe('Until Dec 27, 2025');
    // The year is read in UTC, as the dates are, and from the clock when no time is given.
    expect(shortRange('2026-12-21T00:00:00Z', '2026-12-28T00:00:00Z', new Date('2027-01-01T00:00:00Z'))).toBe('Dec 21 to 27, 2026');
    vi.useFakeTimers({ toFake: ['Date'] });
    try {
      vi.setSystemTime(new Date('2028-03-01T00:00:00Z'));
      expect(shortRange('2028-02-01T00:00:00Z', '2028-02-04T00:00:00Z')).toBe('Feb 1 to 3');
      // a leap year's last day of February
      expect(shortRange('2028-02-27T00:00:00Z', '2028-03-01T00:00:00Z')).toBe('Feb 27 to 29');
      expect(shortRange('2026-12-21T00:00:00Z', '2026-12-28T00:00:00Z')).toBe('Dec 21 to 27, 2026');
    } finally {
      vi.useRealTimers();
    }
  });

  it("never cuts a custom range's dates on the closed chip: it shows them short, with the whole text as its title", async () => {
    const user = userEvent.setup();
    const dates = { value: 'dates', label: 'Dec 26, 10:00 - Dec 26, 12:00', since: '2026-12-26T10:00:00Z', until: '2026-12-26T12:00:00Z' };
    // The chip reads the year from the clock: these dates are in its year.
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
    onTestFinished(() => { vi.useRealTimers(); });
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

  it('is small when asked, for a peek\'s bar', () => {
    render(<RangeChip size="sm" value="24h" options={OPTIONS} onChange={() => undefined} />);
    expect(screen.getByRole('button', { name: 'Time range: Last 24 hours' }).className).toBe('btn out sm pick');
  });

  it('offers "Last hour" first when asked and the list has none, and never twice', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const days = OPTIONS.slice(1);
    const { rerender } = render(<RangeChip hour value="7d" options={days} onChange={onChange} />);
    await user.click(screen.getByRole('button', { name: 'Time range: Last 7 days' }));
    expect(screen.getAllByRole('menuitemradio').map((r) => r.textContent)).toEqual(['Last hour', 'Last 24 hours', 'Last 7 days']);
    await user.click(screen.getByRole('menuitemradio', { name: 'Last hour' }));
    expect(onChange).toHaveBeenCalledWith('1h');
    // The chosen hour is on the chip as any other range.
    rerender(<RangeChip hour value="1h" options={days} onChange={onChange} />);
    await user.click(screen.getByRole('button', { name: 'Time range: Last hour' }));
    expect(screen.getByRole('menuitemradio', { name: 'Last hour' }).getAttribute('aria-checked')).toBe('true');
    await user.keyboard('{Escape}');
    // A list that has the hour keeps its own row, where it put it.
    rerender(<RangeChip hour value="7d" options={[{ value: 'all', label: 'All time' }, ...OPTIONS]} onChange={onChange} />);
    await user.click(screen.getByRole('button', { name: 'Time range: Last 7 days' }));
    expect(screen.getAllByRole('menuitemradio').map((r) => r.textContent)).toEqual(['All time', 'Last hour', 'Last 24 hours', 'Last 7 days']);
    await user.keyboard('{Escape}');
    // Not asked for, it is not offered.
    rerender(<RangeChip value="7d" options={days} onChange={onChange} />);
    await user.click(screen.getByRole('button', { name: 'Time range: Last 7 days' }));
    expect(screen.getAllByRole('menuitemradio').map((r) => r.textContent)).toEqual(['Last 24 hours', 'Last 7 days']);
  });

  it('offers a custom range when asked: a row under the list that opens From and To, in UTC, applied with one button', async () => {
    const user = userEvent.setup();
    const onCustom = vi.fn();
    const onChange = vi.fn();
    render(<RangeChip value="24h" options={OPTIONS} onChange={onChange} onCustom={onCustom} />);
    const chip = screen.getByRole('button', { name: 'Time range: Last 24 hours' });
    await user.click(chip);
    // It opens as the menu it always was, with one more row after a line.
    const menu = screen.getByRole('menu', { name: 'Time range' });
    expect(within(menu).getAllByRole('menuitemradio').map((r) => r.textContent)).toEqual(['Last hour', 'Last 24 hours', 'Last 7 days']);
    const row = within(menu).getByRole('menuitem', { name: 'Custom range' });
    expect(row.previousElementSibling!.getAttribute('role')).toBe('separator');
    expect(menu.querySelector('input')).toBeNull();
    await user.click(row);
    // The fields make it a dialog; the ranges stay above them, as plain buttons.
    const panel = screen.getByRole('dialog', { name: 'Time range' });
    expect(within(panel).queryByRole('menuitem', { name: 'Custom range' })).toBeNull();
    expect(within(panel).getByRole('button', { name: 'Last 24 hours' }).getAttribute('aria-pressed')).toBe('true');
    const from = within(panel).getByLabelText('From') as HTMLInputElement;
    const to = within(panel).getByLabelText('To') as HTMLInputElement;
    expect([from.type, to.type]).toEqual(['datetime-local', 'datetime-local']);
    expect(document.activeElement).toBe(from);
    expect(within(panel).getByText('Times are in UTC')).toBeTruthy();
    fireEvent.change(from, { target: { value: '2026-12-26T10:00' } });
    fireEvent.change(to, { target: { value: '2026-12-26T12:30' } });
    await user.click(within(panel).getByRole('button', { name: 'Apply' }));
    // The times are read in UTC, as the lists write theirs, and handed over as the address holds them.
    expect(onCustom).toHaveBeenCalledWith('2026-12-26T10:00:00Z', '2026-12-26T12:30:00Z');
    expect(onChange).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(chip);
    // Opened again it is the menu again.
    await user.click(chip);
    expect(screen.getByRole('menu', { name: 'Time range' }).querySelector('input')).toBeNull();
    // A range still picks from under open fields.
    await user.click(screen.getByRole('menuitem', { name: 'Custom range' }));
    await user.click(screen.getByRole('button', { name: 'Last 7 days' }));
    expect(onChange).toHaveBeenCalledWith('7d');
  });

  it('starts a custom range from the dates the chip shows, and applies it with Enter in a field', async () => {
    const user = userEvent.setup();
    const onCustom = vi.fn();
    const dates = { value: 'dates', label: 'Dec 26, 10:00 - Dec 26, 12:00', since: '2026-12-26T10:00:00Z', until: '2026-12-26T12:00:00.000Z' };
    render(<RangeChip value="dates" options={[...OPTIONS, dates]} onChange={() => undefined} onCustom={onCustom} />);
    await user.click(screen.getByRole('button', { name: 'Time range: Dec 26, 10:00 - Dec 26, 12:00' }));
    await user.click(screen.getByRole('menuitem', { name: 'Custom range' }));
    const from = screen.getByLabelText('From') as HTMLInputElement;
    const to = screen.getByLabelText('To') as HTMLInputElement;
    expect([from.value, to.value]).toEqual(['2026-12-26T10:00', '2026-12-26T12:00']);
    fireEvent.change(to, { target: { value: '2026-12-26T18:00' } });
    to.focus();
    await user.keyboard('{Enter}');
    expect(onCustom).toHaveBeenCalledWith('2026-12-26T10:00:00Z', '2026-12-26T18:00:00Z');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('says what a custom range lacks under its field, and applies nothing until it has a start and a later end', async () => {
    const user = userEvent.setup();
    const onCustom = vi.fn();
    render(<RangeChip value="24h" options={OPTIONS} onChange={() => undefined} onCustom={onCustom} />);
    await user.click(screen.getByRole('button', { name: 'Time range: Last 24 hours' }));
    await user.click(screen.getByRole('menuitem', { name: 'Custom range' }));
    const panel = screen.getByRole('dialog', { name: 'Time range' });
    const from = within(panel).getByLabelText('From') as HTMLInputElement;
    const to = within(panel).getByLabelText('To') as HTMLInputElement;
    const apply = within(panel).getByRole('button', { name: 'Apply' });
    await user.click(apply);
    expect(from.getAttribute('aria-invalid')).toBe('true');
    expect(document.getElementById(from.getAttribute('aria-describedby')!)!.textContent).toBe('Pick a start.');
    // The field with the problem has the focus.
    expect(document.activeElement).toBe(from);
    fireEvent.change(from, { target: { value: '2026-12-26T10:00' } });
    await user.click(apply);
    expect(from.getAttribute('aria-invalid')).toBeNull();
    expect(document.getElementById(to.getAttribute('aria-describedby')!)!.textContent).toBe('Pick an end.');
    expect(document.activeElement).toBe(to);
    fireEvent.change(to, { target: { value: '2026-12-26T10:00' } });
    await user.click(apply);
    expect(document.getElementById(to.getAttribute('aria-describedby')!)!.textContent).toBe('Pick an end after the start.');
    expect(onCustom).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog', { name: 'Time range' })).toBeTruthy();
    fireEvent.change(to, { target: { value: '2026-12-27T10:00' } });
    await user.click(apply);
    expect(onCustom).toHaveBeenCalledWith('2026-12-26T10:00:00Z', '2026-12-27T10:00:00Z');
  });

  it('draws the caller\'s own custom fields in place of its own when given both', async () => {
    const user = userEvent.setup();
    render(<RangeChip value="24h" options={OPTIONS} onChange={() => undefined} onCustom={() => undefined} custom={<input type="date" aria-label="Day" />} />);
    await user.click(screen.getByRole('button', { name: 'Time range: Last 24 hours' }));
    const panel = screen.getByRole('dialog', { name: 'Time range' });
    expect(within(panel).getByLabelText('Day')).toBeTruthy();
    expect(within(panel).queryByText('Custom range')).toBeNull();
  });

  it('is hidden beside an open peek, as the rest of a toolbar but its search', () => {
    render(<RangeChip value="24h" options={OPTIONS} onChange={() => undefined} />);
    expect(screen.getByRole('button', { name: 'Time range: Last 24 hours' }).parentElement!.className).toBe('pop-wrap pk-hide');
  });
});
