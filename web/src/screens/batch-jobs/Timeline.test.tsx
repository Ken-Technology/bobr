// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, within } from '@testing-library/react';
import { utcStamp, utcTime } from '../../lib/format';
import type { Timeline as TimelineData } from './batch';
import { chunk, T0 } from './fixtures';
import { Timeline } from './Timeline';

const HOUR = 3_600_000;
const iso = (ms: number) => new Date(ms).toISOString();
// ticks is the axis labels, left to right: with no bars, every text in the chart is a tick.
const ticks = (from: number, to: number) => {
  const { container } = render(<Timeline t={{ from, to, bars: [], marks: [] }} chunks={[]} />);
  return [...container.querySelectorAll('svg text')].map((t) => t.textContent);
};

// boxWidth makes every ResizeObserver report a box of this width as soon as it observes.
const boxWidth = (width: number) =>
  vi.stubGlobal('ResizeObserver', class {
    constructor(private fn: ResizeObserverCallback) {}
    observe() {
      this.fn([{ contentRect: { width } } as ResizeObserverEntry], this as unknown as ResizeObserver);
    }
    disconnect() {}
  });

describe('Timeline', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('labels ticks with the time of day when the job spans less than a day', () => {
    const labels = ticks(T0, T0 + 4 * HOUR);
    expect(labels).toHaveLength(5);
    // T0 is 10:00 UTC: the axis reads in UTC, as the lists do, in any browser's zone.
    expect(labels[0]).toBe('10:00');
    expect(labels[4]).toBe('14:00');
    expect(labels[0]).toBe(utcTime(iso(T0), false));
  });

  it('labels ticks with the date too when the job spans a day or more', () => {
    const to = T0 + 4 * 24 * HOUR;
    const labels = ticks(T0, to);
    expect(labels[0]).toBe('Nov 25, 10:00');
    expect(labels[4]).toBe('Nov 29, 10:00');
    expect(labels[4]).toBe(utcStamp(iso(to)));
    expect(labels[0]).not.toBe(labels[4]);
  });

  it('draws at the width of its box, with 3 ticks when narrow, so a phone keeps its text at its size', () => {
    boxWidth(340);
    const { container } = render(<Timeline t={{ from: T0, to: T0 + 4 * HOUR, bars: [], marks: [] }} chunks={[]} />);
    const svg = container.querySelector('svg')!;
    expect(svg.getAttribute('viewBox')!.split(' ')[2]).toBe('340');
    expect(svg.getAttribute('width')).toBe('340');
    expect(container.querySelectorAll('svg text')).toHaveLength(3);
    expect(Number(container.querySelectorAll('svg text')[2].getAttribute('x'))).toBeLessThanOrEqual(340);
  });

  const MIN = 60_000;
  const chunkOf = (id: string, lane: string) => chunk({ id, lane, vendor: 'fake-a', vendor_model: 'a-small-1' });
  const drawn: TimelineData = {
    from: T0, to: T0 + 6 * MIN, deadline: T0 + 6 * MIN,
    bars: [
      { id: 'c1', lane: 'batch', label: 'fake-a@batch, 50 rows', rows: 50, start: T0, end: T0 + 3 * MIN, open: false },
      { id: 'c2', lane: 'sync', label: 'fake-a@sync, 50 rows', rows: 50, start: T0 + 3 * MIN, end: T0 + 4 * MIN, open: true },
    ],
    marks: [{ kind: 'cancel_point', at: T0 + 3 * MIN, bar: 'c1' }, { kind: 'last_moment', at: T0 + 4 * MIN, bar: 'c1' }],
  };

  it('draws every lane in one neutral colour and tells it by the bar\'s label', () => {
    const { container, getByTestId } = render(<Timeline t={drawn} chunks={[chunkOf('c1', 'batch'), chunkOf('c2', 'sync')]} />);
    for (const id of ['c1', 'c2']) expect(getByTestId(`bar-${id}`).getAttribute('class')).not.toMatch(/lane-/);
    expect(getByTestId('bar-c1').getAttribute('data-lane')).toBe('batch');
    expect([...container.querySelectorAll('svg text.bj-label')].map((t) => t.textContent)).toEqual(['fake-a@batch, 50 rows', 'fake-a@sync, 50 rows']);
    // No lane has a swatch: the legend names the marks, the deadline and a chunk still running.
    const legend = within(container).getByRole('list', { name: 'Legend' });
    expect([...legend.querySelectorAll('li')].map((li) => li.textContent)).toEqual(['Still running', 'Cancel point', 'Last moment', 'Deadline']);
    expect(legend.className).toBe('ch-legend');
  });

  it('leaves out of the legend what the chart does not draw', () => {
    const { container } = render(<Timeline t={{ ...drawn, deadline: undefined, marks: [], bars: [{ ...drawn.bars[0] }] }} chunks={[chunkOf('c1', 'batch')]} />);
    expect(within(container).queryByRole('list', { name: 'Legend' })).toBeNull();
  });

  it('says in a table, in UTC, what a bar shows only under a pointer', () => {
    const { container } = render(<Timeline t={drawn} chunks={[chunkOf('c1', 'batch'), chunkOf('c2', 'sync')]} />);
    const table = within(container).getByRole('table', { name: 'Chunks over time, in UTC' });
    const rows = [...table.querySelectorAll('tbody tr')].map((tr) => [...tr.children].map((c) => c.textContent));
    expect(rows).toEqual([
      ['fake-a@batch, a-small-1', '50 rows', '10:00:00', '10:03:00', 'Cancel point 10:03:00, Last moment 10:04:00'],
      ['fake-a@sync, a-small-1', '50 rows', '10:03:00', 'Still running', ''],
    ]);
    expect(table.querySelector('tfoot')!.textContent).toBe('Deadline 10:06:00');
    // The kit's hidden box: a screen reader reads the table, the page draws the chart.
    expect(table.parentElement!.className).toBe('sr');
  });
});
