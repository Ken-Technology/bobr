// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { findScreen } from '../../shell/screens';
import { renderWithApp } from '../../test/render';
import { entityHref } from '../../ui/EntityLink';
import { fixtures, target, targetsAnswer } from './fixtures';
import { TARGETS_PATH, type Target } from './targets';
import { PHONE } from '../../lib/usePhone';

const HASH = '#/batch-targets';
const answer = (targets: Target[]): FixtureRoute => ({ method: 'GET', path: TARGETS_PATH, reply: () => ({ body: { targets } }) });
// row is the table row of a target, found by its "vendor@lane" in the table: an open peek is titled with it too.
const row = async (name: string) => (await within(await screen.findByRole('table', { name: 'Targets' })).findByText(name)).closest('tr')!;
// cell is the text of the column headed head in tr. A cell also holds its header as a phone row's label, so
// the value is read from the table's value box; the title cell has none.
// A header with an explanation holds it in the kit's help mark after its word, so the word is read by itself.
const word = (h: Element) => {
  const own = h.cloneNode(true) as Element;
  own.querySelectorAll('.dtbl-help').forEach((m) => m.remove());
  return own.textContent;
};
const cell = (tr: HTMLElement, head: string) => {
  const heads = screen.getAllByRole('columnheader').map(word);
  const i = heads.indexOf(head);
  expect(i, `no column ${head} in ${heads.join(', ')}`).toBeGreaterThanOrEqual(0);
  const td = tr.children[i];
  return (td.querySelector('.dtbl-v') ?? td).textContent ?? '';
};
// names are the targets in the order drawn.
const names = () => screen.getAllByRole('rowheader').map((h) => h.textContent);
// asked is what the route was asked, one query string a request.
const asked = (calls: { path: string; query: URLSearchParams }[]) => calls.filter((c) => c.path === TARGETS_PATH).map((c) => c.query.toString());

describe('batch targets', () => {
  it('shows measured and prior targets', async () => {
    renderWithApp({ routes: fixtures, hash: HASH });
    const a = await row('fake-a@batch');
    expect(cell(a, 'Source')).toBe('Measured');
    expect(cell(a, 'Samples')).toBe('12');
    expect(cell(a, 'p95')).toBe('48\u00a0s');
    expect(cell(a, 'p50')).toBe('31\u00a0s');
    expect(cell(a, 'Row failures')).toBe('3.0%');
    expect(cell(a, 'Cancel')).toBe('1.5 min');
    expect(cell(a, 'In flight')).toBe('2 of 10');
    // Under the count, the kit's Progress: 2 of the 10 batches the target may have in flight.
    const flight = within(a).getByRole('progressbar', { name: 'Batches in flight' });
    expect(flight.className).toBe('prog bt-prog');
    expect([flight.getAttribute('aria-valuenow'), flight.getAttribute('aria-valuemax')]).toEqual(['2', '10']);
    expect((flight.firstElementChild as HTMLElement).style.width).toBe('20%');
    expect(document.querySelector('.bt-bar')).toBeNull();
    expect(cell(a, 'Lane')).toBe('batch');
    // The lane and the source are plain words in the secondary tone: no chip, no dot, no colour of their own.
    expect(within(a).getByText('batch').className).toBe('muted');
    expect(within(a).getByText('Measured').className).toBe('muted');
    expect(document.querySelector('.bt .bt-dot, .bt [class*="lane-"]')).toBeNull();
    expect(cell(a, 'Vendor model')).toBe('a-small-1');
    expect(cell(a, 'Target')).toBe('fake-a@batch');
    // The model is a tag that opens the model.
    expect(within(a).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe(entityHref('model', 'small-1'));
    // A target has no status: the source is a word, not a status mark.
    expect(within(a).queryByRole('img')).toBeNull();
    const b = await row('fake-b@batch');
    expect(cell(b, 'Source')).toBe('Prior');
    expect(cell(b, 'p95')).toBe('24 h');
    // Sorted: model, then batch, flex, sync, then vendor.
    expect(names()).toEqual(['fake-a@batch', 'fake-b@batch', 'fake-a@flex', 'fake-a@sync']);
    expect(screen.getAllByRole('columnheader').map(word))
      .toEqual(['Target', 'Model', 'Vendor model', 'Lane', 'p50', 'p95', 'Cancel', 'Row failures', 'In flight', 'Samples', 'Source']);
    expect(screen.getByText(/A target plans with its priors until it has 10 samples/)).toBeTruthy();
    expect(screen.getByText('4 targets')).toBeTruthy();
    // A header's explanation is the kit's help mark after its name (the column's help), as on Calls and Batch
    // jobs: it opens on focus and on a press too, not under a pointer only.
    const p50 = screen.getAllByRole('columnheader').find((h) => word(h) === 'p50')!.querySelector<HTMLElement>('.dtbl-help .term')!;
    expect(document.getElementById(p50.getAttribute('aria-describedby')!)!.textContent).toBe('Turnaround p50. Batch: from submit to end. Sync and flex: call latency.');
    // A time is the kit's measure chip, the clock and the time, at the right of its column; a rate and a count are plain.
    const a1 = await row('fake-a@batch');
    const heads = screen.getAllByRole('columnheader').map(word);
    for (const head of ['p50', 'p95', 'Cancel']) {
      const td = a1.children[heads.indexOf(head)];
      expect(td.classList.contains('r'), head).toBe(true);
      expect(td.querySelector('.chip svg'), head).toBeTruthy();
    }
    for (const head of ['Row failures', 'Samples']) expect(a1.children[heads.indexOf(head)].querySelector('.chip'), head).toBeNull();
    expect(screen.getByRole('table', { name: 'Targets' }).querySelector('thead [title]')).toBeNull();
    const bar = within(screen.getByRole('toolbar', { name: 'Batch targets' }));
    expect(bar.getByRole('button', { name: 'Columns' })).toBeTruthy();
    expect(bar.getByRole('button', { name: /^Row height/ })).toBeTruthy();
    // The header's one filled button is the one Calls and Traces have.
    expect([...document.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Send a call']);
  });

  it("keeps a target on one line with the columns' own nowrap", async () => {
    renderWithApp({ routes: fixtures, hash: HASH });
    const a = await row('fake-a@batch');
    // The kit's class for a nowrap column, on every cell: no rule of the sheet finds the table by its name.
    expect([...a.children].every((cell) => cell.classList.contains('dtbl-nw'))).toBe(true);
    expect(a.children.length).toBe(11);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/batch-targets.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).not.toMatch(/\[aria-label=[^{]*\{[^}]*white-space:nowrap/);
  });

  it('a filter narrows the loaded targets, in the address, and asks the route nothing', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: HASH });
    await row('fake-b@batch');
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const panel = within(await screen.findByRole('dialog', { name: 'Add filter' }));
    await user.selectOptions(panel.getByRole('combobox', { name: 'Field' }), 'vendor');
    await user.type(panel.getByRole('textbox', { name: 'Value' }), 'fake-b');
    await user.click(panel.getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(window.location.hash).toBe('#/batch-targets?vendor=fake-b'));
    await waitFor(() => expect(names()).toEqual(['fake-b@batch']));
    expect(screen.getByText('1 of 4 targets')).toBeTruthy();
    expect(asked(calls).every((q) => q === '')).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Remove filter: Vendor is fake-b' }));
    expect(window.location.hash).toBe('#/batch-targets');
    await waitFor(() => expect(names()).toHaveLength(4));
  });

  it('a filter typed into the search field becomes a chip', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    await row('fake-b@batch');
    await user.type(screen.getByRole('textbox', { name: 'Search targets' }), 'model:small-1{Enter}');
    await waitFor(() => expect(window.location.hash).toBe('#/batch-targets?model=small-1'));
    expect(screen.getByRole('button', { name: 'Remove filter: Model is small-1' })).toBeTruthy();
    expect((screen.getByRole('textbox', { name: 'Search targets' }) as HTMLInputElement).value).toBe('');
    expect(names()).toHaveLength(4);
  });

  it('the lane and the source are filters too', async () => {
    renderWithApp({ routes: fixtures, hash: `${HASH}?lane=flex` });
    await row('fake-a@flex');
    expect(names()).toEqual(['fake-a@flex']);
    expect(screen.getByRole('button', { name: 'Remove filter: Lane is flex' })).toBeTruthy();
    cleanup();

    renderWithApp({ routes: fixtures, hash: `${HASH}?source=prior` });
    await row('fake-b@batch');
    expect(names()).not.toContain('fake-a@batch');
    expect(screen.getByRole('button', { name: 'Remove filter: Source is Prior' })).toBeTruthy();
  });

  it('an old link with a vendor opens filtered, and a model the server does not know is no error', async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: `${HASH}?vendor=fake-b` });
    await row('fake-b@batch');
    expect(screen.queryByText('fake-a@batch')).toBeNull();
    expect(asked(calls).every((q) => q === '')).toBe(true);
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: Vendor is fake-b' })).toBeTruthy();
    cleanup();

    const { user } = renderWithApp({ routes: fixtures, hash: `${HASH}?model=no-such-model` });
    const box = (await screen.findByText('No targets match')).closest('.empty') as HTMLElement;
    await user.click(within(box).getByRole('button', { name: 'Clear filters' }));
    expect(window.location.hash).toBe('#/batch-targets');
    await row('fake-a@batch');
  });

  it('lights Calls in the sidebar and Batch in the header', async () => {
    renderWithApp({ routes: fixtures, hash: HASH });
    await row('fake-a@batch');
    const links = within(screen.getByRole('navigation', { name: 'Sections' })).getAllByRole('link');
    const current = links.filter((a) => a.getAttribute('aria-current') === 'page');
    const calls = links.find((a) => a.getAttribute('href') === '#/calls');
    expect(calls).toBeDefined();
    expect(current).toEqual([calls]);
    // The Batch tab is the jobs screen's; nav keeps it the current one on this part.
    expect(within(screen.getByRole('navigation', { name: 'Calls' })).getByRole('link', { name: 'Batch' }).getAttribute('aria-current')).toBe('page');
    expect(findScreen('batch-targets')?.nav).toBe('batch');
  });

  it('the scope switch opens the jobs list, and no second row of tabs is left', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    await row('fake-a@batch');
    const scope = within(screen.getByRole('group', { name: 'Scope' }));
    expect(scope.getByRole('button', { name: 'Targets' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.queryByRole('link', { name: 'Jobs' })).toBeNull(); // the sub-tabs row is gone
    await user.click(scope.getByRole('button', { name: 'Jobs' }));
    expect(window.location.hash).toBe('#/batch');
  });

  it('not built', async () => {
    const stub: FixtureRoute = {
      method: 'GET', path: TARGETS_PATH,
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'batch targets is not built yet' } } }),
    };
    renderWithApp({ routes: [stub], hash: HASH });
    // The kit's state: an icon, a title with no period, a sentence and the one filled button.
    const box = (await screen.findByText('Batch targets are not on this server yet')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(box.textContent).toContain('This server does not measure its batch targets yet. The page fills in once it does.');
    const jobs = within(box).getByRole('link', { name: 'Open Batch jobs' });
    expect(jobs.getAttribute('href')).toBe('#/batch');
    expect(jobs.className).toContain('pri');
    expect(screen.queryByText('batch targets is not built yet')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('shows any other error with a retry', async () => {
    const broken: FixtureRoute = {
      method: 'GET', path: TARGETS_PATH,
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'The targets could not be read.' } } }),
    };
    renderWithApp({ routes: [broken], hash: HASH });
    expect(await screen.findByText(/The targets could not be read\./)).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('empty', async () => {
    renderWithApp({ routes: [answer([])], hash: HASH });
    const box = (await screen.findByText('No targets yet')).closest('.empty') as HTMLElement;
    expect(box.textContent).toContain('Targets come from models whose route has flex or batch entries.');
    expect(box.querySelector('.empty-i')).toBeTruthy();
    // The one action is the filled one, in sentence case with the page's own name.
    const models = within(box).getByRole('link', { name: 'Open Models' });
    expect(models.getAttribute('href')).toBe('#/models');
    expect(models.className).toContain('pri');
    expect(box.querySelectorAll('.btn')).toHaveLength(1);
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('the search narrows the targets, stays in the address and is not sent to the server', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: HASH });
    await row('fake-a@batch');
    await user.type(screen.getByRole('textbox', { name: 'Search targets' }), 'FLEX');
    await waitFor(() => expect(window.location.hash).toBe('#/batch-targets?q=FLEX'));
    await waitFor(() => expect(names()).toEqual(['fake-a@flex']));
    expect(asked(calls).every((q) => q === '')).toBe(true);
  });

  it('the columns menu hides a column and remembers it; the target always shows', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    await row('fake-a@batch');
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const samples = await screen.findByRole('checkbox', { name: 'Samples' });
    expect((screen.getByRole('checkbox', { name: 'Target' }) as HTMLInputElement).disabled).toBe(true);
    await user.click(samples);
    expect(screen.queryByRole('columnheader', { name: 'Samples' })).toBeNull();
    expect(localStorage.getItem('bobr-cols:batch-targets')).toContain('samples');
  });

  it('sync and flex rows show no batch numbers', async () => {
    const sync = target('small-1', 'fake-a', 'sync', { latency_p50_ms: 1100, latency_p95_ms: 4200, cancel_s: 0 });
    const flex = target('small-1', 'fake-a', 'flex', { latency_p50_ms: 2400, latency_p95_ms: 9800, row_fail_rate: 0.01, flex_busy_rate: 0.06 });
    // An answer that leaves numbers out shows the table's dash for them.
    const bare = target('small-1', 'fake-c', 'sync');
    const stats = { ...bare.stats } as Record<string, unknown>;
    delete stats.latency_p95_ms;
    delete stats.row_fail_rate;
    renderWithApp({ routes: [answer([sync, flex, { ...bare, stats: stats as Target['stats'] }])], hash: HASH });
    const s = await row('fake-a@sync');
    expect(cell(s, 'Cancel')).toBe(NONE);
    expect(cell(s, 'In flight')).toBe(NONE);
    expect(cell(s, 'p50')).toBe('1.1\u00a0s');
    expect(cell(s, 'p95')).toBe('4.2\u00a0s');
    const f = await row('fake-a@flex');
    // How often the vendor was busy follows the rate on its line: a row is one line.
    expect(cell(f, 'Row failures')).toBe('1.0% · busy 6.0%');
    expect(cell(f, 'Cancel')).toBe(NONE);
    expect(cell(f, 'In flight')).toBe(NONE);
    const c = await row('fake-c@sync');
    expect(cell(c, 'p95')).toBe(NONE);
    expect(cell(c, 'Row failures')).toBe(NONE);
    const text = screen.getByRole('table', { name: 'Targets' }).textContent ?? '';
    expect(text).not.toMatch(/NaN|undefined|null/);
  });

  it('shows no failure rate before the first sample', async () => {
    const fresh = target('small-1', 'fake-b', 'flex', { source: 'prior', samples: 0, row_fail_rate: 0, flex_busy_rate: 0 });
    const measured = target('small-1', 'fake-a', 'flex', { samples: 40, row_fail_rate: 0, flex_busy_rate: 0 });
    renderWithApp({ routes: [answer([fresh, measured])], hash: HASH });
    expect(cell(await row('fake-b@flex'), 'Row failures')).toBe(NONE);
    expect(cell(await row('fake-a@flex'), 'Row failures')).toBe('0% · busy 0%'); // measured: a real 0%
  });

  it('keeps the Row failures column on a new server, where no target has a sample yet', async () => {
    const fresh = (vendor: string, lane: 'batch' | 'flex') => target('small-1', vendor, lane, { source: 'prior', samples: 0, row_fail_rate: 0, flex_busy_rate: 0 });
    renderWithApp({ routes: [answer([fresh('fake-a', 'batch'), fresh('fake-b', 'flex')])], hash: HASH });
    await row('fake-a@batch');
    expect(screen.getAllByRole('columnheader').map(word)).toContain('Row failures');
    expect(cell(await row('fake-a@batch'), 'Row failures')).toBe(NONE);
    expect(cell(await row('fake-b@flex'), 'Row failures')).toBe(NONE);
  });

  it('hides a column no target carries a number for', async () => {
    const bare = (t: Target): Target => {
      const stats = { ...t.stats } as Record<string, unknown>;
      delete stats.cancel_s;
      return { ...t, stats: stats as Target['stats'] };
    };
    renderWithApp({ routes: [answer([bare(target('small-1', 'fake-a', 'batch')), bare(target('small-1', 'fake-a', 'sync'))])], hash: HASH });
    await row('fake-a@batch');
    const heads = screen.getAllByRole('columnheader').map(word);
    expect(heads).not.toContain('Cancel');
    expect(heads).toContain('p95');
  });

  it('says it is loading until the answer comes', async () => {
    // send is set when the request reaches the route, which can be after the screen first says loading.
    let send: (() => void) | undefined;
    const held: FixtureRoute = {
      method: 'GET', path: TARGETS_PATH,
      reply: () => new Promise((resolve) => { send = () => resolve({ body: { targets: [target('small-1', 'fake-a', 'batch')] } }); }),
    };
    renderWithApp({ routes: [held], hash: HASH });
    expect(await screen.findByRole('status', { name: 'Loading targets' })).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
    await waitFor(() => expect(send).toBeDefined());
    send!();
    await row('fake-a@batch');
    expect(screen.queryByRole('status', { name: 'Loading targets' })).toBeNull();
  });

  it('the demo answers a measured fake-a@batch', () => {
    const a = targetsAnswer(new URLSearchParams('model=small-1')).targets.find((t) => t.target.vendor === 'fake-a' && t.target.lane === 'batch');
    expect(a?.stats.source).toBe('measured');
  });
});

// facts are a peek's lines, each name with its value.
const facts = (peek: HTMLElement) =>
  Object.fromEntries([...peek.querySelectorAll('dl.kv > dt')].map((dt) => [dt.textContent, dt.nextElementSibling!.textContent]));
const PEEK_A = '#/batch-targets?peek=small-1+fake-a+batch+a-small-1+1';

describe('a batch target beside the list', () => {
  it('opens from its row, in the address, with every number of the target', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const a = await row('fake-a@batch');
    const steps = window.history.length;
    await user.click(within(a).getByRole('link', { name: 'fake-a@batch' }));
    expect(window.location.hash).toBe(PEEK_A);
    expect(window.history.length).toBe(steps + 1);
    const peek = await screen.findByRole('complementary', { name: 'fake-a@batch' });
    expect(facts(peek)).toEqual({
      Model: 'small-1', Vendor: 'fake-a', 'Vendor model': 'a-small-1', Lane: 'batch', Tier: '1', Source: 'Measured', Samples: '12',
      'Turnaround p50': '31\u00a0s', 'Turnaround p95': '48\u00a0s', Cancel: '1.5 min', 'Row failures': '3.0%', 'In flight': '2 of 10',
    });
    // The model and the vendor open their pages; the row of the open target is the marked one.
    expect(within(peek).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe(entityHref('model', 'small-1'));
    expect(within(peek).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe(entityHref('vendor', 'fake-a'));
    expect((await row('fake-a@batch')).getAttribute('aria-current')).toBe('true');
    expect(within(peek).getByText('1 of 4')).toBeTruthy();
    expect(within(peek).getByText(/A target plans with its priors until it has 10 samples/)).toBeTruthy();
  });

  it('shows a sync or flex target its own numbers, and nothing a lane does not have', async () => {
    renderWithApp({ routes: fixtures, hash: '#/batch-targets?peek=small-1+fake-a+flex+a-small-1+0' });
    const peek = await screen.findByRole('complementary', { name: 'fake-a@flex' });
    expect(facts(peek)).toEqual({
      Model: 'small-1', Vendor: 'fake-a', 'Vendor model': 'a-small-1', Lane: 'flex', Tier: '0', Source: 'Measured', Samples: '340',
      'Latency p50': '2.4\u00a0s', 'Latency p95': '9.8\u00a0s', 'Row failures': '1.0%', 'Vendor busy': '6.0%',
    });
    expect(peek.textContent).not.toMatch(/NaN|undefined|null/);
  });

  it('walks the targets shown with Previous and Next in place of the address, and Escape goes back to the list', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: PEEK_A });
    const peek = await screen.findByRole('complementary', { name: 'fake-a@batch' });
    expect(within(peek).getByRole('button', { name: 'Previous' }).hasAttribute('disabled')).toBe(true);
    const steps = window.history.length;
    await user.click(within(peek).getByRole('button', { name: 'Next' }));
    expect(window.location.hash).toBe('#/batch-targets?peek=small-1+fake-b+batch+b-small-1+1');
    expect(window.history.length).toBe(steps);
    const next = await screen.findByRole('complementary', { name: 'fake-b@batch' });
    expect(within(next).getByText('2 of 4')).toBeTruthy();
    expect(facts(next).Source).toBe('Prior');
    await user.keyboard('{Escape}');
    expect(window.location.hash).toBe(HASH);
    expect(document.querySelector('.peek')).toBeNull();
  });

  it('stays open through a filter, and keeps the filter when it closes', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: `${HASH}?lane=batch&peek=small-1+fake-b+batch+b-small-1+1` });
    const peek = await screen.findByRole('complementary', { name: 'fake-b@batch' });
    expect(within(peek).getByText('2 of 2')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Remove filter: Lane is batch' }));
    await waitFor(() => expect(new URLSearchParams(window.location.hash.split('?')[1]).get('lane')).toBeNull());
    expect(new URLSearchParams(window.location.hash.split('?')[1]).get('peek')).toBe('small-1 fake-b batch b-small-1 1');
    expect(within(await screen.findByRole('complementary', { name: 'fake-b@batch' })).getByText('2 of 4')).toBeTruthy();
    cleanup();

    const again = renderWithApp({ routes: fixtures, hash: `${HASH}?lane=batch&peek=small-1+fake-b+batch+b-small-1+1` });
    await again.user.click(within(await screen.findByRole('complementary', { name: 'fake-b@batch' })).getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe(`${HASH}?lane=batch`);
  });

  it('copies its link and says so', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: PEEK_A });
    const peek = await screen.findByRole('complementary', { name: 'fake-a@batch' });
    await user.click(within(peek).getByRole('button', { name: 'Copy link' }));
    expect(await navigator.clipboard.readText()).toBe(location.href);
    // The peek says it, once, in its own words: the screen writes no toast for it.
    expect(await screen.findByText('Copied the link.')).toBeTruthy();
    expect(document.querySelectorAll('.toast')).toHaveLength(1);
  });

  it('an address that names no target says so, with the way back', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: `${HASH}?peek=small-1+fake-z+batch+z-small-1+0` });
    const peek = await screen.findByRole('complementary', { name: 'Batch target' });
    const box = within(peek).getByText('No batch target at this address').closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(box.textContent).toContain('The address names a target this server does not list.');
    expect(within(peek).queryByRole('button', { name: 'Copy link' })).toBeNull();
    const back = within(box).getByRole('link', { name: 'Back to Batch targets' });
    expect(back.className).toContain('pri');
    await user.click(back);
    expect(window.location.hash).toBe(HASH);
    await row('fake-a@batch');
  });
});

describe('batch targets on a phone', () => {
  // phone makes the window a phone's width.
  const phone = () =>
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === PHONE, addEventListener: () => {}, removeEventListener: () => {} }));
  afterEach(() => vi.unstubAllGlobals());

  it('keeps the one table, which the kit draws as two-line rows', async () => {
    phone();
    renderWithApp({ routes: fixtures, hash: HASH });
    const table = await screen.findByRole('table', { name: 'Targets' });
    expect(screen.queryByRole('list', { name: 'Targets' })).toBeNull();
    // Sorted as on a wide screen: model, then batch, flex, sync, then vendor.
    expect(names()).toEqual(['fake-a@batch', 'fake-b@batch', 'fake-a@flex', 'fake-a@sync']);
    // The row holds the name and the source, then Model, p50, p95 and Row failures; the rest wait for a wider screen.
    expect([...table.querySelectorAll('thead th.hide-phone')].map(word)).toEqual(['Vendor model', 'Lane', 'Cancel', 'In flight', 'Samples']);
    expect(screen.getByText(/A target plans with its priors until it has 10 samples/)).toBeTruthy();
  });

  it('opens a target with what the two-line row leaves out', async () => {
    phone();
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    await user.click(within(await row('fake-a@batch')).getByRole('link', { name: 'fake-a@batch' }));
    const peek = await screen.findByRole('complementary', { name: 'fake-a@batch' });
    expect(facts(peek)).toMatchObject({ 'Vendor model': 'a-small-1', Lane: 'batch', Cancel: '1.5 min', 'In flight': '2 of 10', Samples: '12' });
  });
});
