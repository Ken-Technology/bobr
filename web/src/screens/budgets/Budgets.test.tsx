// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { dateShort } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { BudgetList } from './budgets';
import { budgetFixtures, budgetList } from './fixtures';

const DAY = 86_400_000;

// cssOf is a stylesheet of this screen, with its comments removed.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const rowOf = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
const listed = () => screen.getAllByRole('row').slice(1).map((r) => r.querySelector('.bud-link')!.textContent);

// override replaces one fixture route's reply.
function override(routes: FixtureRoute[], method: string, reply: FixtureRoute['reply']): FixtureRoute {
  const base = routes.find((r) => r.method === method)!;
  return { method, path: base.path, reply };
}

// blockingRoute answers the demo's budgets with fake-a-monthly made a spent hard budget on one caller: it blocks.
const blockingRoute = (): FixtureRoute => {
  const base = budgetFixtures().find((r) => r.method === 'GET' && r.path === '/admin/v1/budgets')!;
  return {
    method: 'GET', path: base.path,
    reply: (req, m) => {
      const { budgets } = (base.reply(req, m) as { body: BudgetList }).body;
      return { body: { budgets: budgets.map((b) => (b.name === 'fake-a-monthly'
        ? { ...b, spec: { ...b.spec, match: { caller: ['ana@example.com'] }, hard: true }, state: 'exhausted' as const, spent: 6, used: 1.2 }
        : b)) } };
    },
  };
};

describe('budgets screen', () => {
  it('lists every budget with its scope, window, bar, state, badge and run-out date', async () => {
    const now = new Date();
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures(now) });
    expect(await screen.findByRole('link', { name: 'metered-op' })).toBeTruthy();
    expect(listed()).toEqual(['metered-op', 'tenant-cap', 'watch', 'fake-a-monthly', 'new-one', 'fc']);
    expect(screen.getByRole('link', { name: 'fake-a-monthly' }).getAttribute('href')).toBe('#/budget/fake-a-monthly');
    // A name wraps at its dots in a 230px column, two lines at most; its title repeats it.
    expect(screen.getByRole('link', { name: 'fake-a-monthly' }).getAttribute('title')).toBe('fake-a-monthly');
    expect((document.querySelector('.bud-list col:not(.dtbl-ckcol)') as HTMLElement).style.width).toBe('230px');
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).not.toContain('Runs out');

    const metered = within(rowOf('metered-op'));
    expect(metered.getByText('over, not blocking')).toBeTruthy();
    expect(metered.getByText('soft')).toBeTruthy();
    expect(metered.getByText('9 calls of 7')).toBeTruthy();

    const cap = within(rowOf('tenant-cap'));
    expect(cap.getByText('hard')).toBeTruthy();
    expect(cap.getByText('hard').className).toBe('pill nt');
    expect(cap.getByText('$9.60 across 5 tenants, $3.00 each')).toBeTruthy();
    expect(screen.getByRole('meter', { name: 'tenant-cap used' }).getAttribute('aria-valuenow')).toBe('100');
    expect(screen.getByRole('meter', { name: 'metered-op used' }).getAttribute('aria-valuenow')).toBe('129');

    expect(within(rowOf('watch')).getByText('observe')).toBeTruthy();
    expect(within(rowOf('fc')).getByText(`Runs out ${dateShort(new Date(now.getTime() + 3 * DAY).toISOString())}`).className).toBe('bud-out');
    expect(rowOf('fc').querySelector('.bud-win')!.textContent).toMatch(/^Total since .*, Europe\/Berlin$/);
    expect(within(rowOf('new-one')).getByText('catching up')).toBeTruthy();
    expect(rowOf('new-one').querySelector('.bud-out')).toBeNull();

    const fakeA = within(rowOf('fake-a-monthly'));
    expect(rowOf('fake-a-monthly').querySelector('.bud-scope-l')!.textContent).toBe('vendor fake-a');
    expect(fakeA.getByText('Each month')).toBeTruthy();
    expect(fakeA.getByText('$4.10 of $5.00')).toBeTruthy();
    const meter = screen.getByRole('meter', { name: 'fake-a-monthly used' });
    expect(meter.getAttribute('aria-valuenow')).toBe('82');
    expect(meter.querySelectorAll('.bud-tick')).toHaveLength(1);
    expect(meter.querySelector('.bud-fill')!.className).toContain('warn');
  });

  it('names what a budget counts, each name a link, with its window under it, and every type in one grey pill', async () => {
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'metered-op' });
    const scope = (name: string) => rowOf(name).querySelector('.bud-scope') as HTMLElement;
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).not.toContain('Window');
    expect(within(scope('fake-a-monthly')).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(within(scope('fake-a-monthly')).getByText('vendor').className).toBe('bud-k');
    expect(scope('new-one').querySelector('.bud-scope-l')!.textContent).toBe('model large-1 or small-2, not vendor fake-c');
    expect(within(scope('new-one')).getByRole('link', { name: 'small-2' }).getAttribute('href')).toBe('#/models/small-2');
    expect(scope('tenant-cap').querySelector('.bud-scope-l')!.textContent).toBe('operation support.reply, each tenant');
    expect(within(scope('watch')).getByRole('link', { name: 'search' }).getAttribute('href')).toBe('#/operations?group=search');
    expect(scope('watch').querySelector('.bud-win')!.textContent).toBe('Each week');
    for (const name of ['metered-op', 'tenant-cap', 'watch']) {
      expect(rowOf(name).querySelector('.pill')!.className).toBe('pill nt');
    }
  });

  it('says what the ticks on a bar mean', async () => {
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    const meter = await screen.findByRole('meter', { name: 'fc used' });
    expect([...meter.querySelectorAll('.bud-tick')].map((t) => t.getAttribute('title'))).toEqual(['Alerts at 70% of the limit', 'Alerts at 90% of the limit']);
    expect(screen.getByText('A tick on a bar marks where the budget alerts.').className).toBe('bud-foot');
  });

  it('says whose calls a spent hard budget on callers blocks', async () => {
    renderWithApp({ hash: '#/budgets', routes: [blockingRoute(), ...budgetFixtures()] });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    const line = rowOf('fake-a-monthly').querySelector('.bud-blocks')!;
    expect(line.textContent).toBe('Blocks calls from ana@example.com.');
    expect(line.querySelector('.mono')!.textContent).toBe('ana@example.com');
    // tenant-cap is hard and spent, but splits by tenant and switches model: no line.
    expect(rowOf('tenant-cap').querySelector('.bud-blocks')).toBeNull();
    // The caller it counts opens that caller's calls this month: a caller has no page of its own.
    const caller = within(rowOf('fake-a-monthly').querySelector('.bud-scope') as HTMLElement).getByRole('link', { name: 'ana@example.com' });
    expect(caller.className).toBe('ent mono');
    expect(caller.getAttribute('href')).toMatch(/^#\/calls\?q=caller%3Aana%40example\.com&since=\d{4}-\d{2}-01&until=\d{4}-\d{2}-01$/);
  });

  it('on a phone, leaves "Select all" to the table and drops the State label', async () => {
    const css = await cssOf('budgets.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // The table says "Select all" beside its header box itself, or draws its sort buttons there: a second one
    // from this sheet stood beside them.
    expect(css).not.toContain('Select all');
    expect(phone).toMatch(/\.bud \.dtbl-aside \.dtbl-lbl\{display:none\}/);
    expect(phone).toMatch(/\.bud \.dtbl \.dtbl-row:has\(> \.dtbl-aside\):has\(\.bud-edit\)\{grid-template-columns:minmax\(0,1fr\) auto auto\}/);
    expect(phone).toMatch(/\.bud \.dtbl-row > td:has\(\.bud-edit\)\{display:block;grid-column:3;grid-row:1;align-self:center\}/);
    expect(phone).toMatch(/\.bud \.dtbl-row > td:has\(\.bud-edit\) \.dtbl-lbl\{display:none\}/);
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'new-one' });
    expect(within(rowOf('new-one')).getByRole('button', { name: 'Edit new-one' }).classList.contains('bud-edit')).toBe(true);
  });

  it('draws red only for a budget that blocks, and says what each state shown means in one details', async () => {
    renderWithApp({ hash: '#/budgets', routes: [blockingRoute(), ...budgetFixtures()] });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    const st = (name: string) => rowOf(name).querySelector('.st')!;
    expect([st('fake-a-monthly').textContent, st('fake-a-monthly').className]).toEqual(['blocking', 'st fail bud-block']);
    expect([st('watch').textContent, st('watch').className]).toEqual(['over, not blocking', 'st warn']);
    expect(['tenant-cap', 'metered-op', 'new-one'].map((n) => st(n).textContent)).toEqual(['over, not blocking', 'over, not blocking', 'catching up']);
    expect(rowOf('fake-a-monthly').querySelector('.bud-fill')!.className).toBe('bud-fill fail');
    expect(rowOf('watch').querySelector('.bud-fill')!.className).toBe('bud-fill warn');
    // The state sentences sit in one closed details, then the tick line.
    const states = document.querySelector('details.bud-states') as HTMLDetailsElement;
    expect(states.open).toBe(false);
    expect(states.querySelector('summary')!.textContent).toBe('What the states mean');
    expect([...states.querySelectorAll('li')].map((li) => li.textContent)).toEqual([
      'Blocking: spent, and a call it counts is refused when no vendor it leaves open and no cheaper model can take it.',
      'Over, not blocking: spent, but its calls still go through, on another vendor, on a cheaper model or past the limit.',
      'Catching up: bobr is adding up the calls already made in its window, after the budget was made or what it counts changed; calls go through meanwhile.',
      'OK: under its first alert mark.',
    ]);
    expect(states.nextElementSibling!.textContent).toBe('A tick on a bar marks where the budget alerts.');
  });

  it('filters by the state it shows and keeps the filter in the address', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await user.click(await screen.findByRole('button', { name: 'Catching up 1' }));
    await waitFor(() => expect(listed()).toEqual(['new-one']));
    expect(window.location.hash).toBe('#/budgets?state=counting');
    expect(screen.getByRole('button', { name: 'All 6' }).getAttribute('aria-pressed')).toBe('false');
    expect(screen.getAllByRole('button').filter((b) => b.closest('.bud-filter')).map((b) => b.textContent))
      .toEqual(['All 6', 'Blocking 0', 'Over 3', 'Alert 1', 'Catching up 1', 'OK 1']);

    cleanup();
    renderWithApp({ hash: '#/budgets?state=over', routes: budgetFixtures() });
    expect(await screen.findByRole('link', { name: 'watch' })).toBeTruthy();
    expect([...listed()].sort()).toEqual(['metered-op', 'tenant-cap', 'watch']);
    expect(screen.getByRole('button', { name: 'Over 3' }).getAttribute('aria-pressed')).toBe('true');

    // An address from before the shown states, ?state=exhausted, opens the filter that now holds those budgets.
    cleanup();
    renderWithApp({ hash: '#/budgets?state=exhausted', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'watch' });
    expect(screen.getByRole('button', { name: 'Over 3' }).getAttribute('aria-pressed')).toBe('true');
    expect([...listed()].sort()).toEqual(['metered-op', 'tenant-cap', 'watch']);
    cleanup();
    renderWithApp({ hash: '#/budgets?state=exhausted', routes: [blockingRoute(), ...budgetFixtures()] });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    await waitFor(() => expect(screen.getByRole('button', { name: 'Blocking 1' }).getAttribute('aria-pressed')).toBe('true'));
    expect(listed()).toEqual(['fake-a-monthly']);
  });

  it('wraps a long name at its dots instead of cutting it', async () => {
    const dotted: FixtureRoute = { method: 'GET', path: '/admin/v1/budgets', reply: () => ({ body: { budgets: [{ ...budgetList()[0], name: 'quota.caller.ana-example-com' }] } }) };
    renderWithApp({ hash: '#/budgets', routes: [dotted, ...budgetFixtures()] });
    const link = await screen.findByRole('link', { name: 'quota.caller.ana-example-com' });
    expect(link.querySelectorAll('wbr')).toHaveLength(2);
    const rule = /\.bud \.bud-link\{([^}]*)\}/.exec(await cssOf('budgets.css'))![1];
    expect(rule).toMatch(/overflow-wrap:break-word/);
    expect(rule).not.toMatch(/text-overflow|nowrap/);
    const css = await cssOf('budgets.css');
    expect(css).toMatch(/\.bud \.bud-scope\{[^}]*min-width:180px\}/);
    expect(css).toMatch(/\.bud \.bud-used\{[^}]*min-width:140px\}/);
    expect(css).toMatch(/\.bud \.bud-out\{font-size:12px;color:var\(--muted\)\}/);
    expect(css).not.toMatch(/bud-noout/);
  });

  it('offers New budget as the primary button, as Keys offers New key', async () => {
    renderWithApp({ hash: '#/budgets', routes: [signedInAs('admin'), ...budgetFixtures()] });
    await screen.findByRole('link', { name: 'fc' });
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('button', { name: 'New budget' }).classList.contains('pri')).toBe(true);
  });

  it('shows the empty state, with New budget for an admin', async () => {
    const empty: FixtureRoute = { method: 'GET', path: '/admin/v1/budgets', reply: () => ({ body: { budgets: [] } }) };
    renderWithApp({ hash: '#/budgets', routes: [empty] });
    expect(await screen.findByText('No budgets yet')).toBeTruthy();
    expect(screen.getByText(/caps spend on a vendor, model, group, operation or tenant/)).toBeTruthy();
    expect(screen.getAllByRole('button', { name: 'New budget' })).toHaveLength(2);
  });

  it('opens the budget form from New budget and from a row, never JSON', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await user.click((await screen.findAllByRole('button', { name: 'New budget' }))[0]);
    // New budget opens on its templates: the scratch card opens the form.
    const scratch = within(await screen.findByRole('dialog', { name: 'New budget' })).queryByRole('button', { name: 'Empty budget' });
    if (scratch) await user.click(scratch);
    const created = await screen.findByRole('dialog', { name: 'New budget' });
    expect(within(created).getByRole('spinbutton', { name: 'Limit' })).toBeTruthy();
    expect(within(created).queryByLabelText('Spec')).toBeNull();
    await user.click(within(created).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New budget' })).toBeNull());

    await user.click(screen.getByRole('button', { name: 'Edit fake-a-monthly' }));
    const edited = await screen.findByRole('dialog', { name: 'budget fake-a-monthly' });
    expect(((await within(edited).findByRole('spinbutton', { name: 'Limit' })) as HTMLInputElement).value).toBe('5');
  });

  it('shows a list that did not load, with a retry', async () => {
    let fail = true;
    const routes = budgetFixtures();
    const flaky = override(routes, 'GET', (req, m) => (
      fail ? { status: 500, body: { error: { code: 'internal', message: 'the store did not answer' } } } : routes[0].reply(req, m)
    ));
    const { user } = renderWithApp({ hash: '#/budgets', routes: [flaky, ...routes] });
    expect(await screen.findByText('the store did not answer')).toBeTruthy();
    expect(screen.queryByRole('table', { name: 'Budgets' })).toBeNull();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('link', { name: 'metered-op' })).toBeTruthy();
  });

  it('shows no edit control to a read user', async () => {
    for (const role of ['read', 'change'] as const) {
      renderWithApp({ hash: '#/budgets', routes: [signedInAs(role), ...budgetFixtures()] });
      expect(await screen.findByRole('link', { name: 'metered-op' })).toBeTruthy();
      expect(listed()).toHaveLength(6);
      expect(screen.queryByRole('checkbox')).toBeNull();
      expect(screen.queryByRole('button', { name: 'New budget' })).toBeNull();
      expect(screen.queryAllByRole('button', { name: /^Edit/ })).toHaveLength(0);
      cleanup();
    }
  });

  it("opens a caller in a scope at its calls this month: a caller has no page", async () => {
    const routes = budgetFixtures();
    const base = routes.find((r) => r.method === 'GET' && r.path === '/admin/v1/budgets')!;
    const onCaller: FixtureRoute = {
      method: 'GET', path: base.path,
      reply: (req, m) => {
        const { budgets } = (base.reply(req, m) as { body: BudgetList }).body;
        return { body: { budgets: budgets.map((b) => (b.name === 'fake-a-monthly'
          ? { ...b, spec: { ...b.spec, match: { caller: ['checkout-web'] }, hard: true } }
          : b)) } };
      },
    };
    renderWithApp({ hash: '#/budgets', routes: [onCaller, ...routes] });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    const scope = rowOf('fake-a-monthly').querySelector('.bud-scope') as HTMLElement;
    expect(scope.querySelector('.bud-scope-l')!.textContent).toBe('caller checkout-web');
    const caller = within(scope).getByRole('link', { name: 'checkout-web' });
    expect(caller.className).toBe('ent mono');
    expect(caller.getAttribute('href')).toMatch(/^#\/calls\?q=caller%3Acheckout-web&since=/);
    // A hard budget on a caller that is not spent yet blocks nobody: no line under its bar.
    expect(rowOf('fake-a-monthly').querySelector('.bud-blocks')).toBeNull();
  });
});
