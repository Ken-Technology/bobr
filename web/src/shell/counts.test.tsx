// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import { changeSetFixtures } from '../fixtures/changeSets';
import { renameFixtures } from '../fixtures/renames';
import { secretFixtures } from '../fixtures/secrets';
import { thinkingFixtures } from '../fixtures/thinking';
import type { FixtureRoute } from '../fixtures/transport';
import { renderSettled, renderWithApp } from '../test/render';
import { PAGE, STREAM, TAB_COUNTS } from './counts';
import { navigate } from './route';
import { SECTIONS } from './sections';

// The demo's routes, as fixtures mode installs them (fixtures/install.ts): every screen's own, so each page here is
// the real one over the demo's project.
const modules = import.meta.glob<{ fixtures?: FixtureRoute[] }>('../screens/*/fixtures.ts', { eager: true });
const demo = (): FixtureRoute[] => [
  ...changeSetFixtures, ...renameFixtures, ...Object.values(modules).flatMap((m) => m.fixtures ?? []), ...thinkingFixtures(), ...secretFixtures(),
];

// RULE is the rule, a section a line: the tabs whose page is a list of things people set up, which say how many
// there are, and Runs, which counts the runs its list has loaded. Every other tab is over a stream (calls, traces,
// a dashboard, an overview) and says none.
const RULE: [string, string[]][] = [
  ['Home', []],
  ['Inbox', []],
  ['Agents', ['Agents', 'API keys', 'People']],
  ['Operations', ['Operations', 'Prompts', 'Experiments']],
  ['Models', ['Models', 'Vendors', 'Catalog', 'Families', 'Review']],
  ['Calls', []],
  ['Monitoring', ['Alerts']],
  ['Evals', ['Runs', 'Suites', 'Judges', 'Label queues', 'Datasets']],
  // Tenants lists things too, and has no number: see "has no number on Tenants" below.
  ['Spend', ['Budgets']],
];

// The first page of a file loads every screen and its fixtures, slowly when the whole suite runs beside it.
const WAIT = 30_000;
const SLOW = 90_000;

const hasCount = (path: string) => TAB_COUNTS[path] !== STREAM;
// row is the section's tabs as the header draws them: each tab's label, and its number when it has one.
const row = (section: string): [string, string | undefined][] =>
  within(screen.getByRole('navigation', { name: section })).getAllByRole('link').map((a) => {
    const n = a.querySelector('.n');
    return [(a.firstChild?.textContent ?? '').trim(), n?.textContent ?? undefined];
  });
const paths = (calls: { path: string }[], path: string) => calls.filter((c) => c.path === path).length;

describe('the count on a tab', () => {
  it('is decided for every tab of every section: a new tab says whether it lists things or is a stream', () => {
    // A tab missing here has no line in TAB_COUNTS (shell/counts.tsx): add one, a count or STREAM.
    expect(Object.keys(TAB_COUNTS)).toEqual(SECTIONS.flatMap((s) => s.tabs.map((t) => t.path)));
  });

  it('is on the tabs that list things people set up, and on no tab over a stream', () => {
    expect(SECTIONS.map((s) => [s.label, s.tabs.filter((t) => hasCount(t.path)).map((t) => t.label)])).toEqual(RULE);
  });

  it('is read by the shell, but for the three tabs of Agents, which are one list that tells all three', () => {
    expect(Object.entries(TAB_COUNTS).filter(([, c]) => c === PAGE).map(([tab]) => tab)).toEqual(['agents', 'keys', 'people']);
  });

  // One test a section with tabs: every tab of the section is opened, as the real page over the demo's project.
  it.each(SECTIONS.filter((s) => s.tabs.length > 1).map((s) => [s.label, s] as const))(
    'shows on every tab of %s the same numbers: one on each tab that lists things, none on a stream',
    async (_label, section) => {
      let first: [string, string | undefined][] | undefined;
      for (const tab of section.tabs) {
        renderWithApp({ routes: demo(), hash: `#/${tab.path}` });
        await waitFor(() => {
          const drawn = row(section.label);
          expect(drawn.map(([label]) => label)).toEqual(section.tabs.map((t) => t.label));
          // The demo's project has some of everything: a tab that lists things has its number, others have none.
          expect(drawn.map(([label, n]) => [label, n !== undefined])).toEqual(section.tabs.map((t) => [t.label, hasCount(t.path)]));
        }, { timeout: WAIT });
        const drawn = row(section.label);
        for (const [, n] of drawn) if (n !== undefined) expect(Number(n.replace(/,/g, ''))).toBeGreaterThan(0);
        // The same numbers whichever tab is open.
        first ??= drawn;
        expect([tab.label, drawn]).toEqual([tab.label, first]);
        cleanup();
      }
    },
    SLOW * 2,
  );

  // GET /admin/v1/eval/runs answers a page and a cursor, with no total: while a page follows the one the shell read,
  // the number is how many runs there are at least, and the tab says so.
  it('says "50+" on Runs, on every tab of Evals, while the runs it read are not all of them', async () => {
    const run = (i: number) => ({ id: `run-${String(i).padStart(3, '0')}`, kind: 'run', status: 'done', suite: 'support-smoke', operation: 'support.reply', created_at: '2026-11-23T12:00:00Z' });
    const runs = (n: number, next?: string): FixtureRoute => ({
      method: 'GET', path: '/admin/v1/eval/runs', reply: () => ({ body: { runs: Array.from({ length: n }, (_, i) => run(i + 1)), next_cursor: next } }),
    });
    const tab = () => within(screen.getByRole('navigation', { name: 'Evals' })).getByRole('link', { name: /^Runs/ });
    renderWithApp({ routes: [runs(50, 'run-050'), ...demo()], hash: '#/suites' });
    await waitFor(() => expect(tab().querySelector('.n')).toBeTruthy(), { timeout: WAIT });
    // What is drawn is "50+", and what is read is the words for it.
    expect(tab().querySelector('.n [aria-hidden="true"]')!.textContent).toBe('50+');
    expect(within(screen.getByRole('navigation', { name: 'Evals' })).getByRole('link', { name: 'Runs 50 or more' })).toBe(tab());
    // The other tabs' numbers are exact, as they were.
    expect(screen.getByRole('navigation', { name: 'Evals' }).querySelectorAll('.n .sr')).toHaveLength(1);
    cleanup();
    // A first page that is the last one is the whole number.
    renderWithApp({ routes: [runs(50), ...demo()], hash: '#/suites' });
    await waitFor(() => expect(tab().querySelector('.n')).toBeTruthy(), { timeout: WAIT });
    expect(tab().innerHTML).toBe('Runs <span class="n">50</span>');
  }, SLOW);

  it('is not drawn in a project with nothing in it: no tab says 0', async () => {
    for (const [tab, section, list] of [['agents', 'Agents', '/admin/v1/keys'], ['budgets', 'Spend', '/admin/v1/budgets'], ['dashboards', 'Monitoring', '/admin/v1/alerts']]) {
      const { calls } = await renderSettled({ routes: demo(), search: 'fixture=empty', hash: `#/${tab}` });
      await waitFor(() => expect(paths(calls, list)).toBeGreaterThan(0));
      await act(async () => {});
      expect(row(section).map(([, n]) => n)).toEqual(row(section).map(() => undefined));
      cleanup();
    }
  }, SLOW);

  it("comes from the list the page reads, which is read once, and from the shell's read of each other tab's list", async () => {
    const { calls } = renderWithApp({ routes: demo(), hash: '#/budgets' });
    await waitFor(() => expect(row('Spend').map(([, n]) => n !== undefined)).toEqual([false, true, false]), { timeout: WAIT });
    // The shell reads no list the page reads for itself.
    expect(paths(calls, '/admin/v1/budgets')).toBe(1);
    cleanup();
    // On another tab of the section the shell reads the list for the number, through the cache the screens share.
    const overview = renderWithApp({ routes: demo(), hash: '#/spend' });
    await waitFor(() => expect(row('Spend').map(([, n]) => n !== undefined)).toEqual([false, true, false]), { timeout: WAIT });
    expect(paths(overview.calls, '/admin/v1/budgets')).toBe(1);
  }, SLOW);

  it('stays while the person moves to the next tab, and is read again there', async () => {
    const { calls } = renderWithApp({ routes: demo(), hash: '#/budgets' });
    await waitFor(() => expect(row('Spend').map(([, n]) => n !== undefined)).toEqual([false, true, false]), { timeout: WAIT });
    const before = row('Spend');
    const budgets = paths(calls, '/admin/v1/budgets');
    act(() => navigate('#/spend'));
    // The next tab's first draw has the number: it does not blink while its page loads.
    await waitFor(() => expect(screen.getByRole('link', { name: 'Overview', current: 'page' })).toBeTruthy());
    expect(row('Spend')).toEqual(before);
    // Budgets is closed now, so the shell reads it.
    await waitFor(() => expect(paths(calls, '/admin/v1/budgets')).toBeGreaterThan(budgets));
    await act(async () => {});
    expect(row('Spend')).toEqual(before);
  }, SLOW);

  // Review counts what waits for a decision, as the Inbox's badge counts its own. The number is the queue's own
  // Open list, GET /admin/v1/catalog/review?status=open, which the server bounds (it lists at most 500 items), so
  // it is one request on the other tabs of Models, through the cache the screens share. On Review itself the page
  // tells the number its Show switch has, and the shell reads nothing. The inbox's read, which the shell makes
  // Evals > Runs stays without a number: its list is a stream of runs, not things a person set up.
  it("counts the review queue's open items on every tab of Models, and says what the page's own switch says", async () => {
    const reads = (calls: { path: string; query: URLSearchParams }[]) => calls.filter((c) => c.path === '/admin/v1/catalog/review');
    const on = () => within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { pressed: true }).textContent ?? '';
    const models = renderWithApp({ routes: demo(), hash: '#/models' });
    await waitFor(() => expect(row('Models').at(-1)![1]).toBeDefined(), { timeout: WAIT });
    const [, onModels] = row('Models').at(-1)!;
    expect(reads(models.calls).map((c) => c.query.toString())).toEqual(['status=open']);
    cleanup();
    const review = renderWithApp({ routes: demo(), hash: '#/review' });
    await screen.findByRole('group', { name: 'Show' }, { timeout: WAIT });
    await waitFor(() => expect(on()).toMatch(/^Open \d+$/), { timeout: WAIT });
    const open = on().replace('Open ', '');
    await waitFor(() => expect(row('Models').at(-1)).toEqual(['Review', open]));
    expect(onModels).toBe(open);
    // The page read its list once, and the shell did not read it again for the tab.
    await act(async () => {});
    expect(reads(review.calls)).toHaveLength(1);
    // Every item is listed under All; the tab still counts the open ones.
    act(() => navigate('#/review?status=all'));
    await waitFor(() => expect(on()).toMatch(/^All \d+$/), { timeout: WAIT });
    expect(row('Models').at(-1)).toEqual(['Review', open]);
  }, SLOW);

  // The queue opened for one source (#/review?source=demo, from a held source's inbox item) lists that source's
  // items, so it does not know how many are open in all. It then leaves the tab to the shell (useTabCount's skip),
  // which reads the number as it does on the other tabs of Models. Claiming the tab and telling nothing left it
  // with no number there, and a decision made there left the number it had before.
  it('counts the whole queue on the Review tab while the queue shows one source, and again after a decision there', async () => {
    const reads = (calls: { path: string; method: string; query: URLSearchParams }[]) =>
      calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/catalog/review').map((c) => c.query.toString()).sort();
    renderWithApp({ routes: demo(), hash: '#/models' });
    await waitFor(() => expect(row('Models').at(-1)![1]).toBeDefined(), { timeout: WAIT });
    const [, onModels] = row('Models').at(-1)!;
    cleanup();
    const { calls, user } = renderWithApp({ routes: demo(), hash: '#/review?source=demo' });
    await screen.findByRole('group', { name: 'Show' }, { timeout: WAIT });
    await waitFor(() => expect(row('Models').at(-1)).toEqual(['Review', onModels]), { timeout: WAIT });
    // Two reads, each once: the page's, of its source, and the shell's, of the whole queue.
    await act(async () => {});
    expect(reads(calls)).toEqual(['status=open', 'status=open&source=demo']);
    // The source's items are fewer than the queue's: the tab does not say the page's number.
    const shown = within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { pressed: true }).textContent ?? '';
    expect(Number(shown.replace('Open ', ''))).toBeLessThan(Number(onModels));
    // A decision made here changes how many are open: the shell reads the number again.
    await user.click(screen.getAllByRole('button', { name: /^(Keep the current price|Reject the change)$/ })[0]);
    await user.click(document.querySelector<HTMLElement>('.rv-form .btn.pri')!);
    await waitFor(() => expect(Number(row('Models').at(-1)![1])).toBeLessThan(Number(onModels)), { timeout: WAIT });
    expect(reads(calls).filter((q) => q === 'status=open').length).toBeGreaterThan(1);
  }, SLOW);

  // Why Tenants says no number. Its list is every tenant with spend in the last 30 days, a live key, a pick or a
  // quota (screens/tenants summarize), and no request the server bounds holds that: the spend report and the
  // quotas leave out a tenant that has only a key or a pick, and the keys and the picks come a page of 500 at a
  // time, up to 20 pages each. A number on the tab cost up to 40 requests on every visit to Spend or Budgets, and
  // again on each move between them, to draw one figure. So the tab has none, on every tab of the section, as a
  // tab over a stream has none; the Tenants list says how many there are at its foot.
  it('has no number on Tenants, so no tab of Spend pages through every tenant key and every pick to draw one', async () => {
    expect(TAB_COUNTS.tenants).toBe(STREAM);
    const { calls } = renderWithApp({ routes: demo(), hash: '#/spend' });
    await waitFor(() => expect(row('Spend').map(([, n]) => n !== undefined)).toEqual([false, true, false]), { timeout: WAIT });
    act(() => navigate('#/budgets'));
    await waitFor(() => expect(screen.getByRole('link', { name: /^Budgets/, current: 'page' })).toBeTruthy());
    await waitFor(() => expect(paths(calls, '/admin/v1/budgets')).toBeGreaterThan(1));
    act(() => navigate('#/spend'));
    await waitFor(() => expect(screen.getByRole('link', { name: 'Overview', current: 'page' })).toBeTruthy());
    await act(async () => {});
    expect(paths(calls, '/admin/v1/tenant-keys')).toBe(0);
    expect(paths(calls, '/admin/v1/picks')).toBe(0);
    expect(row('Spend')[2]).toEqual(['Tenants', undefined]);
    // The Tenants page reads them, for its rows, and its tab has no number either: the same on every tab.
    act(() => navigate('#/tenants'));
    const table = await screen.findByRole('table', { name: 'Tenants' }, { timeout: WAIT });
    await waitFor(() => expect(within(table.closest('.lbody') as HTMLElement).getByRole('status').textContent).toMatch(/^\d+ tenants$/));
    expect(paths(calls, '/admin/v1/tenant-keys')).toBeGreaterThan(0);
    expect(row('Spend')).toEqual([['Overview', undefined], ['Budgets', expect.any(String)], ['Tenants', undefined]]);
  }, SLOW);

  it("reads nothing on an object's page, which draws no tabs", async () => {
    const { calls } = await renderSettled({ routes: demo(), hash: '#/budget/support' });
    await act(async () => {});
    expect(paths(calls, '/admin/v1/tenant-keys')).toBe(0);
    expect(paths(calls, '/admin/v1/picks')).toBe(0);
  });
});
