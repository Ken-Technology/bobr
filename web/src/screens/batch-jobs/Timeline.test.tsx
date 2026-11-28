// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from '@testing-library/react';
import { dateShort, timeOfDay } from '../../lib/format';
import { T0 } from './fixtures';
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
    expect(labels[0]).toBe(timeOfDay(iso(T0)).slice(0, 5));
    expect(labels[4]).toBe(timeOfDay(iso(T0 + 4 * HOUR)).slice(0, 5));
  });

  it('labels ticks with the date too when the job spans a day or more', () => {
    const to = T0 + 4 * 24 * HOUR;
    const labels = ticks(T0, to);
    expect(labels[0]).toBe(`${dateShort(iso(T0))} ${timeOfDay(iso(T0)).slice(0, 5)}`);
    expect(labels[4]).toBe(`${dateShort(iso(to))} ${timeOfDay(iso(to)).slice(0, 5)}`);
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
});
