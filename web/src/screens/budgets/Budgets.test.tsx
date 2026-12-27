// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { dateShort } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { BudgetList } from './budgets';
import { budgetDetailFixtures } from '../budget/fixtures';
import { budgetFixtures, budgetList, channelSettings } from './fixtures';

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

// back is the browser's Back, waited for until the tab is on the entry before.
const back = () => act(async () => {
  const landed = new Promise((done) => window.addEventListener('popstate', done, { once: true }));
  history.back();
  await landed;
});

const rowOf = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
const listed = () => screen.getAllByRole('row').slice(1).map((r) => r.querySelector('th .dtbl-link')!.textContent);
// mark is a row's state mark, the icon in its first cell.
const mark = (name: string) => rowOf(name).querySelector('td.dtbl-ic [role="img"]') as HTMLElement;
// chip is the state written after a row's name, in the row's header cell; none for a budget that is OK.
const chip = (name: string) => rowOf(name).querySelector('th .chip');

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
  it('lists every budget with its state mark, scope, window, bar, type and run-out date', async () => {
    const now = new Date();
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures(now) });
    expect(await screen.findByRole('link', { name: 'metered-op' })).toBeTruthy();
    expect(listed()).toEqual(['metered-op', 'tenant-cap', 'watch', 'fake-a-monthly', 'new-one', 'fc']);
    // The name is the row's link, drawn by the table, never mono, with all of it in a tooltip.
    const name = screen.getByRole('link', { name: 'fake-a-monthly' });
    expect([name.getAttribute('href'), name.getAttribute('title') ?? name.closest('th')!.getAttribute('title')]).toEqual(['#/budget/fake-a-monthly', 'fake-a-monthly']);
    expect(name.classList.contains('dtbl-link')).toBe(true);
    expect(name.closest('.mono')).toBeNull();
    // The state comes first, then the name and what the list had before; the window has a column of its own.
    const heads = screen.getAllByRole('columnheader').map((h) => h.textContent);
    expect(heads.slice(heads.indexOf('State'))).toEqual(['State', 'Name', 'Scope', 'Window', 'Used', 'Type']);
    expect(heads).not.toContain('Runs out');
    // The State header is read, not drawn: the kit's hidden text.
    expect(screen.getByRole('columnheader', { name: 'State' }).querySelector('.sr')!.textContent).toBe('State');
    // No card around the table, and the list is inside the list body.
    expect(document.querySelector('.bud .card')).toBeNull();
    expect(screen.getByRole('table', { name: 'Budgets' }).closest('.lbody')).not.toBeNull();
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('6 budgets');

    const metered = within(rowOf('metered-op'));
    expect([mark('metered-op').getAttribute('aria-label'), mark('metered-op').getAttribute('data-tone')]).toEqual(['Over, not blocking', 'warn']);
    expect(metered.getByText('Over, not blocking').className).toBe('chip warn sm');
    // The chip repeats the mark for the eye: the row's tick box is still named by the budget's name alone.
    expect(metered.getByText('Over, not blocking').getAttribute('aria-hidden')).toBe('true');
    expect(metered.getByRole('checkbox', { name: 'Select metered-op' })).toBeTruthy();
    expect(metered.getByText('Soft').className).toBe('chip sm ol');
    expect(metered.getByText('9 calls of 7')).toBeTruthy();

    const cap = within(rowOf('tenant-cap'));
    expect(cap.getByText('Hard').className).toBe('chip sm ol');
    expect(cap.getByText('$9.60 across 5 tenants, $3.00 each')).toBeTruthy();
    expect(screen.getByRole('meter', { name: 'tenant-cap used' }).getAttribute('aria-valuenow')).toBe('100');
    expect(screen.getByRole('meter', { name: 'metered-op used' }).getAttribute('aria-valuenow')).toBe('129');

    expect(within(rowOf('watch')).getByText('Observe')).toBeTruthy();
    // When it runs out is the line's tooltip, not text in the row: the column would cut it to a stub.
    expect(rowOf('fc').querySelector('.bud-line')!.getAttribute('title')).toContain(`Runs out ${dateShort(new Date(now.getTime() + 3 * DAY).toISOString())}`);
    expect(rowOf('fc').querySelector('.bud-line')!.textContent).toBe('$300.00 of $500.00');
    expect(within(rowOf('fc')).getByText(/^Total since .*, Europe\/Berlin$/)).toBeTruthy();
    // A budget under its first alert mark has the green mark and no chip after its name.
    expect([mark('fc').getAttribute('aria-label'), mark('fc').getAttribute('data-tone')]).toEqual(['OK', 'ok']);
    expect(chip('fc')).toBeNull();
    expect(within(rowOf('new-one')).getByText('Catching up')).toBeTruthy();
    // Catching up is bobr at work: the running ring, as ui/status.ts reads "counting".
    expect([mark('new-one').getAttribute('aria-label'), mark('new-one').getAttribute('data-tone')]).toEqual(['Catching up', 'run']);
    // Its chip is the green of running, the kit's run chip: catching up is not a warning, and amber is for warning
    // or stale only.
    expect(chip('new-one')!.className).toBe('chip run sm');
    expect(rowOf('new-one').querySelector('.bud-line')!.getAttribute('title')).toBe('$12.00 of $100.00');

    const fakeA = within(rowOf('fake-a-monthly'));
    expect(rowOf('fake-a-monthly').querySelector('.bud-scope-l')!.textContent).toBe('vendor fake-a');
    expect(fakeA.getByText('Each month')).toBeTruthy();
    expect(fakeA.getByText('$4.10 of $5.00')).toBeTruthy();
    // The mark's tooltip is the state's sentence.
    expect(mark('fake-a-monthly').getAttribute('title')).toBe('Alert: past an alert mark, still under the limit.');
    const meter = screen.getByRole('meter', { name: 'fake-a-monthly used' });
    expect(meter.getAttribute('aria-valuenow')).toBe('82');
    // The kit's Meter: its track, its fill in the state's tone and a tick at the alert mark.
    expect(meter.className).toBe('mtr bud-bar');
    expect(meter.getAttribute('aria-valuetext')).toBe('82% used');
    expect(meter.querySelectorAll('.mtr-tick')).toHaveLength(1);
    expect(meter.querySelector('.mtr-fill')!.className).toBe('mtr-fill warn');
    expect(document.querySelector('.bud-fill, .bud-tick')).toBeNull();
  });

  it('names what a budget counts, each name a link in the color of the text, and its type in an outlined chip', async () => {
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'metered-op' });
    const scope = (name: string) => rowOf(name).querySelector('.bud-scope') as HTMLElement;
    expect(within(scope('fake-a-monthly')).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(within(scope('fake-a-monthly')).getByText('vendor').className).toBe('bud-k');
    expect(scope('new-one').querySelector('.bud-scope-l')!.textContent).toBe('model large-1 or small-2, not vendor fake-c');
    expect(within(scope('new-one')).getByRole('link', { name: 'small-2' }).getAttribute('href')).toBe('#/models/small-2');
    expect(scope('tenant-cap').querySelector('.bud-scope-l')!.textContent).toBe('operation support.reply, each tenant');
    expect(within(scope('watch')).getByRole('link', { name: 'search' }).getAttribute('href')).toBe('#/operations?group=search');
    expect(within(rowOf('watch')).getByText('Each week')).toBeTruthy();
    expect(document.querySelector('.bud .pill')).toBeNull();
  });

  it('says what the ticks on a bar mean', async () => {
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    const meter = await screen.findByRole('meter', { name: 'fc used' });
    expect([...meter.querySelectorAll('.mtr-tick')].map((t) => t.getAttribute('title'))).toEqual(['Alerts at 70% of the limit', 'Alerts at 90% of the limit']);
    expect(screen.getByText('A tick on a bar marks where the budget alerts.').className).toBe('bud-foot');
  });

  it('draws every row one height: a long scope or window is one line, cut, and under the bar are the amounts alone, the sentence in the tooltip', async () => {
    const now = new Date();
    renderWithApp({ hash: '#/budgets', routes: [blockingRoute(), ...budgetFixtures(now)] });
    await screen.findByRole('link', { name: 'fc' });
    // The window is text: the table cuts it (the column's cut) and its tooltip holds all of it.
    const win = within(rowOf('fc')).getByText(/^Total since .*, Europe\/Berlin$/);
    expect(win.classList.contains('dtbl-cut')).toBe(true);
    expect(win.getAttribute('title')).toBe(win.textContent);
    expect(win.closest('td')!.style.getPropertyValue('--cut')).toBe('110px');
    // The scope has links, so the sheet cuts its one line and the line's tooltip says it whole.
    const scope = rowOf('new-one').querySelector('.bud-scope-l')!;
    expect(scope.getAttribute('title')).toBe('model large-1 or small-2, not vendor fake-c');
    // Under the bar there is one line: what was spent. When it runs out or whose calls it blocks is a sentence the
    // column would cut to a stub ("Run…"), so the row does not draw it: the line's tooltip says it whole, and the
    // chip after the name already says Blocking or Over.
    const line = (name: string) => rowOf(name).querySelector('.bud-used > .bud-line')!;
    const out = `Runs out ${dateShort(new Date(now.getTime() + 3 * DAY).toISOString())}`;
    expect([...line('fc').children].map((c) => [c.className, c.textContent])).toEqual([['bud-amt', '$300.00 of $500.00']]);
    expect(line('fc').getAttribute('title')).toBe(`$300.00 of $500.00. ${out}.`);
    expect([...line('fake-a-monthly').children].map((c) => [c.className, c.textContent])).toEqual([['bud-amt', '$6.00 of $5.00']]);
    expect(line('fake-a-monthly').getAttribute('title')).toBe('$6.00 of $5.00. Blocks calls from ana@example.com.');
    expect(chip('fake-a-monthly')!.textContent).toBe('Blocking');
    expect(line('tenant-cap').getAttribute('title')).toBe('$9.60 across 5 tenants, $3.00 each');
    expect(document.querySelector('.bud-out, .bud-blocks')).toBeNull();
    for (const b of listed()) expect(rowOf(b).querySelector('.bud-used')!.children.length).toBe(2);
    const css = await cssOf('budgets.css');
    for (const part of ['bud-scope-l', 'bud-line']) {
      expect(css).toMatch(new RegExp(`\\.bud \\.${part}\\{[^}]*overflow:hidden;text-overflow:ellipsis;white-space:nowrap[^}]*\\}`));
    }
    // The scope stacks no lines of its own any more, and no rule is left for the sentence the row does not draw.
    expect(css).not.toMatch(/\.bud \.bud-scope\{[^}]*flex-direction:column/);
    expect(css).not.toMatch(/bud-out|bud-blocks/);
  });

  it('says whose calls a spent hard budget on callers blocks', async () => {
    renderWithApp({ hash: '#/budgets', routes: [blockingRoute(), ...budgetFixtures()] });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    // In the tooltip of the line under the bar, after the amounts: the row's chip says Blocking.
    expect(rowOf('fake-a-monthly').querySelector('.bud-line')!.getAttribute('title')).toBe('$6.00 of $5.00. Blocks calls from ana@example.com.');
    expect(chip('fake-a-monthly')!.textContent).toBe('Blocking');
    // tenant-cap is hard and spent, but splits by tenant and switches model: no sentence.
    expect(rowOf('tenant-cap').querySelector('.bud-line')!.getAttribute('title')).not.toContain('Blocks calls');
    // The caller it counts opens that caller's calls this month: a caller has no page of its own.
    const caller = within(rowOf('fake-a-monthly').querySelector('.bud-scope') as HTMLElement).getByRole('link', { name: 'ana@example.com' });
    expect(caller.className).toBe('ent');
    expect(caller.getAttribute('href')).toMatch(/^#\/calls\?q=caller%3Aana%40example\.com&since=\d{4}-\d{2}-01&until=\d{4}-\d{2}-01$/);
  });

  it('on a phone leaves the row to the table: the sheet moves no cell, and no row holds a button', async () => {
    const css = await cssOf('budgets.css');
    expect(css).not.toContain('Select all');
    expect(css).not.toContain(':has(');
    expect(css).not.toMatch(/dtbl-aside|dtbl-lbl/);
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'new-one' });
    expect(within(rowOf('new-one')).queryAllByRole('button')).toEqual([]);
    // The one cell at the end of a row's first line is its type.
    expect([...rowOf('new-one').querySelectorAll('.dtbl-aside')].map((c) => c.textContent)).toEqual(['TypeSoft']);
    expect(css).not.toContain('bud-edit');
  });

  it('on a phone draws a budget in two lines, as the other lists do: the name with its state and type, then the window and the bar', async () => {
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    const row = rowOf('fake-a-monthly');
    const cellOf = (text: string) => within(row).getByText(text).closest('td') as HTMLElement;
    // The first line: the mark, the name with its state after it, and the type at the end.
    expect(row.querySelector('th')!.textContent).toBe('fake-a-monthlyAlert');
    expect(cellOf('Soft').classList.contains('dtbl-aside')).toBe(true);
    // The second: the window and the bar with what was spent, with no header before either.
    for (const cell of [cellOf('Each month'), cellOf('$4.10 of $5.00')]) {
      expect(cell.className).not.toMatch(/hide-phone|dtbl-aside|dtbl-named/);
      // A screen reader still gets the header.
      expect(cell.querySelector('.dtbl-lbl')).not.toBeNull();
    }
    expect(within(cellOf('$4.10 of $5.00')).getByRole('meter', { name: 'fake-a-monthly used' })).toBeTruthy();
    // What it counts is on the budget's page there.
    expect(within(row).getByText('fake-a').closest('td')!.classList.contains('hide-phone')).toBe(true);
    const phone = (await cssOf('budgets.css')).split('@media (max-width:767px)')[1];
    // The second line is one line for every budget: a long window is cut, and the bar with what was spent is
    // as wide as that leaves at most, cut there.
    expect(phone).toMatch(/\.bud \.dtbl \.dtbl-row td > \.dtbl-cut\{max-width:84px\}/);
    expect(phone).toMatch(/\.bud \.bud-used\{[^}]*min-width:0;max-width:calc\(100vw - 172px\)\}/);
  });

  it('colors a bar by the state of its row, so a budget exactly at its alert mark is amber beside its amber mark', async () => {
    const routes = budgetFixtures();
    const base = routes.find((r) => r.method === 'GET' && r.path === '/admin/v1/budgets')!;
    // 2.4 of 3 is a hair under 0.8 in floating point; the server says alert.
    const atMark: FixtureRoute = {
      method: 'GET', path: base.path,
      reply: (req, m) => {
        const { budgets } = (base.reply(req, m) as { body: BudgetList }).body;
        return { body: { budgets: budgets.map((b) => (b.name === 'fake-a-monthly' ? { ...b, spec: { ...b.spec, limit: 3 }, limit: 3, spent: 2.4, used: 2.4 / 3, state: 'alert' as const } : b)) } };
      },
    };
    renderWithApp({ hash: '#/budgets', routes: [atMark, ...routes] });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    expect(mark('fake-a-monthly').getAttribute('data-tone')).toBe('warn');
    expect(rowOf('fake-a-monthly').querySelector('.mtr-fill')!.className).toBe('mtr-fill warn');
  });

  it('draws red only for a budget that blocks, and says what each state shown means in one fold', async () => {
    renderWithApp({ hash: '#/budgets', routes: [blockingRoute(), ...budgetFixtures()] });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    const read = (name: string) => [mark(name).getAttribute('aria-label'), mark(name).getAttribute('data-tone')];
    expect(read('fake-a-monthly')).toEqual(['Blocking', 'fail']);
    expect(chip('fake-a-monthly')!.className).toBe('chip fail sm');
    expect(read('watch')).toEqual(['Over, not blocking', 'warn']);
    expect(['tenant-cap', 'metered-op', 'new-one'].map((n) => read(n)[0])).toEqual(['Over, not blocking', 'Over, not blocking', 'Catching up']);
    expect(document.querySelectorAll('.bud [data-tone="fail"]')).toHaveLength(1);
    expect(rowOf('fake-a-monthly').querySelector('.mtr-fill')!.className).toBe('mtr-fill fail');
    expect(rowOf('watch').querySelector('.mtr-fill')!.className).toBe('mtr-fill warn');
    // The state sentences sit in one closed fold, the kit's, then the tick line.
    expect(document.querySelector('.bud details')).toBeNull();
    const states = document.querySelector('section.bud-states') as HTMLElement;
    expect(states.className).toBe('fsec fold closed bud-states');
    const toggle = within(states).getByRole('button', { name: 'What the states mean' });
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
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
    // The switch is the toolbar's scope switch, and each state says what it means on hover.
    const bar = screen.getByRole('toolbar', { name: 'Budgets' });
    expect(within(bar).getByRole('group', { name: 'Filter by state' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Over 3' }).getAttribute('title')).toMatch(/^Over, not blocking: /);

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

  it('keeps a long name on one line, cut by the table, whole in its tooltip', async () => {
    const dotted: FixtureRoute = { method: 'GET', path: '/admin/v1/budgets', reply: () => ({ body: { budgets: [{ ...budgetList()[0], name: 'quota.caller.ana-example-com' }] } }) };
    renderWithApp({ hash: '#/budgets', routes: [dotted, ...budgetFixtures()] });
    const link = await screen.findByRole('link', { name: 'quota.caller.ana-example-com' });
    expect(link.getAttribute('title')).toBe('quota.caller.ana-example-com');
    expect(link.classList.contains('dtbl-link')).toBe(true);
    expect(link.querySelector('wbr')).toBeNull();
    // The table keeps the chip after the name whole and cuts the name for it (Column.after): the link is the name
    // alone, the box that is cut, and the chip follows it in the same header cell.
    const cell = link.closest('th') as HTMLElement;
    expect(link.textContent).toBe('quota.caller.ana-example-com');
    expect(link.classList.contains('dtbl-n')).toBe(true);
    expect(link.nextElementSibling!.querySelector('.chip')).toBe(cell.querySelector('.chip'));
    const css = await cssOf('budgets.css');
    // The one line and its ellipsis are the table's (a title cell that is text): the sheet has no rule for the name.
    expect(css).not.toContain('bud-link');
    // The meter is the kit's (ui/Meter.tsx, styles/meter.css): 6px, fully rounded, dark unless the budget warns or
    // blocks. The sheet draws no bar of its own; it only says how wide the bar is in a phone row.
    expect(css).not.toMatch(/bud-fill|bud-tick|var\(--track\)|var\(--(amber|red)-dot\)/);
    expect(css).not.toMatch(/\.bud \.bud-bar\{/);
    const kit = await cssOf('../../styles/meter.css');
    expect(kit).toMatch(/\.mtr\{[^}]*height:6px;border-radius:99px;background:var\(--track\)\}/);
    expect(kit).toMatch(/\.mtr-fill\{[^}]*background:var\(--text-2\)\}/);
    expect(css).toMatch(/\.bud \.bud-used\{[^}]*min-width:150px[^}]*\}/);
    expect(css).not.toMatch(/violet/);
  });

  it('offers New budget as the primary button, as Keys offers New key', async () => {
    renderWithApp({ hash: '#/budgets', routes: [signedInAs('admin'), ...budgetFixtures()] });
    await screen.findByRole('link', { name: 'fc' });
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('button', { name: 'New budget' }).classList.contains('pri')).toBe(true);
  });

  it('shows the empty state with its one filled button, and no toolbar or header button beside it', async () => {
    const empty: FixtureRoute = { method: 'GET', path: '/admin/v1/budgets', reply: () => ({ body: { budgets: [] } }) };
    const { user } = renderWithApp({ hash: '#/budgets', routes: [empty] });
    const title = await screen.findByText('No budgets yet');
    const state = title.closest('.empty') as HTMLElement;
    expect(state.querySelector('.empty-i svg')).not.toBeNull();
    expect(within(state).getByText('A budget caps spend on a vendor, model, group, operation or tenant.')).toBeTruthy();
    const buttons = screen.getAllByRole('button', { name: 'New budget' });
    expect(buttons).toHaveLength(1);
    expect(state.contains(buttons[0])).toBe(true);
    expect(buttons[0].classList.contains('pri')).toBe(true);
    expect(screen.queryByRole('toolbar', { name: 'Budgets' })).toBeNull();
    await user.click(buttons[0]);
    expect(await screen.findByRole('dialog', { name: 'New budget' })).toBeTruthy();

    // A person who may not create one is told who may, and gets a way on.
    cleanup();
    renderWithApp({ hash: '#/budgets', routes: [signedInAs('read'), empty] });
    expect(await screen.findByText(/An admin can create one\.$/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New budget' })).toBeNull();
    const spend = screen.getByRole('link', { name: 'Open Spend' });
    expect([spend.getAttribute('href'), spend.className]).toEqual(['#/spend', 'btn out']);
  });

  it("opens the budget form from New budget, and from a row the budget's page, where Edit opens it: never JSON", async () => {
    const list = budgetFixtures();
    const { user } = renderWithApp({ hash: '#/budgets', routes: [...budgetDetailFixtures(new Date(), list), ...list, channelSettings()] });
    await user.click((await screen.findAllByRole('button', { name: 'New budget' }))[0]);
    // New budget opens on its templates: the scratch card opens the form.
    const scratch = within(await screen.findByRole('dialog', { name: 'New budget' })).queryByRole('button', { name: 'Empty budget' });
    if (scratch) await user.click(scratch);
    const created = await screen.findByRole('dialog', { name: 'New budget' });
    expect(within(created).getByRole('spinbutton', { name: 'Limit' })).toBeTruthy();
    expect(within(created).queryByLabelText('Spec')).toBeNull();
    await user.click(within(created).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New budget' })).toBeNull());

    // No row has an Edit of its own: a row opens the budget's page, as rows do on the other lists, from anywhere on
    // it that is not a link or a tick box of its own.
    expect(screen.queryAllByRole('button', { name: /^Edit/ })).toEqual([]);
    await user.click(rowOf('fake-a-monthly').querySelector('.bud-amt') as HTMLElement);
    await waitFor(() => expect(location.hash).toBe('#/budget/fake-a-monthly'));
    // Edit is reachable there, one press from the row.
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    const edited = await screen.findByRole('dialog', { name: 'budget fake-a-monthly' });
    expect(((await within(edited).findByRole('spinbutton', { name: 'Limit' })) as HTMLInputElement).value).toBe('5');
  });

  it("keeps a new budget's sheet in the address: its template step, then its form, so a reload keeps the sheet", async () => {
    const { user } = renderWithApp({ hash: '#/budgets?state=over&type=soft', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'metered-op' });
    await user.click(screen.getByRole('button', { name: 'New budget' }));
    // The template step is the list's address with new, the state and the filter kept.
    expect(window.location.hash).toBe('#/budgets?state=over&type=soft&new');
    const step = await screen.findByRole('dialog', { name: 'New budget' });
    await user.click(within(step).getByRole('button', { name: /Monthly limit per tenant, block/ }));
    expect(window.location.hash).toBe('#/budgets?state=over&type=soft&new=tenant');
    const form = await screen.findByRole('dialog', { name: 'New budget' });
    expect(((await within(form).findByRole('spinbutton', { name: 'Limit' })) as HTMLInputElement).value).toBe('100');
    // Closing leaves new: back to the list as its state and filter have it.
    await user.click(within(form).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New budget' })).toBeNull());
    expect(window.location.hash).toBe('#/budgets?state=over&type=soft');
    expect(screen.getByRole('link', { name: 'metered-op' })).toBeTruthy();

    // The address alone opens each step: a reload, a link someone sent.
    cleanup();
    renderWithApp({ hash: '#/budgets?new', routes: budgetFixtures() });
    expect(within(await screen.findByRole('dialog', { name: 'New budget' })).getByRole('button', { name: 'Empty budget' })).toBeTruthy();
    cleanup();
    renderWithApp({ hash: '#/budgets?new=tokens', routes: budgetFixtures() });
    const tokens = await screen.findByRole('dialog', { name: 'New budget' });
    expect(((await within(tokens).findByRole('spinbutton', { name: 'Limit' })) as HTMLInputElement).value).toBe('5000000');
    expect(within(tokens).getByText('From the template Daily tokens per model, block')).toBeTruthy();
    cleanup();
    const empty = renderWithApp({ hash: '#/budgets?new', routes: budgetFixtures() });
    await empty.user.click(within(await screen.findByRole('dialog', { name: 'New budget' })).getByRole('button', { name: 'Empty budget' }));
    expect(window.location.hash).toBe('#/budgets?new=empty');
    expect(((await screen.findByRole('spinbutton', { name: 'Limit' })) as HTMLInputElement).value).toBe('');
    // A key no template has is the template step.
    cleanup();
    renderWithApp({ hash: '#/budgets?new=nope', routes: budgetFixtures() });
    expect(within(await screen.findByRole('dialog', { name: 'New budget' })).getByRole('button', { name: 'Empty budget' })).toBeTruthy();
    // Someone who may not create a budget gets the list, whatever the address says.
    cleanup();
    renderWithApp({ hash: '#/budgets?new', routes: [signedInAs('read'), ...budgetFixtures()] });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('leaves new in the address after a save, with the new budget in the list', async () => {
    const { user } = renderWithApp({ hash: '#/budgets?new=empty', routes: budgetFixtures() });
    const form = await screen.findByRole('dialog', { name: 'New budget' });
    await user.type(await within(form).findByRole('spinbutton', { name: 'Limit' }), '50');
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'from-the-address');
    await user.click(within(form).getByRole('button', { name: 'Review and create' }));
    await user.click(await within(form).findByRole('button', { name: 'Create budget' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New budget' })).toBeNull());
    expect(window.location.hash).toBe('#/budgets');
    expect(await screen.findByRole('link', { name: 'from-the-address' })).toBeTruthy();
  });

  // New budget is one step of the history, its template step and its form together: a pick puts the form's address
  // in the place of the template step's. Closing the sheet undoes that step: the app goes back to the list New budget
  // was pressed on, so the history is as it was before, and one Back leaves the list.
  it.each(['Cancel', 'Close', 'Escape', 'a save'])('closes the sheet New budget opened by going back on %s: one Back then leaves the list', async (leave) => {
    // From a budget's page to the list: the history holds the page, then the list.
    const { user } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: [...budgetDetailFixtures(), ...budgetFixtures(), channelSettings()] });
    await user.click(await screen.findByRole('link', { name: 'Budgets', current: false }));
    await user.click(await screen.findByRole('button', { name: 'New budget' }));
    expect(window.location.hash).toBe('#/budgets?new');
    const entries = history.length;
    await user.click(within(await screen.findByRole('dialog', { name: 'New budget' })).getByRole('button', { name: 'Empty budget' }));
    expect(window.location.hash).toBe('#/budgets?new=empty');
    expect(history.length).toBe(entries);
    const form = await screen.findByRole('dialog', { name: 'New budget' });
    const limit = await within(form).findByRole('spinbutton', { name: 'Limit' });
    if (leave === 'a save') {
      await user.type(limit, '50');
      await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'made-here');
      await user.click(within(form).getByRole('button', { name: 'Review and create' }));
      await user.click(await within(form).findByRole('button', { name: 'Create budget' }));
    } else if (leave === 'Escape') await user.keyboard('{Escape}');
    else await user.click(within(form).getByRole('button', { name: leave }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New budget' })).toBeNull());
    expect(window.location.hash).toBe('#/budgets');
    // No entry was added, and the list is in the history once: Back does not land on a second copy of it.
    expect(history.length).toBe(entries);
    await back();
    expect(window.location.hash).toBe('#/budget/fake-a-monthly');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(history.length).toBe(entries);
  });

  it('closes a sheet the address alone opened in place of its entry: Back skips the sheet', async () => {
    // From a budget's page straight to the form's address, as a link to it goes: the list was never under it.
    const { user } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: [...budgetDetailFixtures(), ...budgetFixtures(), channelSettings()] });
    await screen.findByRole('link', { name: 'Budgets', current: false });
    act(() => {
      window.location.hash = '#/budgets?new=empty';
    });
    const form = await screen.findByRole('dialog', { name: 'New budget' });
    await within(form).findByRole('spinbutton', { name: 'Limit' });
    const entries = history.length;
    await user.click(within(form).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New budget' })).toBeNull());
    expect([window.location.hash, history.length]).toEqual(['#/budgets', entries]);
    await back();
    expect(window.location.hash).toBe('#/budget/fake-a-monthly');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('closes the template step as it closes the form, and Back closes the open sheet at either step', async () => {
    const { user } = renderWithApp({ hash: '#/budgets?state=over', routes: budgetFixtures() });
    await user.click(await screen.findByRole('button', { name: 'New budget' }));
    const entries = history.length;
    await user.click(within(await screen.findByRole('dialog', { name: 'New budget' })).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New budget' })).toBeNull());
    expect([window.location.hash, history.length]).toEqual(['#/budgets?state=over', entries]);
    // Back from the template step.
    await user.click(screen.getByRole('button', { name: 'New budget' }));
    await screen.findByRole('dialog', { name: 'New budget' });
    await back();
    expect(window.location.hash).toBe('#/budgets?state=over');
    expect(screen.queryByRole('dialog')).toBeNull();
    // Back from the form: the sheet is one entry, so it closes and does not return to the templates.
    await user.click(screen.getByRole('button', { name: 'New budget' }));
    await user.click(within(await screen.findByRole('dialog', { name: 'New budget' })).getByRole('button', { name: 'Empty budget' }));
    await screen.findByRole('spinbutton', { name: 'Limit' });
    await back();
    expect(window.location.hash).toBe('#/budgets?state=over');
    expect(screen.queryByRole('dialog')).toBeNull();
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
    expect(caller.className).toBe('ent');
    expect(caller.getAttribute('href')).toMatch(/^#\/calls\?q=caller%3Acheckout-web&since=/);
    // A hard budget on a caller that is not spent yet blocks nobody: no line under its bar.
    expect(rowOf('fake-a-monthly').querySelector('.bud-blocks')).toBeNull();
  });

  it('searches by name and by what a budget counts, and keeps the search in the address', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'metered-op' });
    const box = screen.getByRole('textbox', { name: 'Search budgets' });
    await user.type(box, 'metered');
    await waitFor(() => expect(listed()).toEqual(['metered-op']));
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('1 of 6 budgets');
    // The counts of the switch follow the search.
    expect(screen.getByRole('button', { name: 'All 1' })).toBeTruthy();
    await user.clear(box);
    await user.type(box, 'small-2{Enter}');
    await waitFor(() => expect(listed()).toContain('new-one'));
    expect(listed()).not.toContain('fake-a-monthly');
    expect(window.location.hash).toBe('#/budgets?q=small-2');
  });

  it('filters by type from the address, keeps the state beside the filter, and clears both from the empty list', async () => {
    const { user } = renderWithApp({ hash: '#/budgets?type=observe', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'watch' });
    expect(listed()).not.toContain('tenant-cap');
    for (const n of listed()) expect(within(rowOf(n!)).getByText('Observe')).toBeTruthy();
    expect(screen.getByRole('toolbar', { name: 'Budgets' }).textContent).toContain('Type is Observe');
    // A state with nothing in it is a filtered list: it says so and offers the way back.
    await user.click(screen.getByRole('button', { name: 'Blocking 0' }));
    expect(await screen.findByText('No budgets match')).toBeTruthy();
    expect(window.location.hash).toBe('#/budgets?type=observe&state=blocking');
    expect(screen.queryByText('No budgets in this state.')).toBeNull();
    // The toolbar stays over the empty list, with the state still pressed.
    expect(screen.getByRole('button', { name: 'Blocking 0' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(listed()).toHaveLength(6));
    expect(window.location.hash).toBe('#/budgets');
  });

  it('reads the state, a filter and the search back from one address, and keeps the state while the search changes', async () => {
    const { user } = renderWithApp({ hash: '#/budgets?state=over&type=soft&q=metered', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'metered-op' });
    expect(listed()).toEqual(['metered-op']);
    expect(screen.getByRole('button', { name: 'Over 1' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('toolbar', { name: 'Budgets' }).textContent).toContain('Type is Soft');
    const box = screen.getByRole('textbox', { name: 'Search budgets' }) as HTMLInputElement;
    expect(box.value).toBe('metered');
    await user.clear(box);
    await user.type(box, 'watch{Enter}');
    // watch is over, but observe: the Soft filter still holds, so nothing is left.
    expect(await screen.findByText('No budgets match')).toBeTruthy();
    const at = new URLSearchParams(window.location.hash.split('?')[1]);
    expect([at.get('state'), at.get('type'), at.get('q')]).toEqual(['over', 'soft', 'watch']);
  });

  it('hides a column from the columns menu and remembers it; the mark and the name stay', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'fc' });
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const menu = screen.getByRole('dialog', { name: 'Columns' });
    expect(within(menu).queryByRole('checkbox', { name: 'Edit' })).toBeNull();
    for (const fixed of ['State', 'Name']) expect((within(menu).getByRole('checkbox', { name: fixed }) as HTMLInputElement).disabled).toBe(true);
    await user.click(within(menu).getByRole('checkbox', { name: 'Type' }));
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).not.toContain('Type');
    expect(localStorage.getItem('bobr-cols:budgets')).toContain('type');
  });

  it('docks the bulk bar under the list, and a new state or search starts the ticks over', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'fc' });
    await user.click(within(rowOf('fc')).getByRole('checkbox'));
    const bar = screen.getByRole('group', { name: 'Selected budgets' });
    // The kit's docked bar (dock "foot"): the list's body comes right before it, in the page's own column.
    expect(bar.classList.contains('foot')).toBe(true);
    expect(bar.parentElement!.classList.contains('bud')).toBe(true);
    expect(bar.previousElementSibling?.classList.contains('lbody')).toBe(true);
    // The bar's place, line and inset are the kit's: the sheet has no rule for it.
    expect(await cssOf('budgets.css')).not.toMatch(/bulk-bar/);
    await user.type(screen.getByRole('textbox', { name: 'Search budgets' }), 'f');
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Selected budgets' })).toBeNull());
  });
});

// windowOf makes the window width px wide for the media queries a list reads: (max-width: Npx) matches while the
// width is no more than N. resize changes the width and tells the listeners, as a browser does.
function windowOf(width: number) {
  const state = { width, listeners: new Set<() => void>() };
  vi.stubGlobal('matchMedia', (query: string) => ({
    get matches() {
      const max = /^\(max-width: (\d+)px\)$/.exec(query);
      return max ? state.width <= Number(max[1]) : false;
    },
    addEventListener: (_: string, fn: () => void) => state.listeners.add(fn),
    removeEventListener: (_: string, fn: () => void) => state.listeners.delete(fn),
  }));
  return {
    resize(next: number) {
      state.width = next;
      act(() => state.listeners.forEach((fn) => fn()));
    },
  };
}

describe('budgets list: the columns a window has room for', () => {
  afterEach(() => vi.unstubAllGlobals());
  // named is each column a person reads the name of.
  const named = () => screen.getAllByRole('columnheader').map((h) => h.textContent).filter((h) => h && h !== 'State' && h !== 'Select');
  const WHOLE = ['Name', 'Scope', 'Window', 'Used', 'Type'];

  it('shows every column from 1280px up', async () => {
    windowOf(1280);
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'fc' });
    expect(named()).toEqual(WHOLE);
  });

  it('leaves out Type under 1280px, Window under 1100px and Scope under 960px, so the list never scrolls sideways', async () => {
    const w = windowOf(1279);
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'fc' });
    expect(named()).toEqual(['Name', 'Scope', 'Window', 'Used']);
    w.resize(1100);
    expect(named()).toEqual(['Name', 'Scope', 'Window', 'Used']);
    w.resize(1099);
    expect(named()).toEqual(['Name', 'Scope', 'Used']);
    w.resize(960);
    expect(named()).toEqual(['Name', 'Scope', 'Used']);
    w.resize(959);
    expect(named()).toEqual(['Name', 'Used']);
    w.resize(768);
    expect(named()).toEqual(['Name', 'Used']);
    // The state's mark and chip and the bar stay at every width, and the columns come back with the room.
    expect(mark('fake-a-monthly').getAttribute('aria-label')).toBe('Alert');
    expect(chip('fake-a-monthly')!.textContent).toBe('Alert');
    expect(within(rowOf('fake-a-monthly')).getByRole('meter', { name: 'fake-a-monthly used' })).toBeTruthy();
    w.resize(1440);
    expect(named()).toEqual(WHOLE);
  });

  it('offers in the columns menu only the columns the window has room for', async () => {
    windowOf(1000);
    const { user } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'fc' });
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const offered = within(screen.getByRole('dialog', { name: 'Columns' })).getAllByRole('checkbox').map((b) => b.getAttribute('aria-label') ?? b.closest('label')?.textContent);
    expect(offered).toEqual(['State', 'Name', 'Scope', 'Used']);
  });

  it('lets the name give way between 768px and 1280px: its cell takes what the other columns leave, and is cut there', async () => {
    const css = await cssOf('budgets.css');
    const narrow = css.split('@media (min-width:768px) and (max-width:1279px)')[1].split('@media')[0];
    // The table reads a cell with max-width 0 as needing no room, so the name column is the one that shrinks; its
    // chip stays whole inside the 220px the cell keeps.
    expect(narrow).toContain('.bud .dtbl .dtbl-row > .dtbl-title{width:100%;min-width:220px;max-width:0}');
    expect(narrow).toContain('.bud .dtbl .dtbl-name{max-width:100%}');
    // The scope is held a little narrower there, which the name gets.
    expect(narrow).toContain('.bud .bud-scope{min-width:150px;max-width:190px}');
    expect(css).not.toContain(':has(');
  });

  it("still says what a narrow row leaves out on the budget's page: its type, its window and what it counts", async () => {
    windowOf(800);
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: [...budgetDetailFixtures(), ...budgetFixtures()] });
    const page = await screen.findByRole('main');
    await waitFor(() => expect(page.textContent).toContain('Window: month, UTC'));
    expect(page.textContent).toContain('Dollars of calls through bobr with vendor fake-a');
    expect(within(page).getAllByText('Soft').length).toBeGreaterThan(0);
  });
});
