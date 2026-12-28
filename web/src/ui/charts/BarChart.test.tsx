// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { count } from '../../lib/format';
import { BarChart } from './BarChart';
import type { LineSeries } from './LineChart';

const DAYS = ['Nov 18', 'Nov 19', 'Nov 20', 'Nov 21'];
const SERIES: LineSeries[] = [
  { key: 'ok', label: 'Success', points: [900, 700, 0, 500] },
  { key: 'error', label: 'Error', points: [100, null, 50, 100], tone: 'fail' },
];
const draw = (p: Partial<Parameters<typeof BarChart>[0]> = {}) =>
  render(<BarChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" {...p} />);
const plot = () => screen.getByRole('img', { name: 'Calls per day' });
const bars = (key: string) => [...plot().querySelectorAll(`g[data-series="${key}"] rect`)];
const num = (el: Element, name: string) => Number(el.getAttribute(name));
// The plot is 720 wide in jsdom, from 44 to 714: four buckets of 167.5px.
const place = () => vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({ left: 0, top: 0, width: 670, height: 236, right: 670, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
const hit = () => plot().querySelector('rect.ch-hit')!;

describe('BarChart', () => {
  afterEach(() => vi.restoreAllMocks());

  it('draws no band for a series that has one: a band is a line\'s, and the axis stays the bars\' own', () => {
    const { container } = draw({ series: [{ ...SERIES[0], band: DAYS.map(() => [0, 5000] as [number, number]) }, SERIES[1]], bandsLabel: 'Baseline' });
    expect(plot().querySelector('.ch-rib')).toBeNull();
    expect([...plot().querySelectorAll('g > text')].map((t) => t.textContent)).toEqual(['0', '400', '800', '1,200']);
    expect(container.querySelector('.ch-key')).toBeNull();
    expect(container.querySelector('caption')!.textContent).toBe('Calls per day');
  });

  it('draws a bar per bucket, the series stacked from the first up, each in its color', () => {
    draw();
    expect([...plot().querySelectorAll('g[data-series]')].map((g) => g.getAttribute('class'))).toEqual(['ch-bars ch-s1', 'ch-bars ch-fail']);
    // A bucket with nothing of a series has no bar of it.
    expect(bars('ok')).toHaveLength(3);
    expect(bars('error')).toHaveLength(3);
    // The axis reaches the tallest stack, 1,000, in round steps: 236 high, the plot runs from 10 to 210 for 0 to 1,200.
    expect([...plot().querySelectorAll('g > text')].map((t) => t.textContent)).toEqual(['0', '400', '800', '1,200']);
    const [ok, error] = [bars('ok')[0], bars('error')[0]];
    expect(num(ok, 'y') + num(ok, 'height')).toBeCloseTo(210, 5);
    expect(num(ok, 'height')).toBeCloseTo(150, 5);
    // The second series sits on the first.
    expect(num(error, 'y') + num(error, 'height')).toBeCloseTo(num(ok, 'y'), 5);
    expect(num(error, 'height')).toBeCloseTo(100 / 6, 5);
    // Each bar is in the middle of its bucket's share of the plot.
    expect(num(ok, 'x') + num(ok, 'width') / 2).toBeCloseTo(44 + 167.5 / 2, 5);
    expect(num(error, 'x')).toBe(num(ok, 'x'));
    // Alone in its bucket, the second series stands on the floor.
    expect(num(bars('error')[1], 'y') + num(bars('error')[1], 'height')).toBeCloseTo(210, 5);
  });

  it('labels every bucket under its bar, and names each series in the legend with a dot', () => {
    draw();
    const labels = [...plot().querySelectorAll('text.ch-x')];
    expect(labels.map((t) => t.textContent)).toEqual(DAYS);
    expect(labels.map((t) => t.getAttribute('text-anchor'))).toEqual(['middle', 'middle', 'middle', 'middle']);
    expect(num(labels[0], 'x')).toBeCloseTo(44 + 167.5 / 2, 5);
    const legend = screen.getByRole('list', { name: 'Legend' });
    expect(within(legend).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Success', 'Error']);
    expect([...legend.querySelectorAll('i')].map((i) => i.className)).toEqual(['ch-s1', 'ch-fail']);
  });

  it('has no key of a dashed step in its legend: the bar of a day that still runs is lighter, and no line is dashed', () => {
    draw({ buckets: ['2026-11-21T00:00:00Z', '2026-11-22T00:00:00Z', '2026-11-23T00:00:00Z', '2026-11-24T00:00:00Z'], open: true });
    expect(within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Success', 'Error']);
  });

  it('reads the bar under the pointer: its series as they are stacked, the other bars stepping back, and no hairline', () => {
    place();
    const { container, rerender } = draw({ tooltipHref: (p) => `#/calls?day=${p.bucket}`, tooltipLabel: () => 'View 600 calls', open: true });
    fireEvent.pointerMove(hit(), { clientX: 650 });
    const tip = container.querySelector('.ch-tip.on')!;
    expect(tip.querySelector('.d')!.textContent).toBe('Nov 21, so far');
    expect([...tip.querySelectorAll('.r')].map((r) => r.textContent)).toEqual(['Success500', 'Error100']);
    expect(tip.querySelector('a.ch-tip-a')!.getAttribute('href')).toBe('#/calls?day=Nov 21');
    expect(plot().querySelector('line.ch-hair')).toBeNull();
    expect(bars('ok').map((b) => b.getAttribute('class'))).toEqual(['ch-bar ch-dim', 'ch-bar ch-dim', 'ch-bar ch-open']);
    // A bucket is its whole share of the plot, not the nearest tick.
    rerender(<BarChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" />);
    fireEvent.pointerMove(hit(), { clientX: 160 });
    expect(container.querySelector('.ch-tip.on .d')!.textContent).toBe('Nov 18');
  });

  it('reports the part of the bar that is clicked, moves by keyboard and has the table of its values', () => {
    place();
    const onPoint = vi.fn();
    const { container } = draw({ onPoint, table: true });
    // Nov 18: Success from 210 up to 60, Error from 60 to 43.
    fireEvent.click(hit(), { clientX: 10, clientY: 150 });
    expect(onPoint).toHaveBeenLastCalledWith('ok', 'Nov 18');
    fireEvent.click(hit(), { clientX: 10, clientY: 50 });
    expect(onPoint).toHaveBeenLastCalledWith('error', 'Nov 18');
    fireEvent.keyDown(plot(), { key: 'End' });
    expect(container.querySelector('.ch-tip.on .d')!.textContent).toBe('Nov 21');
    const rows = within(screen.getByRole('table', { name: 'Calls per day' })).getAllByRole('row').map((r) => [...r.children].map((c) => c.textContent));
    expect(rows).toEqual([['Time', 'Success', 'Error'], ['Nov 18', '900', '100'], ['Nov 19', '700', ''], ['Nov 20', '0', '50'], ['Nov 21', '500', '100']]);
  });

  it('draws no bar under zero, and nothing without a series', () => {
    const { container, rerender } = draw({ series: [{ key: 'a', label: 'a', points: [-5, 10, NaN, 4] }] });
    expect(bars('a')).toHaveLength(2);
    expect([...plot().querySelectorAll('g > text')].map((t) => t.textContent)).toEqual(['0', '4', '8', '12']);
    rerender(<BarChart series={[]} buckets={DAYS} format={count} label="Calls per day" />);
    expect(container.innerHTML).toBe('');
  });

  it('draws no link when told links={false}', () => {
    place();
    const linked = SERIES.map((x) => ({ ...x, link: '#/calls', href: () => '#/calls' }));
    const { container } = draw({ series: linked, tooltipHref: () => '#/calls', links: false });
    fireEvent.pointerMove(hit(), { clientX: 100 });
    expect(container.querySelector('.ch-tip.on')).toBeTruthy();
    expect(container.querySelector('a')).toBeNull();
  });
});
