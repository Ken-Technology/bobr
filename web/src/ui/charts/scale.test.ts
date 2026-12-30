// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { axisTicks, niceMax } from './scale';

describe('niceMax', () => {
  it('is three round steps, the smallest that reach the value', () => {
    expect([951, 1200, 1201, 50, 7, 0.5, 3, 100, 18426.4].map(niceMax)).toEqual([1200, 1200, 1500, 60, 7.5, 0.6, 3, 120, 30000]);
    // Steps of 3 and of 6 are round too: $176 a day is drawn to $180, not to $300 with the lines in the lower half.
    expect([176, 534, 8.5, 0.085, 110e6].map(niceMax)).toEqual([180, 600, 9, 0.09, 120e6]);
  });

  it('is 3 when there is nothing to reach', () => {
    expect([0, -4, Number.NaN].map(niceMax)).toEqual([3, 3, 3]);
  });
});

describe('axisTicks', () => {
  it('is the gridlines from 0 to the top, three steps unless told', () => {
    expect(axisTicks(1200)).toEqual([0, 400, 800, 1200]);
    expect(axisTicks(0.6)).toEqual([0, 0.2, 0.4, 0.6]);
    expect(axisTicks(7.5)).toEqual([0, 2.5, 5, 7.5]);
    expect(axisTicks(100, 4)).toEqual([0, 25, 50, 75, 100]);
  });
});
