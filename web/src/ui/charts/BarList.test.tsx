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

  it('draws a bar for every row that has a value, however small its share: 2px at least', async () => {
    render(<BarList label="Cost by model" rows={[{ key: 'a', label: 'large-1', value: 4200 }, { key: 'b', label: 'small-1', value: 0.01 }]} format={money} />);
    const bars = [...screen.getByRole('list').querySelectorAll<HTMLElement>('.hb-t')];
    // A share that rounds to no width is still a row with a bar.
    expect(bars.map((b) => b.style.width)).toEqual(['100%', '0%']);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../../styles/charts.css`, 'utf8');
    expect(/\.hb-t\{([^}]*)\}/.exec(css)![1]).toContain('min-width:2px');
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

  it('writes a name in the text face, whatever it names, and only a row told it is a raw id in the code font', () => {
    // A model, an operation, a vendor, an agent and a group are names (docs/web.md, "A name"): no row of them says
    // mono, and the list sets none in the code font. A trace's id is no name: its row says so.
    render(<BarList label="Cost by key" format={money} rows={[
      { key: 'large-1', label: 'large-1', value: 6 }, { key: 'support.reply', label: 'support.reply', value: 5 }, { key: 'fake-a', label: 'fake-a', value: 4 },
      { key: 'support-bot', label: 'support-bot', value: 3 }, { key: 'support', label: 'support', value: 2 },
      { key: '4bf92f3577b34da6', label: '4bf92f3577b34da6', value: 1, mono: true },
    ]} />);
    const names = [...screen.getByRole('list', { name: 'Cost by key' }).querySelectorAll('.hb-l')];
    expect(names.map((n) => [n.textContent, n.className])).toEqual([
      ['large-1', 'hb-l'], ['support.reply', 'hb-l'], ['fake-a', 'hb-l'], ['support-bot', 'hb-l'], ['support', 'hb-l'], ['4bf92f3577b34da6', 'hb-l mono'],
    ]);
  });

  it('draws a failing row\'s bar in the failing color and taller rows when told', () => {
    const { rerender } = render(<BarList label="Errors by model" format={money} rows={[{ key: 'large-1', label: 'large-1', value: 2, tone: 'fail' }, { key: 'rest', label: '2 others', value: 1 }]} />);
    const list = screen.getByRole('list', { name: 'Errors by model' });
    expect([...list.querySelectorAll('.hb-t')].map((t) => t.className)).toEqual(['hb-t fail', 'hb-t']);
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
