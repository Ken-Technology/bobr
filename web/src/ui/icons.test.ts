// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ICONS } from './icons';

// The icons the screens after the foundation name in their nav entries and headers (docs/web.md).
const LATER = ['budget', 'gauge', 'flask', 'scale', 'table', 'book', 'users', 'chart', 'bell', 'layers', 'stack', 'pulse'];
// The icons the refreshed kit names: the header, the chips, the toolbar and the kit page.
const REFRESH = ['home', 'clock', 'coin', 'columns', 'filter', 'expand', 'terminal', 'grid', 'search', 'check-circle', 'x-circle', 'dash-circle', 'spinner'];

// A link that leaves the app, a row that opens, a warning, a tool call, tokens, a list's rows and the inbox.
const REBUILD = ['ext', 'arrow', 'warn', 'tool', 'tokens', 'rows', 'inbox'];

// The icons of a trace's page: the step tree's views, Copy link, a peek's way back, a trace.
const WISHED = ['tree', 'timeline', 'graph', 'link', 'clock', 'chevl', 'trace'];
// The icons the sidebar draws as the mock's does: Spend is a dollar sign.
const SIDEBAR = ['dollar'];

// The icons of the pages: a connection, code, JSON, a pointer, what a key may do, the way back, a channel's send,
// a channel, the web, and pause and play.
const PAGES = ['plug', 'code', 'braces', 'cursor', 'shield', 'arrowl', 'send', 'hash', 'globe', 'pause', 'play'];

// A pencil, for what a person changed.
const ASKED = ['pencil'];

// A suite that is no check in a circle (the passed status's look), and an experiment that is no flask (the Evals
// section's).
const EVALS = ['suite', 'experiment'];

describe('icons', () => {
  it('has a suite and an experiment icon of their own, each inside the grid', () => {
    const all = ICONS as Record<string, string>;
    expect(EVALS.filter((n) => !(n in ICONS))).toEqual([]);
    expect(EVALS.filter((n) => (all[n] ?? '').match(/-?\d+(\.\d+)?/g)?.some((x) => Number(x) < -24 || Number(x) > 24))).toEqual([]);
    // A suite is a list of checks, with no circle around one; an experiment is two halves either side of a line.
    expect(all.suite).not.toContain('<circle');
    expect(all.suite).not.toBe(all['check-circle']);
    expect(all.experiment).not.toBe(all.flask);
    expect(all.experiment).not.toBe(all.eval);
  });


  it('has a pencil, inside the grid', () => {
    const all = ICONS as Record<string, string>;
    expect(ASKED.filter((n) => !(n in ICONS))).toEqual([]);
    expect(ASKED.filter((n) => (all[n] ?? '').match(/-?\d+(\.\d+)?/g)?.some((x) => Number(x) < -24 || Number(x) > 24))).toEqual([]);
  });

  it("has the pages' icons, each a drawing on the 24px grid", () => {
    expect(PAGES.filter((n) => !(n in ICONS))).toEqual([]);
    const all = ICONS as Record<string, string>;
    // Every number of a drawing is inside the grid, so no icon is cut by its box.
    const outside = PAGES.filter((n) => (all[n] ?? '').match(/-?\d+(\.\d+)?/g)?.some((x) => Number(x) < -24 || Number(x) > 24));
    expect(outside).toEqual([]);
    // The left arrow is the right arrow turned around.
    expect(all.arrowl).toBe('<path d="M19 12H5M11 6l-6 6 6 6"/>');
  });

  it("has the icons of a trace's page", () => {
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

  it('has a link out, a row that opens, a warning, a tool call, tokens, rows and the inbox', () => {
    expect(REBUILD.filter((n) => !(n in ICONS))).toEqual([]);
  });

  it('draws each icon with strokes only, and no two alike', () => {
    const svgs = Object.values(ICONS) as string[];
    expect(svgs.filter((s) => /fill=|<text|<image/.test(s))).toEqual([]);
    expect(new Set(svgs).size).toBe(svgs.length);
  });
});
