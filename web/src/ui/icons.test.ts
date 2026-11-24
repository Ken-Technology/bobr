// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ICONS } from './icons';

// The icons the screens after the foundation name in their nav entries and headers (docs/web.md).
const LATER = ['budget', 'gauge', 'flask', 'scale', 'table', 'book', 'users', 'chart', 'bell', 'layers', 'stack', 'pulse'];

describe('icons', () => {
  it('has the icons later screens need', () => {
    expect(LATER.filter((n) => !(n in ICONS))).toEqual([]);
  });

  it('draws each icon with strokes only, and no two alike', () => {
    const svgs = Object.values(ICONS) as string[];
    expect(svgs.filter((s) => /fill=|<text|<image/.test(s))).toEqual([]);
    expect(new Set(svgs).size).toBe(svgs.length);
  });
});
