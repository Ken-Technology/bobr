// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ICONS } from './icons';

// The icons the screens after the foundation name in their nav entries and headers (docs/web.md).
const LATER = ['budget', 'gauge', 'flask', 'scale', 'table', 'book', 'users', 'chart', 'bell', 'layers', 'stack', 'pulse'];
// The icons the refreshed kit names: the header, the chips, the toolbar and the kit page.
const REFRESH = ['home', 'clock', 'coin', 'columns', 'filter', 'expand', 'terminal', 'grid', 'search', 'check-circle', 'x-circle', 'dash-circle', 'spinner'];

// The icons the rebuilt screens asked for, drawn as the mock draws them.
const REBUILD = ['ext', 'arrow', 'warn', 'tool', 'tokens', 'rows', 'inbox'];

// The icons the builders of the first slice wished for: the step tree's views, Copy link, a peek's way back, a trace.
const WISHED = ['tree', 'timeline', 'graph', 'link', 'clock', 'chevl', 'trace'];
// The icons the sidebar draws as the mock's does: Spend is a dollar sign.
const SIDEBAR = ['dollar'];

describe('icons', () => {
  it('has the icons the first screens wished for', () => {
    expect(WISHED.filter((n) => !(n in ICONS))).toEqual([]);
  });

  it('has the icons the sidebar draws', () => {
    expect(SIDEBAR.filter((n) => !(n in ICONS))).toEqual([]);
  });

  it('has the icons later screens need', () => {
    expect(LATER.filter((n) => !(n in ICONS))).toEqual([]);
  });

  it('has the icons the refreshed kit names', () => {
    expect(REFRESH.filter((n) => !(n in ICONS))).toEqual([]);
  });

  it('has the icons the rebuilt screens asked for', () => {
    expect(REBUILD.filter((n) => !(n in ICONS))).toEqual([]);
  });

  it('draws each icon with strokes only, and no two alike', () => {
    const svgs = Object.values(ICONS) as string[];
    expect(svgs.filter((s) => /fill=|<text|<image/.test(s))).toEqual([]);
    expect(new Set(svgs).size).toBe(svgs.length);
  });
});
