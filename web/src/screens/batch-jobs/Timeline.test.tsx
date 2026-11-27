// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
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

describe('Timeline', () => {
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
});
