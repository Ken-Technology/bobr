// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { allScreens, findScreen, type NavEntry, navEntries, type ScreenDef } from './screens';

// clashes names every pair of entries that share a value of key, so a screen that picks a taken
// order or path sees which entry already holds it.
function clashes(entries: NavEntry[], key: 'order' | 'path'): string[] {
  const out: string[] = [];
  entries.forEach((a, i) =>
    entries.slice(i + 1).forEach((b) => {
      if (a[key] === b[key]) out.push(`${a.label} (#/${a.path}) and ${b.label} (#/${b.path}) both have ${key} ${a[key]}`);
    }),
  );
  return out;
}

const entry = (path: string, label: string, order: number): NavEntry => ({ path, label, icon: 'spend', order });

// lostHighlights names every screen whose nav is neither an entry's path nor settings, the fixed
// link the shell adds: a typo there loses the sidebar's highlight with no error.
function lostHighlights(screens: ScreenDef[], entries: NavEntry[]): string[] {
  const paths = new Set([...entries.map((e) => e.path), 'settings']);
  return screens.filter((s) => s.nav !== undefined && !paths.has(s.nav)).map((s) => `#/${s.path} highlights ${s.nav}, which no entry has`);
}

describe('nav entries', () => {
  it('give every entry its own order', () => {
    expect(clashes(navEntries, 'order')).toEqual([]);
  });

  it('give every entry its own path, and each path has a screen', () => {
    expect(clashes(navEntries, 'path')).toEqual([]);
    expect(navEntries.filter((e) => !findScreen(e.path)).map((e) => `${e.label} (#/${e.path}) has no screen`)).toEqual([]);
  });

  it('let a screen highlight only an entry that exists, or settings', () => {
    expect(lostHighlights(allScreens, navEntries)).toEqual([]);
    const screen = (path: string, nav?: string): ScreenDef => ({ path, nav, render: () => null });
    const list = [screen('drift', 'vendors'), screen('budget', 'budgest'), screen('settings-x', 'settings'), screen('calls')];
    expect(lostHighlights(list, [entry('vendors', 'Vendors', 40)])).toEqual(['#/budget highlights budgest, which no entry has']);
  });

  it('put at most four entries on the phone bar', () => {
    const bar = navEntries.filter((e) => e.bar).map((e) => e.label);
    expect(bar.length, `on the phone bar: ${bar.join(', ')}`).toBeLessThanOrEqual(4);
  });

  it('are sorted by order', () => {
    expect(navEntries.map((e) => e.order)).toEqual(navEntries.map((e) => e.order).sort((a, b) => a - b));
  });

  it('hold the foundation screens', () => {
    expect(navEntries.map((e) => [e.path, e.label, e.icon, e.order, !!e.bar])).toEqual(
      expect.arrayContaining([
        ['spend', 'Spend', 'spend', 10, true],
        ['operations', 'Operations', 'ops', 20, true],
        ['models', 'Models', 'model', 30, true],
        ['vendors', 'Vendors', 'vendor', 40, false],
        ['calls', 'Calls', 'calls', 50, true],
      ]),
    );
    expect(navEntries.some((e) => e.path === 'settings')).toBe(false);
  });

  it('name both entries of a clash', () => {
    const list = [entry('spend', 'Spend', 10), entry('budgets', 'Budgets', 10), entry('spend', 'Cache', 60)];
    expect(clashes(list, 'order')).toEqual(['Spend (#/spend) and Budgets (#/budgets) both have order 10']);
    expect(clashes(list, 'path')).toEqual(['Spend (#/spend) and Cache (#/spend) both have path spend']);
  });
});
