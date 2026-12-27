// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { count } from '../../lib/format';
import { LineChart, type LineSeries, seriesClass } from './LineChart';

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
    expect([seriesClass({}, 0), seriesClass({}, 8), seriesClass({ tone: 'fail' }, 3), seriesClass({ tone: 'ok' }, 0)]).toEqual(['ch-s1', 'ch-s1', 'ch-fail', 'ch-ok']);
  });

  it('scales to a round top over the largest value, and words its axes as told', () => {
    draw({ axis: (v) => `${count(v)} calls`, tick: (b) => b.slice(4) });
    expect(texts('g > text')).toEqual(['0 calls', '400 calls', '800 calls', '1,200 calls']);
    // Seven buckets, five labels at most: every second one, the last one too.
    expect(texts('text.ch-x')).toEqual(['18', '20', '22', '24']);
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

  it('shows the bucket on a first tap and clicks it on a second tap there', () => {
    place();
    const onPoint = vi.fn();
    const { container } = draw({ onPoint });
    const tap = (clientX: number) => {
      fireEvent.pointerDown(hit(), { clientX, pointerType: 'touch' });
      fireEvent.click(hit(), { clientX, clientY: 205 });
    };
    tap(300);
    expect(container.querySelector('.ch-tip.on .d')!.textContent).toBe('Nov 21');
    expect(onPoint).not.toHaveBeenCalled();
    tap(600);
    expect(container.querySelector('.ch-tip.on .d')!.textContent).toBe('Nov 24');
    expect(onPoint).not.toHaveBeenCalled();
    tap(600);
    expect(onPoint).toHaveBeenCalledExactlyOnceWith('_other', 'Nov 24');
    // A finger that leaves does not hide what the tap showed.
    fireEvent.pointerLeave(hit(), { pointerType: 'touch' });
    expect(container.querySelector('.ch-tip.on')).toBeTruthy();
  });

  it('is as wide as its box: under 520px it is 190 high with three x labels', () => {
    sized(358);
    const { rerender } = draw();
    expect(plot().getAttribute('width')).toBe('358');
    expect(plot().getAttribute('height')).toBe('190');
    expect(texts('text.ch-x')).toEqual(['Nov 18', 'Nov 21', 'Nov 24']);
    rerender(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" height={168} />);
    expect(plot().getAttribute('height')).toBe('168');
  });

  it('keeps the tooltip inside the plot and off the hairline: right of it, left of it, or at the right edge when neither fits', () => {
    place();
    // Where the tooltip starts, or ends when it is drawn back from that point, and the most it may be wide.
    const at = (c: HTMLElement) => {
      const { left, maxWidth, transform } = (c.querySelector('.ch-tip.on') as HTMLElement).style;
      return [transform === 'translateX(-100%)' ? 'ends' : 'starts', left, maxWidth];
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

  it('is as high as told, 236 otherwise, and leaves the legend out when told', () => {
    const { rerender } = draw();
    expect(plot().getAttribute('height')).toBe('236');
    rerender(<LineChart series={SERIES} buckets={DAYS} format={count} label="Calls per day" height={168} legend={false} />);
    expect(plot().getAttribute('height')).toBe('168');
    expect(screen.queryByRole('list', { name: 'Legend' })).toBeNull();
  });

  it('draws nothing without a series or a bucket', () => {
    const { container, rerender } = draw({ series: [] });
    expect(container.innerHTML).toBe('');
    rerender(<LineChart series={SERIES} buckets={[]} format={count} label="Calls per day" />);
    expect(container.innerHTML).toBe('');
  });
});
