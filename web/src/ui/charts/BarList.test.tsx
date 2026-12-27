// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import { money } from '../../lib/format';
import { BarList } from './BarList';

const ROWS = [
  { key: 'fake-a', label: 'fake-a', value: 1902.4, href: '#/vendors/fake-a' },
  { key: 'fake-b', label: 'fake-b', value: 951.2 },
  { key: 'fake-c', label: 'fake-c', value: 0 },
];

describe('BarList', () => {
  it('is a named list with a row per key, in the order given: its name, a bar, its value', () => {
    render(<BarList label="Spend by vendor" rows={ROWS} format={money} />);
    const items = within(screen.getByRole('list', { name: 'Spend by vendor' })).getAllByRole('listitem');
    expect(items.map((li) => li.querySelector('.hb-l')!.textContent)).toEqual(['fake-a', 'fake-b', 'fake-c']);
    expect(items.map((li) => li.querySelector('.hb-v')!.textContent)).toEqual(['$1,902.40', '$951.20', '$0.00']);
  });

  it('sizes each bar by its share of the largest value, and draws none for nothing', () => {
    render(<BarList label="Spend by vendor" rows={ROWS} format={money} />);
    const bars = [...screen.getByRole('list').querySelectorAll('li')].map((li) => (li.querySelector('.hb-t') as HTMLElement | null)?.style.width);
    expect(bars).toEqual(['100%', '50%', undefined]);
  });

  it('makes a row with an address one link, name, bar and value, with a chevron; a row without is no link', () => {
    render(<BarList label="Spend by vendor" rows={ROWS} format={money} />);
    const link = screen.getByRole('link', { name: 'fake-a, $1,902.40' });
    expect(link.getAttribute('href')).toBe('#/vendors/fake-a');
    expect(link.className).toBe('hb-row');
    expect([...link.children].map((c) => c.getAttribute('class'))).toEqual(['hb-l', 'hb-t', 'hb-v', 'i s12 go']);
    expect(screen.getAllByRole('link')).toHaveLength(1);
    const plain = screen.getByText('fake-b').parentElement!;
    expect([plain.tagName, plain.className]).toEqual(['DIV', 'hb-row']);
    expect(plain.querySelector('svg')).toBeNull();
  });

  it('says on a row\'s link what the list behind it holds, when that is not what the number counts', () => {
    render(<BarList label="Failed calls" format={String} rows={[{ key: 'a', label: 'fake-a', value: 4, href: '#/calls', title: 'Opens the calls with a failed attempt' }, { key: 'b', label: 'fake-b', value: 2, href: '#/calls' }]} />);
    expect(screen.getAllByRole('link').map((a) => a.getAttribute('title'))).toEqual(['Opens the calls with a failed attempt', null]);
  });

  it('draws a failing row\'s bar in the failing color, a name in the code face when told, and taller rows when told', () => {
    const { rerender } = render(<BarList label="Errors by model" format={money} rows={[{ key: 'large-1', label: 'large-1', value: 2, tone: 'fail', mono: true }, { key: 'rest', label: '2 others', value: 1 }]} />);
    const list = screen.getByRole('list', { name: 'Errors by model' });
    expect([...list.querySelectorAll('.hb-t')].map((t) => t.className)).toEqual(['hb-t fail', 'hb-t']);
    expect([...list.querySelectorAll('.hb-l')].map((t) => t.className)).toEqual(['hb-l mono', 'hb-l']);
    expect(list.className).toBe('hbars');
    rerender(<BarList label="Errors by model" format={money} rows={[]} tall />);
    expect(screen.getByRole('list', { name: 'Errors by model' }).className).toBe('hbars tall');
  });

  it('draws a row with no value as the dash, with no bar, and reads it as no value', () => {
    render(<BarList label="Latency by model" format={money} rows={[
      { key: 'large-1', label: 'large-1', value: 4, href: '#/calls?q=model:large-1' }, { key: 'embed-1', label: 'embed-1', value: null, href: '#/calls?q=model:embed-1' },
      { key: 'small-1', label: 'small-1', value: null },
    ]} />);
    const items = within(screen.getByRole('list', { name: 'Latency by model' })).getAllByRole('listitem');
    // None is not $0.00: the faint dash every empty cell shows, and format is never asked for it.
    expect(items.map((li) => [li.querySelector('.hb-v')!.textContent, li.querySelector('.hb-v')!.className])).toEqual([['$4.00', 'hb-v'], ['–', 'hb-v hb-none'], ['–', 'hb-v hb-none']]);
    expect(items.map((li) => li.querySelector('.hb-t') !== null)).toEqual([true, false, false]);
    expect(screen.getByRole('link', { name: 'embed-1, no value' }).getAttribute('href')).toBe('#/calls?q=model:embed-1');
  });

  it('draws an empty list for no rows', () => {
    render(<BarList label="Spend by vendor" rows={[]} format={money} />);
    expect(screen.getByRole('list', { name: 'Spend by vendor' }).childElementCount).toBe(0);
  });
});
