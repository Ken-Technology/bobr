// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { count, duration, percent } from '../../lib/format';
import { ChartCard } from '../ChartCard';
import { Panel } from '../kit';
import { Peek } from '../Peek';
import { Sheet } from '../Sheet';
import { axisText } from './axis';
import { ChartRest } from './frame';
import { LineChart, type LineSeries, seriesClass } from './LineChart';

// The tests of a running bucket set the zone the times are read in.
declare const process: { env: Record<string, string | undefined> };

const DAYS = ['Nov 18', 'Nov 19', 'Nov 20', 'Nov 21', 'Nov 22', 'Nov 23', 'Nov 24'];
const SERIES: LineSeries[] = [
  { key: 'support.reply', label: 'support.reply', points: [900, 950, 800, 1000, 700, 951, 400] },
  { key: 'support.classify', label: 'support.classify', points: [300, 310, 290, 320, 280, 330, 100] },
  { key: '_other', label: 'Others', points: [40, 30, 50, 20, 60, 10, 5], tone: 'other' },
];
const draw = (p: Partial<Parameters<typeof LineChart>[0]> = {}) =>
  render(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" {...p} />);
const plot = () => screen.getByRole('img', { name: 'Calls per day' });
const line = (key: string) => plot().querySelector(`path[data-series="${key}"]`)!;
const segments = (el: Element) => (el.getAttribute('d')!.match(/[ML]/g) ?? []).join('');
const texts = (sel: string) => [...plot().querySelectorAll(sel)].map((t) => t.textContent);
// The plot is 720 wide in jsdom; this says where it sits, so a pointer lands on a bucket.
const place = () => vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({ left: 0, top: 0, width: 600, height: 236, right: 600, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
const hit = () => plot().querySelector('rect.ch-hit')!;
// jsdom has no ResizeObserver: this one reports the plot's width as soon as it observes it.
const sized = (width: number) => vi.stubGlobal('ResizeObserver', class {
  constructor(private cb: ResizeObserverCallback) {}
  observe() {
    this.cb([{ contentRect: { width } } as ResizeObserverEntry], this as unknown as ResizeObserver);
  }
  unobserve() {}
  disconnect() {}
});

describe('LineChart', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('draws a line per series, colored by its place or its tone, and names each in the legend', () => {
    draw();
    expect([...plot().querySelectorAll('path[data-series]')].map((p) => p.getAttribute('class'))).toEqual(['ch-line ch-s1', 'ch-line ch-s2', 'ch-line ch-other']);
    expect(segments(line('support.reply'))).toBe('MLLLLLL');
    const legend = screen.getByRole('list', { name: 'Legend' });
    expect(within(legend).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['support.reply', 'support.classify', 'Others']);
    expect([...legend.querySelectorAll('i')].map((i) => i.className)).toEqual(['ch-s1', 'ch-s2', 'ch-other']);
    expect([seriesClass({}, 0), seriesClass({}, 7), seriesClass({ tone: 'fail' }, 3), seriesClass({ tone: 'ok' }, 0), seriesClass({ tone: 'compare' }, 1)]).toEqual(['ch-s1', 'ch-s8', 'ch-fail', 'ch-ok', 'ch-compare']);
  });

  it('scales to a round top over the largest value, and words its axes as told', () => {
    draw({ axis: (v) => `${count(v)} calls`, tick: (b) => b.slice(4) });
    expect(texts('g > text')).toEqual(['0 calls', '400 calls', '800 calls', '1,200 calls']);
    // Seven buckets, five labels at most: every second one, the last one too.
    expect(texts('text.ch-x')).toEqual(['18', '20', '22', '24']);
  });

  it('words the y labels as one axis: a caller that words one value with axisText gets one unit and one precision down the axis', () => {
    const ms: LineSeries[] = [{ key: 'p95', label: 'p95', points: [4200, 4100, 4500, 4300, 3900, 3400, 4400] }];
    const { unmount } = draw({ series: ms, format: duration, axis: (v) => axisText(v, 'ms') });
    expect(texts('g > text')).toEqual(['0\u00a0s', '2.0\u00a0s', '4.0\u00a0s', '6.0\u00a0s']);
    unmount();
    const rate: LineSeries[] = [{ key: 'errors', label: 'errors', points: [0.02, 0.11, 0.05, 0.03, 0.14, 0.04, 0.02] }];
    draw({ series: rate, format: percent, axis: (v) => axisText(v, 'ratio') });
    expect(texts('g > text')).toEqual(['0%', '5%', '10%', '15%']);
  });

  it('writes the axis with format and the buckets as they are when not told otherwise', () => {
    draw();
    expect(texts('g > text')).toEqual(['0', '400', '800', '1,200']);
    expect(texts('text.ch-x')).toEqual(['Nov 18', 'Nov 20', 'Nov 22', 'Nov 24']);
  });

  it('breaks a line where a value is missing, and draws a value alone as a dot 3px in radius', () => {
    draw({ series: [{ key: 'p95', label: 'p95', points: [5, 6, null, 7, null, 8, 9] }, { key: 'p50', label: 'p50', points: [1, null, null, null, null, null, 2] }] });
    expect(line('p95').getAttribute('d')).toMatch(/^M[\d.,]+L[\d.,]+M[\d.,]+M[\d.,]+L[\d.,]+$/);
    const dots = [...plot().querySelectorAll('circle')];
    expect(dots.map((c) => [c.getAttribute('data-dot'), c.getAttribute('class'), c.getAttribute('r')])).toEqual([['p95', 'ch-dot ch-s1', '3'], ['p50', 'ch-dot ch-s2', '3'], ['p50', 'ch-dot ch-s2', '3']]);
    // The dot is where the line's own point is: the lone 7, the fourth of seven buckets, is the path's third move.
    const moves = line('p95').getAttribute('d')!.split(/[ML]/).filter(Boolean);
    expect(`${Number(dots[0].getAttribute('cx')).toFixed(1)},${Number(dots[0].getAttribute('cy')).toFixed(1)}`).toBe(moves[2]);
    expect(dots.slice(1).map((c) => Number(c.getAttribute('cx')))).toEqual([44, 714]);
  });

  it('draws no dot for a value the dashed step into an open bucket joins, and one for an open bucket alone', () => {
    const { rerender } = draw({ open: true, series: [{ key: 'p95', label: 'p95', points: [5, 6, 7, 8, null, 8, 9] }] });
    expect(plot().querySelectorAll('circle')).toHaveLength(0);
    rerender(<LineChart series={[{ key: 'p95', label: 'p95', points: [5, 6, 7, 8, 8, null, 9] }]} buckets={DAYS} format={count} label="Calls per day" open selected="p50" />);
    expect([...plot().querySelectorAll('circle')].map((c) => c.getAttribute('cx'))).toEqual(['714']);
  });

  it('draws no dot for a value alone in the gray rest of a rate: a line of the rest has no name to go with a stray dot, and the tooltip still reads it', () => {
    place();
    const alone = (i: number): LineSeries => ({ key: `new${i}`, label: `new${i}`, points: [null, null, null, null, null, null, i] });
    const named: LineSeries[] = [{ key: 'a', label: 'a', points: [5, 6, 5, 6, 5, 6, 5] }, { key: 'gap', label: 'gap', points: [null, 3, null, null, null, null, null] }];
    const { container } = render(<ChartRest.Provider value={() => ({ sums: false, top: 2 })}><LineChart series={[...named, alone(1), alone(2)]} buckets={DAYS} format={count} label="Calls per day" /></ChartRest.Provider>);
    // The named series' lone value is a point in its color; the two of the rest draw none.
    expect([...plot().querySelectorAll('circle')].map((c) => [c.getAttribute('data-dot'), c.getAttribute('class')])).toEqual([['gap', 'ch-dot ch-s2']]);
    fireEvent.pointerMove(hit(), { clientX: 600 });
    expect([...container.querySelectorAll('.ch-tip.on .r')].map((r) => r.textContent)).toEqual(['a5', 'new22', 'new11']);
    cleanup();
    // A rest that adds up is one series with a name in the legend: its lone value keeps its dot.
    render(<ChartRest.Provider value={() => ({ sums: true, names: ['x', 'y'], places: [] })}><LineChart series={[named[0], { key: '_other', label: 'Others', tone: 'other', points: [null, null, null, null, null, null, 2] }]} buckets={DAYS} format={count} label="Calls per day" /></ChartRest.Provider>);
    expect([...plot().querySelectorAll('circle')].map((c) => c.getAttribute('class'))).toEqual(['ch-dot ch-other']);
  });

  it('fades a dot with its line', () => {
    draw({ selected: 'support.reply', series: [...SERIES, { key: 'gap', label: 'gap', points: [null, 3, null, null, null, null, null] }] });
    expect(plot().querySelector('circle')!.getAttribute('class')).toBe('ch-dot ch-s4 ch-faded');
  });

  it('draws the threshold as a labeled line, and the axis reaches it', () => {
    draw({ threshold: { value: 2000, label: 'Threshold 2,000' } });
    const thr = screen.getByLabelText('Threshold 2,000');
    expect(thr.tagName.toLowerCase()).toBe('line');
    expect(thr.getAttribute('y1')).toBe(thr.getAttribute('y2'));
    expect(thr.nextElementSibling!.textContent).toBe('Threshold 2,000');
    // 2,000 is reached in three steps of 1,000: the steps are 1, 2, 2.5, 4 or 5 times a power of ten.
    expect(texts('g:not(.ch-thr) > text')).toEqual(['0', '1,000', '2,000', '3,000']);
  });

  it('names a threshold in the legend instead of over its line when asked, with a dashed swatch of the line\'s color', async () => {
    const { rerender } = draw({ threshold: { value: 2000, label: 'Threshold 2,000', legend: true } });
    // The line keeps its name for a screen reader and has no words on the plot.
    const thr = screen.getByLabelText('Threshold 2,000');
    expect(thr.tagName.toLowerCase()).toBe('line');
    expect(plot().querySelector('.ch-thr text')).toBeNull();
    const entry = [...screen.getByRole('list', { name: 'Legend' }).querySelectorAll('li')].at(-1)!;
    expect(entry.textContent).toBe('Threshold 2,000');
    expect(entry.querySelector('i')!.className).toBe('ch-thr-k');
    rerender(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" threshold={{ value: 2000, label: 'Warn at 2,000', tone: 'warn', legend: true }} />);
    expect([...screen.getByRole('list', { name: 'Legend' }).querySelectorAll('li')].at(-1)!.querySelector('i')!.className).toBe('ch-thr-k warn');
    // Without it the label stays over the line and the legend has no entry for it.
    rerender(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" threshold={{ value: 2000, label: 'Threshold 2,000' }} />);
    expect(screen.getByRole('list', { name: 'Legend' }).textContent).not.toContain('Threshold');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../../styles/charts.css`, 'utf8');
    expect(css).toContain('.ch-legend i.ch-thr-k{width:14px;height:2px;margin-top:8px;border-radius:0;background:repeating-linear-gradient(90deg,var(--series-fail) 0 5px,transparent 5px 9px)}');
    expect(css).toContain('.ch-legend i.ch-thr-k.warn{background:repeating-linear-gradient(90deg,var(--amber-dot) 0 5px,transparent 5px 9px)}');
  });

  it('writes the threshold label over the right end of its line, where the line ends', () => {
    draw({ threshold: { value: 2000, label: 'Threshold 2,000' } });
    const thr = screen.getByLabelText('Threshold 2,000');
    const name = thr.nextElementSibling!;
    // The plot runs from 44 to 714: the label ends where the line does, and sits over it.
    expect([thr.getAttribute('x1'), thr.getAttribute('x2')]).toEqual(['44', '714']);
    expect([name.getAttribute('x'), name.getAttribute('text-anchor')]).toEqual(['714', 'end']);
    expect(Number(name.getAttribute('y'))).toBeCloseTo(Number(thr.getAttribute('y1')) - 4, 1);
  });

  it('keeps the threshold label over its line and clear of a band label at the same height: the band says its name inside its edge', () => {
    // The band's top and the threshold are one value, so both labels would sit at the right end of one line.
    draw({ series: [SERIES[2]], band: { from: 200, to: 600, label: 'Baseline' }, threshold: { value: 600, label: 'Threshold 600' } });
    const thr = screen.getByLabelText('Threshold 600');
    const name = thr.nextElementSibling!;
    const band = plot().querySelector('text.ch-band-t')!;
    expect(Number(name.getAttribute('y'))).toBeCloseTo(Number(thr.getAttribute('y1')) - 4, 1);
    expect(Number(band.getAttribute('y'))).toBeCloseTo(Number(thr.getAttribute('y1')) + 13, 1);
    // Apart, each keeps its place over its own line.
    draw({ label: 'Apart', series: [SERIES[2]], band: { from: 200, to: 600, label: 'Baseline' }, threshold: { value: 1100, label: 'Threshold 1,100' } });
    const far = screen.getByLabelText('Threshold 1,100');
    expect(Number(far.nextElementSibling!.getAttribute('y'))).toBeCloseTo(Number(far.getAttribute('y1')) - 4, 1);
    const apart = screen.getByRole('img', { name: 'Apart' });
    expect(Number(apart.querySelector('text.ch-band-t')!.getAttribute('y'))).toBeCloseTo(Number(apart.querySelector('rect.ch-band')!.getAttribute('y')) - 5, 1);
  });

  it('keeps a band label off the threshold line that is its top edge, also when the threshold label has risen over a series', () => {
    // Spend that climbs through its limit near the end: the right end of the line is crossed, over it and under it.
    draw({ series: [{ key: 'spent', label: 'Spent', points: [0, 0, 0, 100, 200, 350, 700] }], band: { from: 250, to: 500, label: 'Alerts at 50% and 80%' }, threshold: { value: 500, label: 'Limit 500' } });
    const thr = screen.getByLabelText('Limit 500');
    expect(Number(thr.nextElementSibling!.getAttribute('y'))).toBeLessThan(Number(thr.getAttribute('y1')) - 4);
    const band = plot().querySelector('text.ch-band-t')!;
    expect(Number(band.getAttribute('y'))).toBeCloseTo(Number(thr.getAttribute('y1')) + 13, 1);
    // Inside its edge the series would cross it at the right end, so it starts at the left end, where none does.
    expect([band.getAttribute('x'), band.getAttribute('text-anchor')]).toEqual(['48', 'start']);
    // Crossed at both ends, it stays at the right.
    draw({ label: 'Both', series: [{ key: 'flat', label: 'Flat', points: [470, 470, 470, 470, 470, 470, 700] }], band: { from: 250, to: 500, label: 'Baseline' }, threshold: { value: 500, label: 'Limit 500' } });
    const both = screen.getByRole('img', { name: 'Both' }).querySelector('text.ch-band-t')!;
    expect([both.getAttribute('x'), both.getAttribute('text-anchor')]).toEqual(['710', 'end']);
  });

  it('lifts the threshold label over a series that crosses its line at the end', () => {
    draw({ series: [{ key: 'rate', label: 'rate', points: [0, 0, 0, 0, 0, 0, 700] }], threshold: { value: 450, label: 'Threshold 450' } });
    const thr = screen.getByLabelText('Threshold 450');
    const name = thr.nextElementSibling!;
    // It still ends where the line does, and its baseline is over the series' last point.
    const end = Number(line('rate').getAttribute('d')!.split(',').at(-1));
    expect(name.getAttribute('x')).toBe(thr.getAttribute('x2'));
    expect(Number(name.getAttribute('y'))).toBeLessThanOrEqual(end - 4);
    expect(Number(name.getAttribute('y'))).toBeGreaterThan(end - 7);
  });

  it('draws the threshold in the tone its caller passes, and red when it passes none', () => {
    draw({ threshold: { value: 2000, label: 'Limit 2,000', tone: 'warn' } });
    const warn = screen.getByLabelText('Limit 2,000');
    expect(warn.getAttribute('style')).toContain('var(--amber-dot)');
    expect(warn.nextElementSibling!.getAttribute('style')).toContain('var(--amber)');
    cleanup();
    draw({ threshold: { value: 2000, label: 'Limit 2,000' } });
    expect(screen.getByLabelText('Limit 2,000').getAttribute('style')).toBeNull();
    cleanup();
    draw({ threshold: { value: 2000, label: 'Limit 2,000', tone: 'fail' } });
    expect(screen.getByLabelText('Limit 2,000').getAttribute('style')).toBeNull();
  });

  it('never writes a y label twice: a gridline whose label repeats one under it has none', () => {
    // An error rate up to 0.12%: the gridlines are 0, 0.04%, 0.08% and 0.12%, and a caller's own rounding to one
    // decimal words the last two alike.
    draw({ series: [{ key: 'rate', label: 'Error rate', points: [0.0004, 0.001, 0.0007, 0.0011, 0.0009, 0.001, 0.0006] }], axis: percent });
    expect([0.0008, 0.0012].map(percent)).toEqual(['0.1%', '0.1%']);
    expect(texts('g > text')).toEqual(['0%', '0.0%', '0.1%']);
    // Every gridline is still drawn.
    expect(plot().querySelectorAll('line.ch-grid')).toHaveLength(4);
  });

  it('lists in the legend only the series with a line to see: the ones flat at zero or with no value fold into "+N more"', () => {
    const flat = (key: string): LineSeries => ({ key, label: key, points: [0, 0, 0, 0, 0, 0, 0] });
    const none: LineSeries = { key: 'tools.gap', label: 'tools.gap', points: [null, null, null, null, null, null, null] };
    const { unmount } = draw({ series: [SERIES[0], flat('tools.route'), SERIES[1], flat('tools.extract'), none] });
    const items = () => within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('listitem');
    expect(items().map((li) => li.textContent)).toEqual(['support.reply', 'support.classify', '+3 more']);
    // The fold names what it holds, and has no swatch: it is no series.
    expect(items()[2].getAttribute('title')).toBe('tools.route, tools.extract, tools.gap');
    expect(items()[2].className).toBe('ch-fold');
    expect(items()[2].querySelector('i')).toBeNull();
    // A series keeps the color of its place, whatever is folded before it.
    expect(items().slice(0, 2).map((li) => li.querySelector('i')!.className)).toEqual(['ch-s1', 'ch-s3']);
    // The folded ones are still drawn and still in the table of the values.
    expect(line('tools.route')).toBeTruthy();
    expect([...plot().closest('.ch')!.querySelectorAll('thead th')].map((th) => th.textContent)).toEqual(['Time', 'support.reply', 'tools.route', 'support.classify', 'tools.extract', 'tools.gap']);
    unmount();
    // The selected series, one that says its value, and a comparison are named however flat they are.
    draw({ selected: 'tools.route', series: [SERIES[0], flat('tools.route'), { ...flat('tools.extract'), value: '0' }, { ...flat('before'), tone: 'compare' }, flat('tools.detect')] });
    expect(items().map((li) => li.textContent)).toEqual(['support.reply', 'tools.route', 'tools.extract, 0', 'before', '+1 more']);
    cleanup();
    // With nothing over zero there is no line to tell apart, and the legend is all that names the chart.
    draw({ series: [flat('tools.route'), flat('tools.extract')] });
    expect(items().map((li) => li.textContent)).toEqual(['tools.route', 'tools.extract']);
  });

  it('counts the rest of a chart whose maker says what is in it, and leaves the legend of any other as it is', () => {
    const flat: LineSeries = { key: 'tools.route', label: 'tools.route', points: [0, 0, 0, 0, 0, 0, 0] };
    const rest = (label: string) => (label === 'Calls per day' ? { sums: true as const, names: ['tools.route', 'docs.answer', 'shop.search'], places: ['support.reply', 'tools.route', 'support.classify'] } : undefined);
    const { rerender } = render(<ChartRest.Provider value={rest}><LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" /></ChartRest.Provider>);
    const items = () => within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('listitem');
    expect(items().map((li) => li.textContent)).toEqual(['support.reply', 'support.classify', '3 others']);
    expect(items()[2].getAttribute('title')).toBe('tools.route, docs.answer, shop.search');
    // One name may be cut to keep the legend on one row: it is whole in its title.
    expect(items()[0].getAttribute('title')).toBe('support.reply');
    expect(items().map((li) => li.querySelector('i')!.className)).toEqual(['ch-s1', 'ch-s3', 'ch-other']);
    expect([...plot().closest('.ch')!.querySelectorAll('thead th')].map((th) => th.textContent)).toEqual(['Time', 'support.reply', 'support.classify', '3 others']);
    // A chart nobody spoke for keeps "Others" and "+N more".
    rerender(<ChartRest.Provider value={() => undefined}><LineChart series={[...SERIES, flat]} buckets={DAYS} format={count} label="Calls per day" /></ChartRest.Provider>);
    expect(items().map((li) => li.textContent)).toEqual(['support.reply', 'support.classify', 'Others', '+1 more']);
  });

  it('keeps a legend with a rest on one row where its plot is wide, the last name giving way first, and wraps it in a narrow one', () => {
    const rest = () => ({ sums: true as const, names: ['docs.answer', 'shop.search'], places: [] });
    const chart = <ChartRest.Provider value={rest}><LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" /></ChartRest.Provider>;
    const legend = () => screen.getByRole('list', { name: 'Legend' });
    sized(462);
    render(chart);
    expect(legend().style.flexWrap).toBe('nowrap');
    // The row ends where the plot does: it keeps the card's padding at its right.
    expect(legend().style.marginRight).toBe('');
    const [first, second, others] = [...legend().children] as HTMLElement[];
    expect([first.style.flexShrink, second.style.flexShrink, others.style.flex]).toEqual(['', '999', '0 0 auto']);
    expect(second.querySelector('span')!.style.textOverflow).toBe('ellipsis');
    cleanup();
    sized(326);
    render(chart);
    expect(legend().style.flexWrap).toBe('');
    cleanup();
    // A chart with no rest to count wraps as it did.
    sized(462);
    draw();
    expect(legend().style.flexWrap).toBe('');
  });

  it('draws the rest of a rate under the named lines, a thin gray line each, with one name in the legend and their own in the tooltip', () => {
    place();
    const many = Array.from({ length: 16 }, (_, i): LineSeries => ({ key: `op${i}`, label: `op${i}`, points: DAYS.map(() => i + 1), href: () => `#/calls?op=${i}` }));
    const { container } = render(<ChartRest.Provider value={() => ({ sums: false, top: 4 })}><LineChart series={many} buckets={DAYS} format={count} label="Calls per day" /></ChartRest.Provider>);
    const items = within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('listitem');
    expect(items.map((li) => li.textContent)).toEqual(['op0', 'op1', 'op2', 'op3', '12 others']);
    expect(items[4].getAttribute('title')).toBe(many.slice(4).map((s) => s.label).join(', '));
    const paths = [...plot().querySelectorAll('path[data-series]')];
    expect(paths.map((p) => p.getAttribute('class'))).toEqual([...Array<string>(12).fill('ch-line ch-other'), 'ch-line ch-s1', 'ch-line ch-s2', 'ch-line ch-s3', 'ch-line ch-s4']);
    fireEvent.pointerMove(hit(), { clientX: 300 });
    const rows = [...container.querySelectorAll('.ch-tip.on .r')];
    // The named ones first, then the largest of the rest: the tooltip is no longer than any other.
    expect(rows.map((r) => r.textContent)).toEqual(['op34', 'op23', 'op12', 'op01', 'op1516', 'op1415', 'op1314', 'op1213', 'op1112', 'op1011', 'op910']);
    expect(rows[4].getAttribute('href')).toBe('#/calls?op=15');
    expect(container.querySelector('.ch-tip.on .ch-more')!.textContent).toBe('5 more');
  });

  it('names the bucket that is still open by its length: in the reading, and in the legend of a chart told by its stroke', () => {
    const days = ['2026-11-22T00:00:00Z', '2026-11-23T00:00:00Z', '2026-11-24T00:00:00Z'];
    const hours = ['2026-11-24T08:00:00Z', '2026-11-24T09:00:00Z', '2026-11-24T10:00:00Z'];
    const weeks = ['2026-11-09T00:00:00Z', '2026-11-16T00:00:00Z', '2026-11-23T00:00:00Z'];
    const one: LineSeries[] = [{ key: 'calls', label: 'Last 3 days', points: [3, 4, 1] }];
    const read = (buckets: string[], p: Partial<Parameters<typeof LineChart>[0]> = {}) => {
      cleanup();
      const { container } = draw({ series: one, buckets, open: true, tick: (b) => b.slice(5, 10), ...p });
      fireEvent.keyDown(plot(), { key: 'End' });
      return container.querySelector('.ch-tip.on .d')!.textContent;
    };
    const items = () => within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent);
    expect(read(days)).toBe('Today so far, 11-24');
    expect(items()).toEqual(['Last 3 days', 'Today so far']);
    // The hidden table names the row by its date, as the others.
    expect([...document.querySelectorAll('tbody th')].at(-1)!.textContent).toBe('11-24, so far');
    // An hour is read by its own time.
    expect(read(hours, { tick: (b) => b.slice(11, 16) })).toBe('10:00, so far');
    expect(items()).toEqual(['Last 3 days', 'This hour so far']);
    expect(read(weeks)).toBe('This week so far, 11-23');
    // The key is of the dashed step: none without one. A chart of several colors has it too (below).
    expect(read(days, { open: false })).toBe('11-24');
    expect(items()).toEqual(['Last 3 days']);
    read(days, { series: [{ key: 'calls', label: 'Last 3 days', points: [3, 4, null] }] });
    expect(items()).toEqual(['Last 3 days']);
    read(days, { series: [one[0], { key: 'b', label: 'b', points: [1, 1, 1] }] });
    expect(items()).toEqual(['Last 3 days', 'b', 'Today so far']);
    // Buckets that are no times say nothing of their length: the bucket keeps its own name.
    expect(read(['one', 'two', 'three'], { tick: undefined })).toBe('three, so far');
  });

  it('explains the dashed step in a legend of colors as in one of strokes: a dashed swatch in no series\' color, and no name cut to make room for it', () => {
    const days = ['2026-11-22T00:00:00Z', '2026-11-23T00:00:00Z', '2026-11-24T00:00:00Z'];
    const three: LineSeries[] = ['fake-a', 'fake-b', 'fake-c'].map((key, i) => ({ key, label: key, points: [3 + i, 4 + i, 1 + i] }));
    const legend = () => screen.getByRole('list', { name: 'Legend' });
    const words = (list: HTMLElement) => within(list).getAllByRole('listitem').map((li) => li.textContent);
    const { unmount } = draw({ series: three, buckets: days, open: true });
    expect(words(legend())).toEqual(['fake-a', 'fake-b', 'fake-c', 'Today so far']);
    // The swatch is dashed and belongs to no series: every line's last step is dashed.
    const key = within(legend()).getAllByRole('listitem').at(-1)!.querySelector('i')!;
    expect(key.className).toBe('ch-any ch-ln');
    expect(key.style.background).toContain('repeating-linear-gradient');
    unmount();
    // No series steps into the open bucket: nothing is dashed, and nothing explained.
    draw({ series: three.map((s) => ({ ...s, points: [s.points[0], s.points[1], null] })), buckets: days, open: true });
    expect(words(legend())).toEqual(['fake-a', 'fake-b', 'fake-c']);
    cleanup();
    // A legend with a rest is one row of names where it has only names. With the key it wraps as a narrow one
    // does: one list, the key after the rest, and no name cut to make room for it.
    sized(462);
    render(<ChartRest.Provider value={() => ({ sums: false, top: 2 })}><LineChart series={three} buckets={days} format={count} label="Calls per day" open /></ChartRest.Provider>);
    expect(words(legend())).toEqual(['fake-a', 'fake-b', '1 other', 'Today so far']);
    expect(legend().style.flexWrap).toBe('');
    expect([...legend().children].map((li) => (li as HTMLElement).style.flexShrink)).toEqual(['', '', '', '']);
    cleanup();
    // The same chart with nothing to explain is the one row.
    sized(462);
    render(<ChartRest.Provider value={() => ({ sums: false, top: 2 })}><LineChart series={three} buckets={days} format={count} label="Calls per day" /></ChartRest.Provider>);
    expect(words(legend())).toEqual(['fake-a', 'fake-b', '1 other']);
    expect(legend().style.flexWrap).toBe('nowrap');
  });

  it('dashes the way into a bucket that is still open', () => {
    draw({ open: true });
    expect(segments(line('support.reply'))).toBe('MLLLLL');
    const tails = [...plot().querySelectorAll('path[data-open]')];
    expect(tails.map((t) => t.getAttribute('data-open'))).toEqual(['support.reply', 'support.classify', '_other']);
    expect(tails.map(segments)).toEqual(['ML', 'ML', 'ML']);
    expect(tails[0].getAttribute('class')).toBe('ch-line ch-s1 ch-open');
  });

  it('shows one tooltip for every series at the bucket under the pointer, largest first', () => {
    place();
    const { container } = draw({ open: true, when: (b) => `${b}, 2026`, series: [...SERIES, { key: 'gap', label: 'gap', points: [null, null, null, null, null, null, null] }] });
    expect(container.querySelector('.ch-tip.on')).toBeNull();
    fireEvent.pointerMove(hit(), { clientX: 300 });
    const tip = container.querySelector('.ch-tip.on')!;
    expect(tip.querySelector('.d')!.textContent).toBe('Nov 21, 2026');
    expect([...tip.querySelectorAll('.r')].map((r) => r.textContent)).toEqual(['support.reply1,000', 'support.classify320', 'Others20']);
    expect(plot().querySelector('line.ch-hair')).toBeTruthy();
    fireEvent.pointerMove(hit(), { clientX: 600 });
    expect(container.querySelector('.ch-tip.on .d')!.textContent).toBe('Nov 24, 2026, so far');
    fireEvent.pointerLeave(hit(), { pointerType: 'mouse' });
    expect(container.querySelector('.ch-tip.on')).toBeNull();
  });

  it('draws the selected line last and thicker, and fades the others', () => {
    draw({ selected: 'support.reply' });
    const lines = [...plot().querySelectorAll('path[data-series]')];
    expect(lines[lines.length - 1]).toBe(line('support.reply'));
    expect(line('support.reply').classList.contains('ch-selected')).toBe(true);
    expect(line('support.classify').classList.contains('ch-faded')).toBe(true);
    expect(within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.className)).toEqual(['', 'ch-faded', 'ch-faded']);
  });

  it('ignores a selected key it does not draw', () => {
    draw({ selected: 'nothing' });
    expect(plot().querySelector('.ch-selected, .ch-faded')).toBeNull();
  });

  it('reports a clicked point: the line nearest the pointer, or the selected one', () => {
    place();
    const onPoint = vi.fn();
    const { rerender } = draw({ onPoint });
    expect(hit().classList.contains('ch-click')).toBe(true);
    // Low in the plot at Nov 21: Others (20) is nearer than support.classify (320).
    fireEvent.click(hit(), { clientX: 300, clientY: 205 });
    expect(onPoint).toHaveBeenLastCalledWith('_other', 'Nov 21');
    rerender(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" onPoint={onPoint} selected="support.classify" />);
    fireEvent.click(hit(), { clientX: 0, clientY: 205 });
    expect(onPoint).toHaveBeenLastCalledWith('support.classify', 'Nov 18');
  });

  it('does not report a line that has a gap at the clicked bucket', () => {
    place();
    const onPoint = vi.fn();
    const gaps: LineSeries[] = [
      { key: 'p95', label: 'p95', points: [900, null, 800, 1000, 700, 951, 400] },
      { key: 'p50', label: 'p50', points: [null, null, 290, 320, 280, 330, 100] },
    ];
    draw({ onPoint, series: gaps });
    // At Nov 18 only p95 has a point, though the pointer is at the bottom of the plot.
    fireEvent.click(hit(), { clientX: 0, clientY: 205 });
    expect(onPoint).toHaveBeenLastCalledWith('p95', 'Nov 18');
    // At Nov 19 neither has one.
    fireEvent.click(hit(), { clientX: 100, clientY: 205 });
    expect(onPoint).toHaveBeenCalledTimes(1);
  });

  it('pins the reading under the plot on a touch screen: a first tap shows the bucket, a second tap there clicks it', () => {
    place();
    const onPoint = vi.fn();
    const { container } = draw({ onPoint });
    const tap = (clientX: number) => {
      fireEvent.pointerDown(hit(), { clientX, pointerType: 'touch' });
      fireEvent.click(hit(), { clientX, clientY: 205 });
    };
    tap(300);
    // No tooltip floats over the line a finger just touched: the reading is its own block after the plot.
    expect(container.querySelector('.ch-tip.on')).toBeNull();
    const pin = container.querySelector('.ch-pin')!;
    expect(pin.querySelector('.d')!.textContent).toBe('Nov 21');
    expect([...pin.querySelectorAll('.r')].map((r) => r.textContent)).toEqual(['support.reply1,000', 'support.classify320', 'Others20']);
    expect(container.querySelector('.ch-plot')!.compareDocumentPosition(pin) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(pin.compareDocumentPosition(screen.getByRole('list', { name: 'Legend' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(plot().querySelector('line.ch-hair')).toBeTruthy();
    expect(onPoint).not.toHaveBeenCalled();
    tap(600);
    expect(container.querySelector('.ch-pin .d')!.textContent).toBe('Nov 24');
    expect(onPoint).not.toHaveBeenCalled();
    tap(600);
    expect(onPoint).toHaveBeenCalledExactlyOnceWith('_other', 'Nov 24');
    // A finger that leaves does not hide what the tap showed.
    fireEvent.pointerLeave(hit(), { pointerType: 'touch' });
    expect(container.querySelector('.ch-pin')).toBeTruthy();
    // A mouse over the same plot takes the reading back into the tooltip.
    fireEvent.pointerMove(hit(), { clientX: 300, pointerType: 'mouse' });
    expect(container.querySelector('.ch-pin')).toBeNull();
    expect(container.querySelector('.ch-tip.on .d')!.textContent).toBe('Nov 21');
  });

  it('clears a pinned reading when another chart is touched, or anything else is tapped', () => {
    place();
    render(
      <>
        <LineChart series={SERIES} buckets={DAYS} format={count} label="First" />
        <LineChart series={SERIES} buckets={DAYS} format={count} label="Second" />
        <button type="button">Elsewhere</button>
      </>,
    );
    const [first, second] = ['First', 'Second'].map((name) => screen.getByRole('img', { name }).closest('.ch')!);
    const tap = (chart: Element) => {
      fireEvent.pointerDown(chart.querySelector('rect.ch-hit')!, { clientX: 300, pointerType: 'touch' });
      fireEvent.click(chart.querySelector('rect.ch-hit')!, { clientX: 300 });
    };
    tap(first);
    expect(first.querySelector('.ch-pin')).toBeTruthy();
    tap(second);
    expect(first.querySelector('.ch-pin')).toBeNull();
    expect(first.querySelector('line.ch-hair')).toBeNull();
    expect(second.querySelector('.ch-pin')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Elsewhere' }));
    expect(second.querySelector('.ch-pin')).toBeNull();
  });

  it('is as wide as its box: under 520px it is 190 high, with the x labels that fit', () => {
    sized(358);
    const { rerender } = draw();
    expect(plot().getAttribute('width')).toBe('358');
    expect(plot().getAttribute('height')).toBe('190');
    // 308px of plot holds four labels of six characters, as a card on a phone shows.
    expect(texts('text.ch-x')).toEqual(['Nov 18', 'Nov 20', 'Nov 22', 'Nov 24']);
    rerender(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" tick={(b) => `${b}, 2026`} />);
    expect(texts('text.ch-x')).toEqual(['Nov 18, 2026', 'Nov 21, 2026', 'Nov 24, 2026']);
    rerender(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" height={168} />);
    expect(plot().getAttribute('height')).toBe('168');
  });

  it('keeps the tooltip inside the plot and off the hairline: right of it, left of it, or at the right edge when neither fits', () => {
    place();
    // Where the tooltip starts, or ends when it is drawn back from that point, and the most it may be wide.
    const at = (c: HTMLElement) => {
      const { left, right, maxWidth } = (c.querySelector('.ch-tip.on') as HTMLElement).style;
      // Drawn back from a point, it is placed from the plot's right edge, so its width is its lines' own.
      return right ? ['ends', `${Number(plot().getAttribute('width')) - parseFloat(right)}px`, maxWidth] : ['starts', left, maxWidth];
    };
    // 720 wide, the plot from 44 to 714: Nov 18 is at 44, Nov 24 at 714.
    const wide = draw();
    fireEvent.pointerMove(hit(), { clientX: 0 });
    expect(at(wide.container)).toEqual(['starts', '60px', '280px']);
    // Nov 22 is at 490.7: the room to its right is under 280px, so a long name is cut there.
    fireEvent.pointerMove(hit(), { clientX: 400 });
    expect(at(wide.container)[0]).toBe('starts');
    expect(parseFloat(at(wide.container)[2])).toBeCloseTo(720 - 490.67 - 16, 1);
    fireEvent.pointerMove(hit(), { clientX: 600 });
    expect(at(wide.container)).toEqual(['ends', '698px', '280px']);
    wide.unmount();
    // 310 wide, as in a card on a phone: Nov 21 is at 174, with no room for 196px on either side.
    sized(310);
    const phone = draw();
    fireEvent.pointerMove(hit(), { clientX: 300 });
    expect(at(phone.container)).toEqual(['ends', '310px', '280px']);
  });

  it('takes the height its chart card has left, never less than it was told, and only its own height outside a card', () => {
    vi.stubGlobal('ResizeObserver', class {
      constructor(private cb: ResizeObserverCallback) {}
      observe() {
        this.cb([{ contentRect: { width: 480, height: 214 } } as ResizeObserverEntry], this as unknown as ResizeObserver);
      }
      unobserve() {}
      disconnect() {}
    });
    const chart = (height: number) => <LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" height={height} />;
    const { rerender, container } = render(<ChartCard title="Calls">{chart(186)}</ChartCard>);
    expect(plot().getAttribute('height')).toBe('214');
    // The box is as high as the chart asks at least; the plot is drawn over it.
    expect((container.querySelector('.ch-plot') as HTMLElement).style.minHeight).toBe('186px');
    rerender(<ChartCard title="Calls">{chart(240)}</ChartCard>);
    expect(plot().getAttribute('height')).toBe('240');
    rerender(chart(186));
    expect(plot().getAttribute('height')).toBe('186');
    expect((container.querySelector('.ch-plot') as HTMLElement).style.minHeight).toBe('');
  });

  it('is as high as told, 236 otherwise, and leaves the legend out when told', () => {
    const { rerender } = draw();
    expect(plot().getAttribute('height')).toBe('236');
    rerender(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" height={168} legend={false} />);
    expect(plot().getAttribute('height')).toBe('168');
    expect(screen.queryByRole('list', { name: 'Legend' })).toBeNull();
  });

  it('links the tooltip to what is behind it: the bucket on the first line, and each series that has an address', () => {
    place();
    const linked: LineSeries[] = [
      { ...SERIES[0], href: (p) => `#/calls?q=operation:${p.key}&day=${p.bucket}&v=${p.value}` },
      { ...SERIES[1], href: () => undefined },
      SERIES[2],
    ];
    const { container } = draw({ series: linked, tooltipHref: (p) => `#/calls?day=${p.bucket}&i=${p.index}`, tooltipLabel: (p) => `View ${count(1000 + p.index)} calls` });
    fireEvent.pointerMove(hit(), { clientX: 300 });
    const tip = container.querySelector('.ch-tip.on')!;
    // The day and the way to its calls share the first line.
    expect(tip.firstElementChild!.className).toBe('d');
    const all = tip.querySelector('a.ch-tip-a')!;
    expect(tip.children[1]).toBe(all);
    expect(all.textContent).toBe('View 1,003 calls');
    expect(all.getAttribute('href')).toBe('#/calls?day=Nov 21&i=3');
    const rows = [...tip.querySelectorAll('.r')];
    expect(rows.map((r) => [r.tagName, r.getAttribute('href'), r.textContent])).toEqual([
      ['A', '#/calls?q=operation:support.reply&day=Nov 21&v=1000', 'support.reply1,000'],
      ['DIV', null, 'support.classify320'],
      ['DIV', null, 'Others20'],
    ]);
    // A tooltip with a link takes the pointer and is read out; one without is only looked at.
    expect(tip.classList.contains('act')).toBe(true);
    expect(tip.hasAttribute('aria-hidden')).toBe(false);
  });

  it('says on a series\' links what the list behind them holds: in the legend and in the reading', () => {
    place();
    const title = 'Opens the calls with a failed attempt';
    const { container } = draw({ series: [{ ...SERIES[0], link: '#/calls', linkTitle: title, href: () => '#/calls' }, { ...SERIES[1], link: '#/calls', href: () => '#/calls' }] });
    fireEvent.pointerMove(hit(), { clientX: 300 });
    expect([...container.querySelectorAll('.ch-tip.on a.r')].map((a) => a.getAttribute('title'))).toEqual([title, null]);
    expect(within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('link').map((a) => a.getAttribute('title'))).toEqual([title, null]);
  });

  it('words the link to a bucket "View calls" when not told, and draws none without an address', () => {
    place();
    const { container, rerender } = draw({ tooltipHref: (p) => (p.index === 3 ? '#/calls' : undefined) });
    fireEvent.pointerMove(hit(), { clientX: 300 });
    expect(container.querySelector('.ch-tip.on a.ch-tip-a')!.textContent).toBe('View calls');
    fireEvent.pointerMove(hit(), { clientX: 0 });
    expect(container.querySelector('.ch-tip.on a')).toBeNull();
    rerender(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" />);
    const plain = container.querySelector('.ch-tip.on')!;
    expect(plain.classList.contains('act')).toBe(false);
    expect(plain.getAttribute('aria-hidden')).toBe('true');
  });

  it('keeps a tooltip with links while the pointer travels to it, and holds the reading still on the way', () => {
    vi.useFakeTimers();
    try {
      place();
      const { container } = draw({ tooltipHref: () => '#/calls' });
      const heading = () => container.querySelector('.ch-tip.on .d')?.textContent;
      fireEvent.pointerMove(hit(), { clientX: 300 });
      expect(heading()).toBe('Nov 21');
      // The tooltip is right of the hairline: a move that way would take it along, so the reading waits.
      fireEvent.pointerMove(hit(), { clientX: 400 });
      expect(heading()).toBe('Nov 21');
      fireEvent.pointerLeave(hit(), { pointerType: 'mouse' });
      expect(heading()).toBe('Nov 21');
      fireEvent.pointerEnter(container.querySelector('.ch-tip.on')!);
      act(() => void vi.advanceTimersByTime(1000));
      expect(heading()).toBe('Nov 21');
      // Off the tooltip and not back on the plot: it goes.
      fireEvent.pointerLeave(container.querySelector('.ch-tip.on')!);
      expect(heading()).toBe('Nov 21');
      act(() => void vi.advanceTimersByTime(200));
      expect(heading()).toBeUndefined();
      // A pointer that stays on the plot gets the bucket it moved to, a moment later; away from the tooltip, at once.
      fireEvent.pointerMove(hit(), { clientX: 300 });
      fireEvent.pointerMove(hit(), { clientX: 400 });
      act(() => void vi.advanceTimersByTime(200));
      expect(heading()).toBe('Nov 22');
      fireEvent.pointerMove(hit(), { clientX: 200 });
      expect(heading()).toBe('Nov 20');
    } finally {
      vi.useRealTimers();
    }
  });

  it('lists every series at the bucket in the tooltip, also past a short plot, and says how many more only past twelve lines', () => {
    place();
    const many = (n: number): LineSeries[] => Array.from({ length: n }, (_, i) => ({ key: `k${i + 1}`, label: `series ${i + 1}`, points: DAYS.map(() => 200 - i * 10) }));
    const lines = (c: HTMLElement) => [...c.querySelectorAll('.ch-tip.on .r')].map((r) => r.textContent);
    // 190 high: the plot ends at 164 and the tooltip starts at 16, with room for five lines. It lists all nine.
    const { container, rerender } = draw({ series: many(9), height: 190 });
    fireEvent.pointerMove(hit(), { clientX: 300 });
    const tip = container.querySelector('.ch-tip.on') as HTMLElement;
    expect(tip.style.top).toBe('16px');
    expect(lines(container)).toEqual(['series 1200', 'series 2190', 'series 3180', 'series 4170', 'series 5160', 'series 6150', 'series 7140', 'series 8130', 'series 9120']);
    expect(tip.querySelector('.ch-more')).toBeNull();
    // Twelve are all listed, and each has its dot on the hairline.
    rerender(<LineChart series={many(12)} buckets={DAYS} format={count} label="Calls per day" height={190} />);
    expect(lines(container)).toHaveLength(12);
    expect(container.querySelector('.ch-tip.on .ch-more')).toBeNull();
    expect(plot().querySelectorAll('circle.ch-mark')).toHaveLength(12);
    // Past twelve the last line says how many are left out: the eleven largest and "4 more".
    rerender(<LineChart series={many(15)} buckets={DAYS} format={count} label="Calls per day" height={190} />);
    expect(lines(container)).toHaveLength(11);
    expect(lines(container)[10]).toBe('series 11100');
    expect(container.querySelector('.ch-tip.on .ch-more')!.textContent).toBe('4 more');
    // The selected series keeps its line.
    rerender(<LineChart series={many(15)} buckets={DAYS} format={count} label="Calls per day" height={190} selected="k14" />);
    expect(lines(container).slice(9)).toEqual(['series 10110', 'series 1470']);
    expect(container.querySelector('.ch-tip.on .ch-more')!.textContent).toBe('4 more');
    // The folded rest keeps its line too, the last one.
    rerender(<LineChart series={[...many(15), { key: '_other', label: 'Others', points: DAYS.map(() => 500), tone: 'other' }]} buckets={DAYS} format={count} label="Calls per day" height={190} selected="k14" />);
    expect(lines(container).slice(8)).toEqual(['series 9120', 'series 1470', 'Others500']);
    expect(container.querySelector('.ch-tip.on .ch-more')!.textContent).toBe('5 more');
  });

  it('keeps a tooltip longer than its plot inside the window: it moves up by what would leave the bottom, never past the top', () => {
    // The plot is at the top of a 768px window; the tooltip is where where says.
    const where = { top: 600, height: 300 };
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
      const [top, height] = this.classList.contains('ch-tip') ? [where.top, where.height] : [0, 236];
      return { left: 0, top, width: 600, height, right: 600, bottom: top + height, x: 0, y: top, toJSON: () => ({}) };
    });
    const { container } = draw();
    const tip = () => container.querySelector('.ch-tip') as HTMLElement;
    expect(tip().style.translate).toBe('');
    // From 600 to 900 it would end 132px under the window, and 8px are kept to the edge.
    fireEvent.pointerMove(hit(), { clientX: 300 });
    expect(tip().style.translate).toBe('0px -140px');
    // One that fits stays where the plot put it.
    where.top = 100;
    fireEvent.pointerMove(hit(), { clientX: 400 });
    expect(tip().style.translate).toBe('');
    // One higher than the window starts at its top: its first lines are the ones to read.
    Object.assign(where, { top: 60, height: 900 });
    fireEvent.pointerMove(hit(), { clientX: 300 });
    expect(tip().style.translate).toBe('0px -52px');
    // One that starts under the window is out of sight with its plot: it is not brought up alone.
    Object.assign(where, { top: 900, height: 300 });
    fireEvent.pointerMove(hit(), { clientX: 400 });
    expect(tip().style.translate).toBe('');
    Object.assign(where, { top: 600, height: 300 });
    fireEvent.pointerMove(hit(), { clientX: 300 });
    expect(tip().style.translate).toBe('0px -140px');
    // A reading that ends takes the move with it.
    fireEvent.pointerLeave(hit(), { pointerType: 'mouse' });
    expect(tip().style.translate).toBe('');
  });

  it('keeps a long tooltip inside the box that scrolls around its chart, as a peek does', () => {
    const where = { top: 300, height: 300 };
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
      const [top, height] = this.classList.contains('ch-tip') ? [where.top, where.height] : this.classList.contains('scrolls') ? [40, 460] : [0, 236];
      return { left: 0, top, width: 600, height, right: 600, bottom: top + height, x: 0, y: top, toJSON: () => ({}) };
    });
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function (this: Element) {
      return this.classList.contains('scrolls') ? 460 : 0;
    });
    const { container } = render(<div className="scrolls" style={{ overflowY: 'auto' }}><LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" /></div>);
    fireEvent.pointerMove(hit(), { clientX: 300 });
    // The box shows 40 to 500: the tooltip, 300 to 600, moves up to end 8px over its bottom.
    expect((container.querySelector('.ch-tip') as HTMLElement).style.translate).toBe('0px -108px');
  });

  it('lists the folded rest last and a comparison after the series it is compared with, whatever their values', () => {
    place();
    const { container } = draw({ series: [
      { key: 'a', label: 'support.reply', points: DAYS.map(() => 10) },
      { key: '_other', label: '10 others', points: DAYS.map(() => 90), tone: 'other' },
      { key: 'before', label: 'Previous 7 days', points: DAYS.map(() => 50), tone: 'compare' },
      { key: 'b', label: 'agents.plan', points: DAYS.map(() => 20) },
    ] });
    fireEvent.pointerMove(hit(), { clientX: 300 });
    expect([...container.querySelectorAll('.ch-tip.on .r')].map((r) => r.textContent)).toEqual(['agents.plan20', 'support.reply10', 'Previous 7 days50', '10 others90']);
  });

  it('marks each listed series on the hairline with a dot in its color', () => {
    place();
    draw({ series: [...SERIES, { key: 'gap', label: 'gap', points: [null, null, null, null, null, null, null] }] });
    expect(plot().querySelector('circle.ch-mark')).toBeNull();
    fireEvent.pointerMove(hit(), { clientX: 300 });
    const marks = [...plot().querySelectorAll('circle.ch-mark')];
    expect(marks.map((m) => m.getAttribute('class'))).toEqual(['ch-mark ch-s1', 'ch-mark ch-s2', 'ch-mark ch-other']);
    expect(new Set(marks.map((m) => m.getAttribute('cx')))).toEqual(new Set([plot().querySelector('line.ch-hair')!.getAttribute('x1')]));
  });

  it('is reached by keyboard: left and right move the reading, Home and End jump, Escape clears it', () => {
    const { container } = draw();
    const heading = () => container.querySelector('.ch-tip.on .d')?.textContent;
    expect(plot().getAttribute('tabindex')).toBe('0');
    plot().focus();
    expect(heading()).toBeUndefined();
    fireEvent.keyDown(plot(), { key: 'ArrowRight' });
    expect(heading()).toBe('Nov 18');
    fireEvent.keyDown(plot(), { key: 'ArrowRight' });
    expect(heading()).toBe('Nov 19');
    fireEvent.keyDown(plot(), { key: 'ArrowLeft' });
    fireEvent.keyDown(plot(), { key: 'ArrowLeft' });
    expect(heading()).toBe('Nov 18');
    fireEvent.keyDown(plot(), { key: 'End' });
    expect(heading()).toBe('Nov 24');
    fireEvent.keyDown(plot(), { key: 'ArrowRight' });
    expect(heading()).toBe('Nov 24');
    fireEvent.keyDown(plot(), { key: 'Home' });
    expect(heading()).toBe('Nov 18');
    // What a screen reader hears of each move.
    expect(container.querySelector('[aria-live="polite"]')!.textContent).toBe('Nov 18: support.reply 900, support.classify 300, Others 40');
    fireEvent.keyDown(plot(), { key: 'Escape' });
    expect(heading()).toBeUndefined();
    expect(container.querySelector('[aria-live="polite"]')!.textContent).toBe('');
    // A pointer reads the plot without taking focus, so a touched plot has no focus ring.
    expect(fireEvent.mouseDown(plot())).toBe(false);
    // From nothing, left starts at the newest bucket.
    fireEvent.keyDown(plot(), { key: 'ArrowLeft' });
    expect(heading()).toBe('Nov 24');
    // Leaving the chart takes the reading along.
    fireEvent.blur(plot());
    expect(heading()).toBeUndefined();
  });

  it('says nothing to a screen reader while a pointer moves, and clicks the point from the keyboard with Enter', () => {
    place();
    const onPoint = vi.fn();
    const { container, rerender } = draw({ onPoint });
    fireEvent.pointerMove(hit(), { clientX: 300 });
    expect(container.querySelector('[aria-live="polite"]')!.textContent).toBe('');
    fireEvent.keyDown(plot(), { key: 'ArrowRight' });
    fireEvent.keyDown(plot(), { key: 'Enter' });
    // The largest series at the bucket, the tooltip's first line; or the selected one.
    expect(onPoint).toHaveBeenLastCalledWith('support.reply', 'Nov 22');
    rerender(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" onPoint={onPoint} selected="_other" />);
    fireEvent.keyDown(plot(), { key: ' ' });
    expect(onPoint).toHaveBeenLastCalledWith('_other', 'Nov 22');
  });

  it('keeps a keyboard reading while focus is on one of its links', () => {
    const { container } = draw({ tooltipHref: () => '#/calls' });
    plot().focus();
    fireEvent.keyDown(plot(), { key: 'ArrowRight' });
    const link = container.querySelector('.ch-tip.on a.ch-tip-a') as HTMLElement;
    fireEvent.blur(plot(), { relatedTarget: link });
    expect(container.querySelector('.ch-tip.on .d')!.textContent).toBe('Nov 18');
    fireEvent.blur(link, { relatedTarget: document.body });
    expect(container.querySelector('.ch-tip.on')).toBeNull();
    // Escape on the link clears the reading too, and goes no further: a sheet around the chart stays open.
    fireEvent.keyDown(plot(), { key: 'End' });
    const outer = vi.fn();
    document.addEventListener('keydown', outer);
    fireEvent.keyDown(container.querySelector('.ch-tip.on a.ch-tip-a')!, { key: 'Escape' });
    document.removeEventListener('keydown', outer);
    expect(container.querySelector('.ch-tip.on')).toBeNull();
    expect(outer).not.toHaveBeenCalled();
  });

  it('gives the focus back to the plot when Escape clears a reading from one of its links', () => {
    const { container } = draw({ tooltipHref: () => '#/calls', series: SERIES.map((s) => ({ ...s, href: () => `#/calls?op=${s.key}` })) });
    plot().focus();
    fireEvent.keyDown(plot(), { key: 'ArrowRight' });
    const links = () => [...container.querySelectorAll<HTMLElement>('.ch-tip.on a')];
    expect(links().length).toBeGreaterThan(1);
    for (const pick of [0, -1]) {
      const link = links().at(pick)!;
      link.focus();
      expect(document.activeElement).toBe(link);
      // The link leaves the page with the reading: without a new home the focus would fall to the page.
      expect(fireEvent.keyDown(link, { key: 'Escape' })).toBe(false);
      expect(container.querySelector('.ch-tip.on')).toBeNull();
      expect(document.activeElement).toBe(plot());
      fireEvent.keyDown(plot(), { key: 'ArrowRight' });
    }
    // Escape on the plot itself leaves the focus on it.
    fireEvent.keyDown(plot(), { key: 'Escape' });
    expect(document.activeElement).toBe(plot());
  });

  it('has a table of its values for a screen reader: a row per bucket, a column per series', () => {
    draw({ table: true, open: true, when: (b) => `${b}, 2026`, threshold: { value: 2000, label: 'Threshold 2,000' }, series: [SERIES[0], { key: 'p95', label: 'p95', points: [5, null, 7, 8, 9, 10, 11] }] });
    const table = screen.getByRole('table', { name: 'Calls per day, Threshold 2,000' });
    // Hidden from the eye by the box around it: a table does not clip what it holds.
    expect(table.parentElement!.className).toBe('ch-sr');
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Time', 'support.reply', 'p95']);
    const rows = within(table).getAllByRole('row').slice(1).map((r) => [...r.children].map((c) => c.textContent));
    expect(rows).toHaveLength(7);
    expect(rows[0]).toEqual(['Nov 18, 2026', '900', '5']);
    expect(rows[1]).toEqual(['Nov 19, 2026', '950', '']);
    expect(rows[6]).toEqual(['Nov 24, 2026, so far', '400', '11']);
    expect(within(table).getAllByRole('rowheader')).toHaveLength(7);
  });

  it('has the table without being asked, in a chart card and on its own, and none only when told so', () => {
    const { rerender } = draw();
    expect(screen.getByRole('table', { name: 'Calls per day' }).parentElement!.className).toBe('ch-sr');
    const chart = (table?: boolean) => <LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" table={table} />;
    rerender(<ChartCard title="Calls">{chart()}</ChartCard>);
    expect(screen.getByRole('table', { name: 'Calls per day' })).toBeTruthy();
    rerender(<ChartCard title="Calls">{chart(false)}</ChartCard>);
    expect(screen.queryByRole('table')).toBeNull();
    rerender(chart(false));
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('draws a comparison dashed in the muted gray, an area under a line that asks for one, and line swatches for both', () => {
    draw({ series: [
      { key: 'now', label: 'Last 7 days', points: [5, 6, 7, 8, 9, 10, 11], fill: true },
      { key: 'before', label: 'Previous 7 days', points: [4, 5, 6, 7, 8, 9, 10], tone: 'compare', value: '49' },
    ] });
    expect(line('before').getAttribute('class')).toBe('ch-line ch-compare');
    expect(line('now').getAttribute('class')).toBe('ch-line ch-s1');
    const area = plot().querySelector('path.ch-area')!;
    expect(area.getAttribute('class')).toBe('ch-area ch-s1');
    expect(area.getAttribute('d')).toMatch(/^M[\d.,]+(L[\d.,]+){8}Z$/);
    const items = within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('listitem');
    expect(items.map((li) => li.textContent)).toEqual(['Last 7 days', 'Previous 7 days, 49']);
    expect(items.map((li) => li.querySelector('i')!.className)).toEqual(['ch-s1 ch-ln', 'ch-compare ch-ln']);
    expect(items[1].querySelector('.ch-lv')!.textContent).toBe(', 49');
  });

  it('draws one series with a line swatch, and links a legend name that has a page', () => {
    draw({ series: [{ ...SERIES[0], link: '#/operations/support.reply' }] });
    const legend = screen.getByRole('list', { name: 'Legend' });
    expect(legend.querySelector('i')!.className).toBe('ch-s1 ch-ln');
    expect(within(legend).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
  });

  it('tells a ninth series from the first: the same color, dashed, with a ring in the legend', () => {
    const twelve: LineSeries[] = Array.from({ length: 12 }, (_, i) => ({ key: `k${i + 1}`, label: `series ${i + 1}`, points: DAYS.map(() => 120 - i * 10) }));
    draw({ series: twelve });
    expect(line('k1').getAttribute('class')).toBe('ch-line ch-s1');
    expect(line('k9').getAttribute('class')).toBe('ch-line ch-s1 ch-rep');
    expect(line('k12').getAttribute('class')).toBe('ch-line ch-s4 ch-rep');
    expect([...screen.getByRole('list', { name: 'Legend' }).querySelectorAll('i')].map((i) => i.className).slice(7, 10)).toEqual(['ch-s8', 'ch-s1 ch-rep', 'ch-s2 ch-rep']);
    expect([seriesClass({}, 8), seriesClass({}, 16)]).toEqual(['ch-s1 ch-rep', 'ch-s1 ch-rep']);
  });

  it('draws a value under zero inside the plot, on an axis that reaches it in the same round steps', () => {
    draw({ series: [{ key: 'delta', label: 'Change', points: [-5, 10, 4, -2, 0, 3, 8] }] });
    expect(texts('g > text')).toEqual(['-8', '-4', '0', '4', '8', '12']);
    const ys = line('delta').getAttribute('d')!.split(/[ML]/).filter(Boolean).map((p) => Number(p.split(',')[1]));
    // 236 high: the plot runs from 10 to 210.
    expect(Math.min(...ys)).toBeGreaterThanOrEqual(10);
    expect(Math.max(...ys)).toBeLessThanOrEqual(210);
    // The hairline spans the plot, under zero too.
    place();
    fireEvent.pointerMove(hit(), { clientX: 300 });
    expect(plot().querySelector('line.ch-hair')!.getAttribute('y2')).toBe('210');
  });

  it('draws a value that is no number as a gap, and no point past the last bucket', () => {
    const error = vi.spyOn(console, 'error');
    draw({ axis: String, series: [{ key: 'odd', label: 'odd', points: [1, NaN, 3, Infinity, 5, 6, 7, 8, 9, 10] }] });
    const d = line('odd').getAttribute('d')!;
    expect(d).not.toMatch(/NaN|Infinity/);
    // 1, then a gap; 5, 6 and 7 joined; nothing for the three points past the seventh bucket.
    expect(segments(line('odd'))).toBe('MMMLL');
    expect(Math.max(...d.split(/[ML]/).filter(Boolean).map((p) => Number(p.split(',')[0])))).toBe(714);
    // The axis reaches 7, the largest value drawn, not the 10 past the last bucket.
    expect(texts('g > text')).toEqual(['0', '2.5', '5', '7.5']);
    expect(error).not.toHaveBeenCalled();
  });

  it('centers the one point of a chart with one bucket', () => {
    draw({ buckets: ['Nov 18'], series: [{ key: 'a', label: 'a', points: [5] }] });
    const dot = plot().querySelector('circle')!;
    // The plot runs from 44 to 714.
    expect(dot.getAttribute('cx')).toBe('379');
    expect(plot().querySelector('text.ch-x')!.getAttribute('text-anchor')).toBe('middle');
  });

  it('thins the x labels until they fit, and cuts a threshold label at the plot', () => {
    const long = (b: string) => `${b}, 2026 at 14:00 in the afternoon`;
    draw({ tick: long, threshold: { value: 500, label: `Threshold ${'9'.repeat(300)}` } });
    // 670px of plot holds two labels of 37 characters, the first and the last.
    expect(texts('text.ch-x')).toEqual([long('Nov 18'), long('Nov 24')]);
    const thr = plot().querySelector('.ch-thr text')!.textContent!;
    expect(thr.length).toBeLessThan(110);
    expect(thr.endsWith('…')).toBe(true);
    // The whole label stays for a screen reader.
    expect(screen.getByLabelText(`Threshold ${'9'.repeat(300)}`)).toBeTruthy();
  });

  it('draws no link when told links={false}: not in the legend, not in the tooltip, not in the pinned reading', () => {
    place();
    const linked: LineSeries[] = [
      { ...SERIES[0], link: '#/operations/support.reply', href: (p) => `#/calls?q=operation:${p.key}&day=${p.bucket}` },
      { ...SERIES[1], link: '#/operations/support.classify', href: () => '#/calls' },
      SERIES[2],
    ];
    // A preview inside a form: a link there would leave the form and drop what was typed.
    const { container, rerender } = draw({ series: linked, tooltipHref: () => '#/calls', links: false });
    expect(within(screen.getByRole('list', { name: 'Legend' })).queryByRole('link')).toBeNull();
    expect(texts('text').length).toBeGreaterThan(0);
    fireEvent.pointerMove(hit(), { clientX: 300 });
    const tip = container.querySelector('.ch-tip.on')!;
    expect(tip.querySelector('a')).toBeNull();
    expect([...tip.querySelectorAll('.r')].map((r) => [r.tagName, r.textContent])).toEqual([['DIV', 'support.reply1,000'], ['DIV', 'support.classify320'], ['DIV', 'Others20']]);
    // With no link the tooltip is only looked at: it takes no pointer and is not read out.
    expect(tip.classList.contains('act')).toBe(false);
    expect(tip.getAttribute('aria-hidden')).toBe('true');
    fireEvent.pointerDown(hit(), { clientX: 300, pointerType: 'touch' });
    expect(container.querySelector('.ch-pin')!.querySelector('a')).toBeNull();
    expect(container.querySelector('a')).toBeNull();
    // Left out, or true, the links are drawn as before.
    rerender(<LineChart series={linked} buckets={DAYS} format={count} label="Calls per day" tooltipHref={() => '#/calls'} />);
    expect(within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['#/operations/support.reply', '#/operations/support.classify']);
    rerender(<LineChart series={linked} buckets={DAYS} format={count} label="Calls per day" tooltipHref={() => '#/calls'} links />);
    expect(within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('link')).toHaveLength(2);
  });

  it('draws a baseline band in the neutral gray behind the lines, with its label, on an axis that reaches it', () => {
    const { container } = draw({ series: [{ key: 'rate', label: 'Pass rate', points: [300, 310, 290, 320, 280, 330, 100] }], band: { from: 250, to: 1400, label: 'Baseline' } });
    const band = plot().querySelector('rect.ch-band')!;
    // The plot is 720 wide: from the left of the plot area to its right edge.
    expect([band.getAttribute('x'), band.getAttribute('width')]).toEqual(['44', '670']);
    // The axis runs to 1,500, over the band's top, where the series alone would end at 600.
    expect(texts('text:not(.ch-x):not(.ch-band-t)')).toEqual(['0', '500', '1,000', '1,500']);
    const [top, height] = [Number(band.getAttribute('y')), Number(band.getAttribute('height'))];
    expect(top).toBeCloseTo(10 + (100 / 1500) * 200, 1);
    expect(height).toBeCloseTo((1150 / 1500) * 200, 1);
    // The label sits over the band's top edge, at the right, where no line inside the band crosses it.
    const name = plot().querySelector('text.ch-band-t')!;
    expect(name.textContent).toBe('Baseline');
    expect(Number(name.getAttribute('y'))).toBeCloseTo(top - 5, 1);
    expect(name.getAttribute('text-anchor')).toBe('end');
    // Behind the lines, so a line inside it stays whole.
    expect(band.compareDocumentPosition(line('rate')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // The band is told either way round.
    draw({ label: 'Other', band: { from: 500, to: 100, label: 'Baseline' } });
    const other = screen.getByRole('img', { name: 'Other' }).querySelector('rect.ch-band')!;
    expect(Number(other.getAttribute('height'))).toBeGreaterThan(0);
    // A band that reaches the top of the plot has its label inside its edge, not cut off above the plot.
    draw({ label: 'Tall', band: { from: 100, to: 1200, label: 'Baseline' } });
    const tall = screen.getByRole('img', { name: 'Tall' });
    expect(Number(tall.querySelector('text.ch-band-t')!.getAttribute('y'))).toBeCloseTo(Number(tall.querySelector('rect.ch-band')!.getAttribute('y')) + 13, 1);
    // The hidden table says where it lies.
    expect(container.querySelector('caption')!.textContent).toBe('Calls per day, Baseline 250 to 1,400');
  });

  it('draws a band per series: the room between its low and its high at each point, in its color behind its line, on an axis that reaches it', () => {
    const { container } = draw({
      series: [
        // A point with no band breaks it, and a low and a high are told either way round.
        { key: 'fake-a', label: 'fake-a', points: [300, 310, 290, 320, 280, 330, 100], band: [[250, 350], [250, 350], null, [260, 360], [260, 360], [1400, 260], null] },
        { key: 'fake-b', label: 'fake-b', points: [200, 210, 190, 220, 180, 230, 90] },
      ],
      bandsLabel: 'Baseline ± 50',
    });
    const ribbons = [...plot().querySelectorAll('path.ch-rib')];
    expect(ribbons.map((r) => [r.getAttribute('data-band'), r.getAttribute('class')])).toEqual([['fake-a', 'ch-rib ch-s1']]);
    // Two runs: along the highs and back along the lows, two points and then three.
    expect(segments(ribbons[0])).toBe('MLLLMLLLLL');
    expect(ribbons[0].getAttribute('d')!.match(/Z/g)).toHaveLength(2);
    // The axis runs to 1,500, over the highest edge, where the lines alone would end at 360.
    expect(texts('g > text')).toEqual(['0', '500', '1,000', '1,500']);
    const y = (v: number) => (10 + ((1500 - v) / 1500) * 200).toFixed(1);
    // Nov 18 is at 44 and Nov 19 at 155.7: up at 350, back at 250.
    expect(ribbons[0].getAttribute('d')!.startsWith(`M44.0,${y(350)}L155.7,${y(350)}L155.7,${y(250)}L44.0,${y(250)}Z`)).toBe(true);
    // Behind every line, so a line inside a band stays whole.
    expect(ribbons[0].compareDocumentPosition(line('fake-b')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // The legend says what the bands are, after the series, and the hidden table has each point's.
    const items = within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('listitem');
    expect(items.map((li) => [li.textContent, li.className])).toEqual([['fake-a', ''], ['fake-b', ''], ['Baseline ± 50', 'ch-key']]);
    expect(items[2].querySelector('i')!.className).toBe('ch-rib-k');
    expect(container.querySelector('caption')!.textContent).toBe('Calls per day, Baseline ± 50');
    expect([...container.querySelectorAll('tbody tr')].map((tr) => tr.children[1].textContent)).toEqual([
      '300 (250 to 350)', '310 (250 to 350)', '290', '320 (260 to 360)', '280 (260 to 360)', '330 (260 to 1,400)', '100',
    ]);
  });

  it('fades a band with its line, draws none for a point alone, and no legend line without one', () => {
    const banded: LineSeries[] = [
      { key: 'fake-a', label: 'fake-a', points: [300, 310, 290, 320, 280, 330, 100], band: DAYS.map(() => [250, 350] as [number, number]) },
      { key: 'fake-b', label: 'fake-b', points: [200, 210, 190, 220, 180, 230, 90], band: [[150, 250], null, null, null, null, null, [Number.NaN, 250]] },
    ];
    const { rerender } = draw({ series: banded, selected: 'fake-b', bandsLabel: 'Baseline' });
    expect(plot().querySelector('path.ch-rib[data-band="fake-a"]')!.getAttribute('class')).toBe('ch-rib ch-s1 ch-faded');
    // One point with a band has no width to fill, and an edge that is no number is no band.
    expect(plot().querySelector('path.ch-rib[data-band="fake-b"]')!.getAttribute('d')).toBe('');
    // A point with a band and no value says the band alone in the table.
    rerender(<LineChart series={[{ ...banded[0], points: [null, 310, 290, 320, 280, 330, 100] }]} buckets={DAYS} format={count} label="Calls per day" />);
    expect(plot().closest('.ch')!.querySelector('tbody tr')!.children[1].textContent).toBe('(250 to 350)');
    // A chart whose series have no band names none.
    rerender(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" bandsLabel="Baseline" />);
    expect(plot().querySelector('path.ch-rib')).toBeNull();
    expect(screen.getByRole('list', { name: 'Legend' }).querySelector('.ch-key')).toBeNull();
    expect(plot().closest('.ch')!.querySelector('caption')!.textContent).toBe('Calls per day');
  });

  it('gives a series the color of the place it names, whatever its place in the chart, so it keeps one from card to card', () => {
    draw({ series: [{ ...SERIES[0], color: 3 }, SERIES[1], { ...SERIES[2], color: 5 }, { key: 'bad', label: 'bad', points: [1, 2, 3, 4, 5, 6, 7], color: -1 }] });
    expect(line('support.reply').getAttribute('class')).toBe('ch-line ch-s4');
    expect(line('support.classify').getAttribute('class')).toBe('ch-line ch-s2');
    // A tone is a color of its own, and a place that is none is the series' place in the chart.
    expect(line('_other').getAttribute('class')).toBe('ch-line ch-other');
    expect(line('bad').getAttribute('class')).toBe('ch-line ch-s4');
    expect(within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('listitem')[0].querySelector('i')!.className).toBe('ch-s4');
    expect(seriesClass({ color: 9 }, 0)).toBe('ch-s2 ch-rep');
    expect(seriesClass({}, 2)).toBe('ch-s3');
  });

  it('rings a flagged point in amber and says its label in the tooltip, the keyboard reading and the hidden table', () => {
    place();
    const { container } = draw({ marks: [{ x: 'Nov 21', label: 'Shift' }, { x: 'Nov 23', label: 'Abstain', series: 'support.classify' }, { x: 'Dec 1', label: 'not a bucket' }] });
    const flags = [...plot().querySelectorAll('circle.ch-flag')];
    // The point of the named series, or of the first one with a value on that day; a day the chart does not draw has no mark.
    expect(flags.map((f) => [f.getAttribute('data-flag'), f.getAttribute('aria-label')])).toEqual([['Nov 21', 'Shift'], ['Nov 23', 'Abstain']]);
    const y = (v: number) => 10 + ((1200 - v) / 1200) * 200;
    expect(Number(flags[0].getAttribute('cy'))).toBeCloseTo(y(1000), 1);
    expect(Number(flags[1].getAttribute('cy'))).toBeCloseTo(y(330), 1);
    expect(flags[0].getAttribute('r')).toBe('5');
    fireEvent.pointerMove(hit(), { clientX: 300 });
    expect([...container.querySelectorAll('.ch-tip.on .ch-flagged')].map((f) => f.textContent)).toEqual(['Shift']);
    fireEvent.pointerMove(hit(), { clientX: 0 });
    expect(container.querySelector('.ch-tip.on .ch-flagged')).toBeNull();
    fireEvent.pointerLeave(hit(), { pointerType: 'mouse' });
    plot().focus();
    fireEvent.keyDown(plot(), { key: 'End' });
    fireEvent.keyDown(plot(), { key: 'ArrowLeft' });
    expect(container.querySelector('[aria-live="polite"]')!.textContent).toBe('Nov 23: support.reply 951, support.classify 330, Others 10. Abstain');
    const table = container.querySelector('table')!;
    expect([...table.querySelectorAll('thead th')].map((th) => th.textContent)).toEqual(['Time', 'support.reply', 'support.classify', 'Others', 'Flagged']);
    expect([...table.querySelectorAll('tbody tr')].map((tr) => tr.lastElementChild!.textContent)).toEqual(['', '', '', 'Shift', '', 'Abstain', '']);
    // A chart with no marks has no such column.
    draw({ label: 'Plain' });
    expect([...screen.getByRole('img', { name: 'Plain' }).closest('.ch')!.querySelectorAll('thead th')].map((th) => th.textContent)).not.toContain('Flagged');
  });

  it('draws the band and the flags in gray and amber from the tokens, and a swatch for a series outside the legend', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../../styles/charts.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).toContain('.ch-band{fill:var(--series-other);opacity:.14}');
    // A series' own band is in the series' color, fainter than its line and fainter still when its line is faded.
    expect(css).toContain('.ch-rib{fill:var(--c);stroke:none;opacity:.14;transition:opacity 150ms var(--ease)}');
    expect(css).toContain('.ch-rib.ch-faded{opacity:.04}');
    expect(css).toContain('.ch-flag{fill:var(--ch-ground,var(--surface));stroke:var(--amber-dot);stroke-width:2;pointer-events:none}');
    // ch-sw with a series class (seriesClass) is that series' swatch in a table beside the chart.
    expect(css).toContain('.ch-sw{display:inline-block;flex:none;width:8px;height:8px;border-radius:99px;background:var(--c,transparent)}');
    expect(css).toContain('.ch-sw.ch-ln{width:12px;height:2px;border-radius:2px}');
    expect(css).toContain('.ch-sw.ch-rep{background:none;box-shadow:inset 0 0 0 2px var(--c)}');
    expect(seriesClass({}, 2)).toBe('ch-s3');
  });

  it.each([
    ['a side panel', (inside: ReactNode, onClose: () => void) => <Panel title="Span" onClose={onClose}>{inside}</Panel>],
    ['a peek', (inside: ReactNode, onClose: () => void) => <Peek title="Cost by operation" onClose={onClose}>{inside}</Peek>],
    ['a sheet', (inside: ReactNode, onClose: () => void) => <Sheet title="Add chart" initialFocus="title" onClose={onClose}>{inside}</Sheet>],
  ])('clears a pointer\'s reading on Escape and leaves %s around it open for the next press', (_, around) => {
    place();
    const onClose = vi.fn();
    const { container } = render(around(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" />, onClose));
    fireEvent.pointerMove(hit(), { clientX: 300 });
    expect(container.querySelector('.ch-tip.on')).toBeTruthy();
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    expect(container.querySelector('.ch-tip.on')).toBeNull();
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('leaves an Escape another part already used: the reading stays', () => {
    place();
    const { container } = draw();
    fireEvent.pointerMove(hit(), { clientX: 300 });
    const used = (e: KeyboardEvent) => e.preventDefault();
    document.body.addEventListener('keydown', used);
    fireEvent.keyDown(document.body, { key: 'Escape' });
    document.body.removeEventListener('keydown', used);
    expect(container.querySelector('.ch-tip.on')).toBeTruthy();
  });

  it('draws nothing without a series or a bucket', () => {
    const { container, rerender } = draw({ series: [] });
    expect(container.innerHTML).toBe('');
    rerender(<LineChart series={SERIES} buckets={[]} format={count} label="Calls per day" />);
    expect(container.innerHTML).toBe('');
  });
});

describe('the bucket that still runs', () => {
  const days = ['2026-11-22T00:00:00Z', '2026-11-23T00:00:00Z', '2026-11-24T00:00:00Z'];
  const hours = ['2026-11-24T08:00:00Z', '2026-11-24T09:00:00Z', '2026-11-24T10:00:00Z'];
  const weeks = ['2026-11-09T00:00:00Z', '2026-11-16T00:00:00Z', '2026-11-23T00:00:00Z'];
  // Two whole days of some 2,000 calls, and what today has by now.
  const calls = (today: number | null): LineSeries[] => [{ key: 'calls', label: 'Calls', points: [2000, 2100, today], fill: true }];
  const zone = process.env.TZ;
  // The clock of the browser, for a chart whose caller gives it no time.
  const clock = (now: string) => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date(now));
  };
  const chart = (p: Partial<Parameters<typeof LineChart>[0]> = {}) => {
    cleanup();
    return draw({ series: calls(20), buckets: days, tick: (b) => b.slice(5, 10), ...p });
  };
  // The chart as a caller draws it that read its values at that time.
  const at = (now: string, p: Partial<Parameters<typeof LineChart>[0]> = {}) => chart({ now: new Date(now), ...p });
  const read = () => {
    fireEvent.keyDown(plot(), { key: 'End' });
    return document.querySelector('.ch-tip.on .d')!.textContent;
  };
  const open = () => [...plot().querySelectorAll('path[data-open]')];
  const items = () => [...document.querySelectorAll('.ch-legend li')].map((li) => li.textContent);

  beforeEach(() => {
    process.env.TZ = 'UTC';
    // No test here goes by the day it is run on.
    clock('2027-03-01T09:00:00Z');
  });
  afterEach(() => {
    vi.useRealTimers();
    if (zone === undefined) delete process.env.TZ;
    else process.env.TZ = zone;
  });

  it.each([
    ['just after midnight, with the first minutes of the day', '2026-11-24T00:30:00Z', 20, '00:30'],
    ['at noon, with half a day: it is not closed either', '2026-11-24T12:00:00Z', 1000, '12:00'],
  ])('draws the day that still runs apart from the closed ones %s', (_, now, today, time) => {
    // The caller says only when it read the values: the buckets are times a day apart, and that time is in the last.
    at(now, { series: calls(today) });
    // The solid line and the faint area under it end at the last closed day; the step into today is dashed.
    expect(segments(line('calls'))).toBe('ML');
    expect(open().map(segments)).toEqual(['ML']);
    expect(open()[0].getAttribute('class')).toBe('ch-line ch-s1 ch-open');
    const area = plot().querySelector('path[data-area="calls"]')!;
    expect(segments(area)).toBe('MLLL');
    expect(area.getAttribute('d')).not.toContain(open()[0].getAttribute('d')!.split('L')[1]);
    // The reading says how far the day has run, and the legend what the dashed step is.
    expect(read()).toBe(`Today so far, ${time}`);
    expect(items()).toEqual(['Calls', 'Today so far']);
    // The table a screen reader gets says it of the row.
    expect([...document.querySelectorAll('tbody th')].at(-1)!.textContent).toBe('11-24, so far');
  });

  it('draws the last day whole once it is over, and as its caller says when the caller says', () => {
    at('2026-11-25T00:30:00Z');
    expect(open()).toEqual([]);
    expect(segments(line('calls'))).toBe('MLL');
    expect(segments(plot().querySelector('path[data-area="calls"]')!)).toBe('MLLLL');
    expect(read()).toBe('11-24');
    expect(items()).toEqual(['Calls']);
    // A day that has not begun is no running one either.
    at('2026-11-23T23:00:00Z');
    expect(open()).toEqual([]);
    // A range that was cut before now: the caller knows its last day is closed, whatever the time says.
    at('2026-11-24T00:30:00Z', { open: false });
    expect(open()).toEqual([]);
    expect(read()).toBe('11-24');
    // And one the caller says runs, read at a time that is not in it: the day is named by its date.
    at('2026-12-05T09:00:00Z', { open: true });
    expect(open()).toHaveLength(1);
    expect(read()).toBe('Today so far, 11-24');
  });

  it('decides nothing by the clock alone: points that are moments are no parts of a bucket', () => {
    // Half an hour into the last day, and the caller gave no time: a budget's burn, an hourly report.
    clock('2026-11-24T00:30:00Z');
    chart();
    expect(open()).toEqual([]);
    expect(segments(line('calls'))).toBe('MLL');
    expect(read()).toBe('11-24');
    expect(items()).toEqual(['Calls']);
    // A caller that says the day runs, and no time: how far is the clock's.
    chart({ open: true });
    expect(open()).toHaveLength(1);
    expect(read()).toBe('Today so far, 00:30');
  });

  it('names an hour and a week that still run the same way', () => {
    at('2026-11-24T10:20:00Z', { buckets: hours });
    expect(open()).toHaveLength(1);
    expect(read()).toBe('This hour so far, 10:20');
    expect(items()).toEqual(['Calls', 'This hour so far']);
    // A week has run for days: its reading says the day too.
    at('2026-11-25T14:05:00Z', { buckets: weeks });
    expect(read()).toBe('This week so far, Nov 25, 14:05');
    // Hours whose last one is over.
    at('2026-11-24T11:00:00Z', { buckets: hours });
    expect(open()).toEqual([]);
  });

  it('says a UTC day\'s time in UTC where the browser is in another zone', () => {
    process.env.TZ = 'America/Los_Angeles';
    // 16:30 the evening before in Los Angeles: the day the chart draws began at 00:00 UTC.
    at('2026-11-24T00:30:00Z');
    expect(read()).toBe('Today so far, 00:30 UTC');
    at('2026-11-25T14:05:00Z', { buckets: weeks });
    expect(read()).toBe('This week so far, Nov 25, 14:05 UTC');
    // An hour is the same hour there, in its own time.
    at('2026-11-24T10:20:00Z', { buckets: hours });
    expect(read()).toBe('This hour so far, 02:20');
  });

  it('decides nothing for buckets that are no times, or with one bucket', () => {
    at('2026-11-24T00:30:00Z', { buckets: ['Nov 22', 'Nov 23', 'Nov 24'] });
    expect(open()).toEqual([]);
    at('2026-11-24T00:30:00Z', { buckets: days.slice(-1), series: [{ key: 'calls', label: 'Calls', points: [20] }] });
    expect(open()).toEqual([]);
    expect(read()).toBe('11-24');
  });

  it('with legend "running" draws only what explains the bucket that runs, and nothing when none does', () => {
    // A lone line named by its card: its legend is the one quiet entry, after a dashed swatch in the line's color.
    at('2026-11-24T00:30:00Z', { legend: 'running' });
    expect(items()).toEqual(['Today so far']);
    const key = document.querySelector<HTMLElement>('.ch-legend li i')!;
    expect(key.className).toBe('ch-s1 ch-ln');
    expect(key.style.background).toContain('repeating-linear-gradient');
    expect(screen.getByRole('list', { name: 'Legend' })).toBeTruthy();
    // No step into today (no value yet), a day that is over, a chart told to draw no legend: no list at all.
    at('2026-11-24T00:30:00Z', { legend: 'running', series: calls(null) });
    expect(document.querySelector('.ch-legend')).toBeNull();
    at('2026-11-24T00:30:00Z', { legend: false });
    expect(document.querySelector('.ch-legend')).toBeNull();
    at('2026-11-25T00:30:00Z', { legend: 'running' });
    expect(document.querySelector('.ch-legend')).toBeNull();
  });
});
