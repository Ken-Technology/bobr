// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { isClear, labelY, type Run } from './place';

// A label from 380 to 440, the end of a plot that starts at 40, over a line at 100.
const at = (...runs: Run[]) => labelY(100, 380, 440, runs);

describe('labelY', () => {
  it('sits 4px over its line when no series passes there', () => {
    expect(at()).toBe(96);
    // A series far under the label or over it is not in its way, nor one that ends before the label begins.
    expect(at([[40, 180], [440, 170]], [[40, 40], [440, 50]])).toBe(96);
    expect(at([[40, 180], [370, 60]])).toBe(96);
  });

  it('rises over a series that crosses the line under it, and no higher than it must', () => {
    // A series that climbs from under the line to 60 at the end: the label is over its last point.
    const up: Run = [[380, 180], [440, 60]];
    expect(at(up)).toBe(55);
    // Another one high over both leaves it there.
    expect(at(up, [[40, 20], [440, 20]])).toBe(55);
  });

  it('stays over its line when the series fill the plot above it', () => {
    expect(at([[380, 180], [440, 5]])).toBe(96);
  });
});

describe('isClear', () => {
  it('says whether a series passes through a label', () => {
    expect(isClear(96, 380, 440, [])).toBe(true);
    expect(isClear(96, 380, 440, [[[40, 180], [440, 170]]])).toBe(true);
    expect(isClear(96, 380, 440, [[[380, 180], [440, 60]]])).toBe(false);
    // The same series is not in the way of a label that ends before it.
    expect(isClear(96, 40, 100, [[[380, 180], [440, 60]]])).toBe(true);
  });
});
