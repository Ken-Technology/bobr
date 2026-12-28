// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The empty-state guard over every list of the app. It draws the whole app on the demo's fixtures with
// ?fixture=empty (a project with nothing in it), opens every tab of the sidebar and of Settings and every part a
// tab has (ROUTES), and reads what stands where the rows would be. Each list says it with the kit's EmptyState (or
// ListBody's): a title, one sentence, and exactly one filled or outline button, with at most one quiet link beside
// it. No page says "Nothing to show.", and no table is left to its own fallback, a bare "No <label>"
// (ui/DataTable.tsx, emptyLine), or to a plain line of text.
//
// A new tab is covered when it joins shell/sections.ts. A new part of a tab adds its address to PARTS: a part that
// is a link of the page's own tabs and is missing there fails a test of its own. A route that cannot follow the
// rule has a line in NO_LIST, NEXT_STEP or WAIVED that says why, and a line of text that is no empty list has one
// in RESULT_LINES.
import { describe, expect, it } from 'vitest';
import type { FixtureRoute } from '../fixtures/transport';
import { ALL_SECTIONS } from '../shell/sections';
import { renderSettled } from './render';

// The demo's fixtures, in the order `pnpm demo` loads them (src/fixtures/install.ts).
const DEMO: FixtureRoute[] = Object.values(import.meta.glob<{ fixtures?: FixtureRoute[] }>('../screens/*/fixtures.ts', { eager: true }))
  .flatMap((m) => m.fixtures ?? []);

// TABS is every tab of the sidebar's sections and of Settings.
const TABS = ALL_SECTIONS.flatMap((s) => s.tabs.map((t) => `#/${t.path}`));

// PARTS are the lists a tab holds beside its first one: the other side of a switch, a sub-tab, another breakdown.
const PARTS = [
  '#/inbox?state=auto_applied', '#/inbox?state=dismissed',
  '#/agents?show=revoked', '#/keys?show=revoked',
  '#/prompt-variables',
  '#/families', '#/review',
  '#/calls?outcome=failed',
  '#/traces/sessions', '#/traces/users',
  '#/batch-targets',
  '#/prompt-cache',
  '#/dashboards/cost-and-tokens', '#/dashboards/latency', '#/dashboards/errors', '#/dashboards/vendors', '#/dashboards/cache', '#/dashboards/agents',
  '#/spend?by=operation', '#/spend?by=model',
  '#/history?actor=upstream',
  '#/observability/ingest',
];

export const ROUTES = [...TABS, ...PARTS];

// NO_LIST is route -> why it has no list to empty. Such a page still says no "Nothing to show." and leaves no table
// bare.
export const NO_LIST: Record<string, string> = {
  '#/settings': "the project's settings are one object, drawn as a form of its values",
  '#/observability/ingest': 'the addresses and headers to send spans to, to copy',
};

// NEXT_STEP is route -> why its empty state has a quiet link in place of the button: the page already draws the
// action as the next step of a get-started row, and a second button for the same step would be a second filled one.
// No page is one now: Home's block under the tiles offers the row's next step, in the step's words, as an outline
// button beside the link to the written quickstart, as every other empty state offers its one action, and the
// filled step stays the row's.
export const NEXT_STEP: Record<string, string> = {};

// WAIVED is route -> the parts of the rule it does not meet yet, and why. The rest of the rule still holds there.
export const WAIVED: Record<string, { parts: Part[]; why: string }> = {
  '#/tenants': { parts: ['button'], why: 'Spend > Tenants is being rebuilt, and its empty state with it: drop this line when its list offers one action' },
};

type Part = 'title' | 'sentence' | 'button';

// RESULT_LINES is a line -> why it is no empty list: it is a check's answer, and the good one, so it asks for
// nothing.
export const RESULT_LINES: Record<string, string> = {
  'No unknown operation in the newest ingested calls.': 'Settings > Observability > Ingest: every ingested call named an operation the project has',
};

// A filled or an outline button, as the kit's Button draws one (a ghost one is neither).
const BUTTON = '.btn.pri, .btn.out';
// A line that says a list is empty in plain text: "No changes yet.", "No vendors yet.", "Nothing here".
const BARE_LINE = /^(No|Nothing|None)\b[^.]*\.?$/;

const text = (el: Element | null | undefined): string => (el?.textContent ?? '').trim();

// problems is what the drawn page does wrong, one line each. seen collects the RESULT_LINES it met.
function problems(route: string, seen: Set<string>): string[] {
  const main = document.querySelector('main');
  if (!main) return ['the page drew no main'];
  const found: string[] = [];
  const waived = WAIVED[route]?.parts ?? [];
  if (document.body.textContent?.includes('Nothing to show.')) found.push('says "Nothing to show."');
  if (document.querySelectorAll('.btn.pri').length > 1) found.push('has more than one filled button');

  // A table with no rows that draws anything but an empty state in their place.
  for (const row of main.querySelectorAll('tr.dtbl-empty')) {
    if (!row.querySelector('.empty')) found.push(`a table says only "${text(row)}"`);
  }
  // A line of text that stands in for an empty state.
  for (const el of main.querySelectorAll('p, td, li')) {
    if (el.closest('.empty') || el.querySelector('.empty') || !BARE_LINE.test(text(el))) continue;
    if (text(el) in RESULT_LINES) seen.add(text(el));
    else found.push(`a plain line says "${text(el)}"`);
  }

  const empties = [...main.querySelectorAll('.empty')];
  if (!(route in NO_LIST) && empties.length === 0) found.push('shows no empty state');
  for (const empty of empties) {
    const title = text(empty.querySelector('.empty-t'));
    const name = `the empty state "${title}"`;
    if (!title && !waived.includes('title')) found.push('an empty state has no title');
    if (!text(empty.querySelector('.empty-b')) && !waived.includes('sentence')) found.push(`${name} has no sentence`);
    const buttons = empty.querySelectorAll(BUTTON).length;
    const links = empty.querySelectorAll('.empty-a .qlink').length;
    if (route in NEXT_STEP) {
      if (!main.querySelector('.cl .stepc.next')) found.push('draws no next step in a get-started row');
      if (buttons !== 0 || links !== 1) found.push(`${name} has ${buttons} buttons and ${links} quiet links, not the one quiet link`);
    } else {
      if (buttons !== 1 && !waived.includes('button')) found.push(`${name} has ${buttons} filled or outline buttons, not one`);
      if (links > 1) found.push(`${name} has ${links} quiet links`);
    }
  }
  return found;
}

// The page's own tabs that are links: the row under its header. The breadcrumbs and the section's tabs lead to
// other tabs, which TABS holds.
const tabLinks = (): string[] => [...document.querySelectorAll('main nav a[href^="#/"], main [role="navigation"] a[href^="#/"]')].map((a) => a.getAttribute('href')!);

describe('every list of the app, emptied', () => {
  const linked = new Set<string>();
  const seen = new Set<string>();

  it.each(ROUTES)('%s says so with a title, a sentence and one action', async (route) => {
    await renderSettled({ routes: DEMO, hash: route, search: '?fixture=empty' });
    for (const to of tabLinks()) linked.add(to);
    expect(problems(route, seen), `${route}, emptied (?fixture=empty${route})`).toEqual([]);
  });

  it('opens every part a page links in its own tabs', () => {
    // The part a tab opens on has the tab's own address in some pages and a longer one in others.
    expect([...linked].filter((to) => !ROUTES.includes(to)), 'Add these addresses to PARTS.').toEqual([]);
  });

  it('allows only the lines a page still says', () => {
    expect(Object.keys(RESULT_LINES).filter((line) => !seen.has(line)), 'No page says these lines any more: remove them from RESULT_LINES.').toEqual([]);
  });

  it('exempts only routes it opens, each once', () => {
    const named = [...Object.keys(NO_LIST), ...Object.keys(NEXT_STEP), ...Object.keys(WAIVED)];
    expect(named.filter((r) => !ROUTES.includes(r)), 'These routes are not opened: remove their line.').toEqual([]);
    expect(named.filter((r, i) => named.indexOf(r) !== i)).toEqual([]);
  });
});
