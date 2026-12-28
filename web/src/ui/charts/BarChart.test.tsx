// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { count } from '../../lib/format';
import { BarChart } from './BarChart';
import type { LineSeries } from './LineChart';

// The tests of a running bucket set the zone the times are read in.
declare const process: { env: Record<string, string | undefined> };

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

  it('names the lighter bar of a day that still runs in its legend, and knows that it runs by the time its values were read', () => {
    const days = ['2026-11-21T00:00:00Z', '2026-11-22T00:00:00Z', '2026-11-23T00:00:00Z', '2026-11-24T00:00:00Z'];
    const items = () => [...document.querySelectorAll('.ch-legend li')].map((li) => li.textContent);
    const zone = process.env.TZ;
    process.env.TZ = 'UTC';
    try {
      // Half an hour into Nov 24: the caller says only when it read the values.
      const { unmount } = draw({ buckets: days, now: new Date('2026-11-24T00:30:00Z') });
      expect(bars('ok').map((b) => b.getAttribute('class'))).toEqual(['ch-bar', 'ch-bar', 'ch-bar ch-open']);
      expect(items()).toEqual(['Success', 'Error', 'Today so far']);
      // The key is a lighter bar in no series' color: every series' bar is lighter there.
      expect(document.querySelector('.ch-legend li:last-child i')!.className).toBe('ch-any ch-open-k');
      fireEvent.keyDown(plot(), { key: 'End' });
      expect(document.querySelector('.ch-tip.on .d')!.textContent).toBe('Today so far, 00:30');
      unmount();
      // One series: the key is in its color. At noon the day still runs.
      const noon = new Date('2026-11-24T12:00:00Z');
      const one = draw({ buckets: days, now: noon, series: [SERIES[0]] });
      expect(bars('ok').at(-1)!.getAttribute('class')).toBe('ch-bar ch-open');
      expect(document.querySelector('.ch-legend li:last-child i')!.className).toBe('ch-s1 ch-open-k');
      one.unmount();
      // legend "running": the key alone. No bar in the day that runs: no key.
      const only = draw({ buckets: days, now: noon, legend: 'running' });
      expect(items()).toEqual(['Today so far']);
      only.unmount();
      const none = draw({ buckets: days, now: noon, series: [{ key: 'ok', label: 'Success', points: [900, 700, 0, 0] }] });
      expect(items()).toEqual(['Success']);
      none.unmount();
      // The day after, every bar is whole; and so it is for a caller that gives no time.
      const after = draw({ buckets: days, now: new Date('2026-11-25T00:30:00Z') });
      expect(bars('ok').map((b) => b.getAttribute('class'))).toEqual(['ch-bar', 'ch-bar', 'ch-bar']);
      expect(items()).toEqual(['Success', 'Error']);
      after.unmount();
      draw({ buckets: days });
      expect(bars('ok').map((b) => b.getAttribute('class'))).toEqual(['ch-bar', 'ch-bar', 'ch-bar']);
    } finally {
      if (zone === undefined) delete process.env.TZ;
      else process.env.TZ = zone;
    }
  });

  it('has no key for buckets that are no times: the bar of the last one is lighter when its caller says it runs', () => {
    draw({ open: true });
    expect(bars('ok').at(-1)!.getAttribute('class')).toBe('ch-bar ch-open');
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
