// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { findScreen } from '../../shell/screens';
import { renderWithApp } from '../../test/render';
import { fixtures, target, targetsAnswer } from './fixtures';
import { TARGETS_PATH, type Target } from './targets';
import { PHONE } from '../../lib/usePhone';

const HASH = '#/batch-targets';
const answer = (targets: Target[]): FixtureRoute => ({ method: 'GET', path: TARGETS_PATH, reply: () => ({ body: { targets } }) });
// row is the table row of a target, found by its "vendor@lane".
const row = async (name: string) => (await screen.findByText(name)).closest('tr')!;
const cells = (tr: HTMLElement) => within(tr).getAllByRole('cell').map((c) => c.textContent ?? '');
// cell is the text of the column headed head in tr.
const cell = (tr: HTMLElement, head: string) => {
  const heads = screen.getAllByRole('columnheader').map((h) => h.textContent);
  const i = heads.indexOf(head);
  expect(i, `no column ${head} in ${heads.join(', ')}`).toBeGreaterThanOrEqual(0);
  return cells(tr)[i];
};

describe('batch targets', () => {
  it('shows measured and prior targets', async () => {
    renderWithApp({ routes: fixtures, hash: HASH });
    const a = await row('fake-a@batch');
    expect(cell(a, 'Source')).toBe('measured');
    expect(within(a).getByText('measured').className).toContain('ok');
    expect(cell(a, 'Samples')).toBe('12');
    expect(cell(a, 'p95')).toBe('48 s');
    expect(cell(a, 'p50')).toBe('31 s');
    expect(cell(a, 'Row failures')).toBe('3.0%');
    expect(cell(a, 'Cancel')).toBe('1.5 min');
    expect(cell(a, 'In flight')).toBe('2 of 10');
    expect(cell(a, 'Lane')).toBe('batch');
    expect(cell(a, 'Model')).toBe('small-1');
    expect(cell(a, 'Target')).toBe('fake-a@batcha-small-1');
    const b = await row('fake-b@batch');
    expect(cell(b, 'Source')).toBe('prior');
    expect(within(b).getByText('prior').className).not.toContain('ok');
    expect(cell(b, 'p95')).toBe('24 h');
    // Sorted: model, then batch, flex, sync, then vendor.
    const names = screen.getAllByRole('row').slice(1).map((r) => cells(r)[0].split('@')[0] + '@' + cells(r)[2]);
    expect(names).toEqual(['fake-a@batch', 'fake-b@batch', 'fake-a@flex', 'fake-a@sync']);
  });

  it('the filter asks the route', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: HASH });
    await row('fake-b@batch');
    await user.type(screen.getByLabelText('Filter targets'), 'model:small-1{Enter}');
    await waitFor(() => expect(window.location.hash).toBe('#/batch-targets?model=small-1'));
    await waitFor(() => {
      const asked = calls.filter((c) => c.path === TARGETS_PATH).map((c) => `${c.path}?${c.query.toString()}`);
      expect(asked.at(-1)).toBe('/admin/v1/batch/targets?model=small-1');
    });
    await row('fake-a@sync');
  });

  it('sends the filters in the address', async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: `${HASH}?vendor=fake-b` });
    await row('fake-b@batch');
    expect(screen.queryByText('fake-a@batch')).toBeNull();
    expect(calls.filter((c) => c.path === TARGETS_PATH).map((c) => c.query.toString())).toEqual(['vendor=fake-b']);
    expect((screen.getByLabelText('Filter targets') as HTMLInputElement).value).toBe('vendor:fake-b');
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

  it('the Jobs tab links to the jobs list', async () => {
    renderWithApp({ routes: fixtures, hash: HASH });
    await row('fake-a@batch');
    expect(screen.getByRole('link', { name: 'Jobs' }).getAttribute('href')).toBe('#/batch');
    const tab = screen.getByRole('link', { name: 'Targets' });
    expect(tab.getAttribute('href')).toBe('#/batch-targets');
    expect(tab.getAttribute('aria-current')).toBe('page');
  });

  it('not built', async () => {
    const stub: FixtureRoute = {
      method: 'GET', path: TARGETS_PATH,
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'batch targets is not built yet' } } }),
    };
    renderWithApp({ routes: [stub], hash: HASH });
    expect(await screen.findByText('This server does not measure batch targets yet.')).toBeTruthy();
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
    expect(await screen.findByText('The targets could not be read.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('empty', async () => {
    renderWithApp({ routes: [answer([])], hash: HASH });
    expect(await screen.findByText('No targets yet')).toBeTruthy();
    expect(screen.getByText('Targets come from models whose route has flex or batch entries.')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('sync and flex rows show no batch numbers', async () => {
    const sync = target('small-1', 'fake-a', 'sync', { latency_p50_ms: 1100, latency_p95_ms: 4200, cancel_s: 0 });
    const flex = target('small-1', 'fake-a', 'flex', { latency_p50_ms: 2400, latency_p95_ms: 9800, row_fail_rate: 0.01, flex_busy_rate: 0.06 });
    // An answer that leaves numbers out shows "-" for them.
    const bare = target('small-1', 'fake-c', 'sync');
    const stats = { ...bare.stats } as Record<string, unknown>;
    delete stats.latency_p95_ms;
    delete stats.row_fail_rate;
    renderWithApp({ routes: [answer([sync, flex, { ...bare, stats: stats as Target['stats'] }])], hash: HASH });
    const s = await row('fake-a@sync');
    expect(cell(s, 'Cancel')).toBe('-');
    expect(cell(s, 'In flight')).toBe('-');
    expect(cell(s, 'p50')).toBe('1.1 s');
    expect(cell(s, 'p95')).toBe('4.2 s');
    const f = await row('fake-a@flex');
    expect(cell(f, 'Row failures')).toBe('1.0%busy 6.0%');
    expect(cell(f, 'Cancel')).toBe('-');
    expect(cell(f, 'In flight')).toBe('-');
    const c = await row('fake-c@sync');
    expect(cell(c, 'p95')).toBe('-');
    expect(cell(c, 'Row failures')).toBe('-');
    const text = screen.getByRole('table').textContent ?? '';
    expect(text).not.toMatch(/NaN|undefined|null/);
  });

  it('shows no failure rate before the first sample', async () => {
    const fresh = target('small-1', 'fake-b', 'flex', { source: 'prior', samples: 0, row_fail_rate: 0, flex_busy_rate: 0 });
    const measured = target('small-1', 'fake-a', 'flex', { samples: 40, row_fail_rate: 0, flex_busy_rate: 0 });
    renderWithApp({ routes: [answer([fresh, measured])], hash: HASH });
    expect(cell(await row('fake-b@flex'), 'Row failures')).toBe('-');
    expect(cell(await row('fake-a@flex'), 'Row failures')).toBe('0%busy 0%'); // measured: a real 0%
  });

  it('keeps the Row failures column on a new server, where no target has a sample yet', async () => {
    const fresh = (vendor: string, lane: 'batch' | 'flex') => target('small-1', vendor, lane, { source: 'prior', samples: 0, row_fail_rate: 0, flex_busy_rate: 0 });
    renderWithApp({ routes: [answer([fresh('fake-a', 'batch'), fresh('fake-b', 'flex')])], hash: HASH });
    await row('fake-a@batch');
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toContain('Row failures');
    expect(cell(await row('fake-a@batch'), 'Row failures')).toBe('-');
    expect(cell(await row('fake-b@flex'), 'Row failures')).toBe('-');
  });

  it('hides a column no target carries a number for', async () => {
    const bare = (t: Target): Target => {
      const stats = { ...t.stats } as Record<string, unknown>;
      delete stats.cancel_s;
      return { ...t, stats: stats as Target['stats'] };
    };
    renderWithApp({ routes: [answer([bare(target('small-1', 'fake-a', 'batch')), bare(target('small-1', 'fake-a', 'sync'))])], hash: HASH });
    await row('fake-a@batch');
    const heads = screen.getAllByRole('columnheader').map((h) => h.textContent);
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
    expect(await screen.findByText('Loading targets')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
    await waitFor(() => expect(send).toBeDefined());
    send!();
    await row('fake-a@batch');
    expect(screen.queryByText('Loading targets')).toBeNull();
  });

  it('the demo answers a measured fake-a@batch', () => {
    const a = targetsAnswer(new URLSearchParams('model=small-1')).targets.find((t) => t.target.vendor === 'fake-a' && t.target.lane === 'batch');
    expect(a?.stats.source).toBe('measured');
  });
});

describe('batch targets on a phone', () => {
  // phone makes the window a phone's width.
  const phone = () =>
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === PHONE, addEventListener: () => {}, removeEventListener: () => {} }));
  afterEach(() => vi.unstubAllGlobals());

  it('shows each target as a card row with its numbers, in place of the table', async () => {
    phone();
    renderWithApp({ routes: fixtures, hash: HASH });
    const list = await screen.findByRole('list', { name: 'Targets' });
    expect(screen.queryByRole('table')).toBeNull();
    const items = within(list).getAllByRole('listitem');
    // Sorted as the table is: model, then batch, flex, sync, then vendor.
    expect(items.map((li) => li.querySelector('.bt-l1 b')?.textContent)).toEqual(['fake-a@batch', 'fake-b@batch', 'fake-a@flex', 'fake-a@sync']);
    const [a, b] = items;
    expect(within(a).getByText('measured').className).toContain('ok');
    expect(a.querySelector('.bt-l2')?.textContent).toBe('small-1 · a-small-1');
    expect(a.querySelector('.bt-l3')?.textContent?.replace(/\u00a0/g, ' '))
      .toBe('p50 31 s · p95 48 s · cancel 1.5 min · 3.0% row failures · 2 of 10 in flight · 12 samples');
    // Each number is kept whole, with its dot, so a line breaks only between two of them.
    expect([...a.querySelectorAll('.bt-f')].map((x) => x.textContent)).toEqual(
      ['p50 31 s\u00a0·', 'p95 48 s\u00a0·', 'cancel 1.5 min\u00a0·', '3.0% row failures\u00a0·', '2 of 10 in flight\u00a0·', '12 samples']);
    expect(within(b).getByText('prior').className).not.toContain('ok');
    expect(screen.getByText(/A target plans with its priors until it has 10 samples/)).toBeTruthy();
  });
});
