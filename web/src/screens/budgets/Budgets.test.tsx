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
import { TYPE_HELP } from './Budgets';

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
// chip is a chip in a row's header cell, after its name. A row says its state once, with its mark, so there is none.
const chip = (name: string) => rowOf(name).querySelector('th .chip');
// bar is a row's bar: the box around the kit's meter. fills are the fills it draws, each with its class and its
// width: one in the grey, or the whole share in its tone and over it the grey up to the first alert mark.
const bar = (name: string) => rowOf(name).querySelector('.bud-bar') as HTMLElement;
const fills = (name: string) => [...bar(name).querySelectorAll<HTMLElement>('.mtr-fill')].map((f) => [f.className, f.style.width]);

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

// headText is a column header's own words: without its help mark, whose word and sentence are in the header too.
const headText = (h: HTMLElement): string => {
  const copy = h.cloneNode(true) as HTMLElement;
  copy.querySelector('.dtbl-help')?.remove();
  return copy.textContent ?? '';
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
    const heads = screen.getAllByRole('columnheader').map(headText);
    expect(heads.slice(heads.indexOf('State'))).toEqual(['State', 'Name', 'Scope', 'Window', 'Used', 'Type']);
    expect(heads).not.toContain('Runs out');
    // The State header is read, not drawn: the kit's hidden text.
    expect(screen.getByRole('columnheader', { name: 'State' }).querySelector('.sr')!.textContent).toBe('State');
    // The Type header has the kit's help mark, which says what each kind does when the budget is spent, a sentence each.
    const type = screen.getAllByRole('columnheader').find((h) => headText(h) === 'Type')!;
    expect(type.querySelector('.dtbl-help [role="tooltip"]')!.textContent).toBe(TYPE_HELP);
    expect(TYPE_HELP.split('. ').map((sentence) => sentence.split(' ')[0])).toEqual(['Hard', 'Soft', 'Observe']);
    expect(document.querySelectorAll('thead .dtbl-help')).toHaveLength(1);
    // No card around the table, and the list is inside the list body.
    expect(document.querySelector('.bud .card')).toBeNull();
    expect(screen.getByRole('table', { name: 'Budgets' }).closest('.lbody')).not.toBeNull();
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('6 budgets');

    const metered = within(rowOf('metered-op'));
    expect([mark('metered-op').getAttribute('aria-label'), mark('metered-op').getAttribute('data-tone')]).toEqual(['Over, not blocking', 'warn']);
    // The mark says the state, once: no chip after the name and no word in the row repeats it.
    expect(chip('metered-op')).toBeNull();
    expect(rowOf('metered-op').textContent).not.toMatch(/over, not blocking/i);
    expect(metered.getByRole('checkbox', { name: 'Select metered-op' })).toBeTruthy();
    // The type is a kind: plain words in the secondary tone, no chip.
    expect(metered.getByText('Soft').className).toBe('bud-type');
    expect(metered.getByText('9 calls of 7')).toBeTruthy();

    const cap = within(rowOf('tenant-cap'));
    expect(cap.getByText('Hard').className).toBe('bud-type');
    expect(document.querySelector('.bud .dtbl .chip')).toBeNull();
    expect(cap.getByText('$9.60 across 5 tenants, $3.00 each')).toBeTruthy();
    expect(screen.getByRole('meter', { name: 'tenant-cap used' }).getAttribute('aria-valuenow')).toBe('100');
    expect(screen.getByRole('meter', { name: 'metered-op used' }).getAttribute('aria-valuenow')).toBe('129');

    expect(within(rowOf('watch')).getByText('Observe')).toBeTruthy();
    // When it runs out follows the amounts on their line, and the line's tooltip says both.
    const out = `Runs out ${dateShort(new Date(now.getTime() + 3 * DAY).toISOString())}`;
    expect(rowOf('fc').querySelector('.bud-line')!.getAttribute('title')).toBe(`$300.00 of $500.00. ${out}.`);
    expect([...rowOf('fc').querySelector('.bud-line')!.children].map((c) => c.textContent)).toEqual(['$300.00 of $500.00', out]);
    // The window says how often it starts again and, on a small line under it, when: a total says since when.
    expect(rowOf('fc').querySelector('.bud-win')!.getAttribute('title')).toMatch(/^Total since \w+ \d+, Europe\/Berlin$/);
    expect(rowOf('fc').querySelector('.bud-when')!.textContent).toMatch(/^Since \w+ \d+$/);
    // A budget under its first alert mark has the green mark.
    expect([mark('fc').getAttribute('aria-label'), mark('fc').getAttribute('data-tone')]).toEqual(['OK', 'ok']);
    expect(chip('fc')).toBeNull();
    // Catching up is bobr at work: the running ring, as ui/status.ts reads "counting", and no words beside it.
    expect([mark('new-one').getAttribute('aria-label'), mark('new-one').getAttribute('data-tone')]).toEqual(['Catching up', 'run']);
    expect(rowOf('new-one').textContent).not.toContain('Catching up');
    expect(rowOf('new-one').querySelector('.bud-line')!.getAttribute('title')).toBe('$12.00 of $100.00');

    const fakeA = within(rowOf('fake-a-monthly'));
    expect(rowOf('fake-a-monthly').querySelector('.bud-scope-l')!.textContent).toBe('vendor fake-a');
    expect(fakeA.getByText('Each month')).toBeTruthy();
    expect(fakeA.getByText('$4.10 of $5.00')).toBeTruthy();
    // The mark's tooltip is the state's sentence.
    expect(mark('fake-a-monthly').getAttribute('title')).toBe('Alert: past an alert mark, still under the limit.');
    const meter = screen.getByRole('meter', { name: 'fake-a-monthly used' });
    expect(meter.getAttribute('aria-valuenow')).toBe('82');
    // The kit's Meter with a tick at the alert mark. The row's mark says the state, so the bar only tints the part
    // past the mark, 80% of the limit: a second meter over the first draws the grey up to there, for the eye only.
    expect(meter.className).toBe('mtr');
    expect(meter.getAttribute('aria-valuetext')).toBe('82% used');
    expect(meter.parentElement).toBe(bar('fake-a-monthly'));
    expect(within(rowOf('fake-a-monthly')).getAllByRole('meter')).toHaveLength(1);
    expect(bar('fake-a-monthly').querySelectorAll('.mtr-tick')).toHaveLength(1);
    expect(fills('fake-a-monthly').map(([c, w]) => [c, Math.round(parseFloat(w))])).toEqual([['mtr-fill warn', 82], ['mtr-fill', 79]]);
    // metered-op is spent, 129% of its limit: the bar stands for all 129%, so it is full, grey up to its first mark,
    // at half the limit, and from there to the end the failing color. It lets its calls through, which its amber mark
    // says; the bar says it is over its limit, so it never looks like fake-a-monthly's, which only passed an alert mark.
    expect(fills('metered-op').map(([c, w]) => [c, Math.round(parseFloat(w))])).toEqual([['mtr-fill fail', 100], ['mtr-fill', 39]]);
    expect(mark('metered-op').getAttribute('data-tone')).toBe('warn');
    // Every bar of a budget over its limit is the failing color, and every bar past an alert mark only the warning one,
    // as the toolbar's Over and Alert split them.
    const tint = (name: string) => bar(name).querySelector('.mtr-fill')!.className;
    expect(['metered-op', 'tenant-cap', 'watch'].map(tint)).toEqual(['mtr-fill fail', 'mtr-fill fail', 'mtr-fill fail']);
    expect(tint('fake-a-monthly')).toBe('mtr-fill warn');
    // A bar under its first mark has no tint at all.
    expect(fills('fc')).toEqual([['mtr-fill', '60%']]);
    expect(document.querySelector('.bud-fill, .bud-tick')).toBeNull();
  });

  it('names what a budget counts, each name a link in the color of the text', async () => {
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
    // A tick is 1.5px wide: the wider target a pointer can rest on is the kit's (ui/Meter.test.tsx), so the
    // screen draws none of its own.
    expect([...meter.querySelectorAll<HTMLElement>('.mtr-tick')].map((t) => t.style.left)).toEqual(['70%', '90%']);
    expect(document.querySelector('.bud-at')).toBeNull();
    // The sentence about the bar is the last of the fold's, so one line is all that sits under the table.
    expect(screen.getByText('A tick on a bar marks where the budget alerts. The bar is amber past the first one, and red once the budget is over its limit.').closest('.bud-states')).not.toBeNull();
    expect(document.querySelector('.bud-notes')!.children).toHaveLength(1);
  });

  it('shows how far past its limit a budget is: the percent beside the bar, and the limit marked where it was passed', async () => {
    renderWithApp({ hash: '#/budgets', routes: [blockingRoute(), ...budgetFixtures()] });
    await screen.findByRole('link', { name: 'metered-op' });
    const pct = (name: string) => rowOf(name).querySelector('.bud-meter > .bud-pct')!.textContent;
    const limit = (name: string) => bar(name).querySelector<HTMLElement>('.mtr-cap');
    // Every row writes its percent beside its bar, so 120% and 129% do not read alike.
    expect(['fake-a-monthly', 'metered-op', 'watch', 'fc', 'new-one'].map(pct)).toEqual(['120%', '129%', '100%', '60%', '12%']);
    // Past the limit the bar stands for what was used: the limit is a mark of its own, as far in as the budget is
    // over, with what it is in its tooltip; the alert marks move in with it.
    expect([Math.round(parseFloat(limit('fake-a-monthly')!.style.left)), limit('fake-a-monthly')!.getAttribute('title')]).toEqual([83, 'The limit, $5.00']);
    expect([Math.round(parseFloat(limit('metered-op')!.style.left)), limit('metered-op')!.getAttribute('title')]).toEqual([78, 'The limit, 7 calls']);
    expect([...bar('metered-op').querySelectorAll<HTMLElement>('.mtr-tick')].map((t) => Math.round(parseFloat(t.style.left)))).toEqual([39, 62]);
    // A budget at its limit or under it has no such mark: the end of its bar is the limit.
    expect([limit('watch'), limit('fc'), limit('new-one')]).toEqual([null, null, null]);
    // The mark's class is its own: bud-limit is the Limit field of the budget's form (budget-form.css), which a
    // rule for the mark would draw as a 2px line down the sheet.
    expect(await cssOf('budgets.css')).not.toMatch(/\.bud-limit/);
    // A screen reader hears the share as before.
    expect(screen.getByRole('meter', { name: 'metered-op used' }).getAttribute('aria-valuetext')).toBe('129% used');
  });

  it('says when each budget starts again, as the Near a limit card does', async () => {
    const now = new Date();
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures(now) });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    const next = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() + 1, 1));
    const day = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' }).format(next);
    const win = rowOf('fake-a-monthly').querySelector('.bud-win')!;
    expect([...win.children].map((c) => [c.className, c.textContent])).toEqual([['bud-win-w', 'Each month'], ['bud-when', `Resets ${day}`]]);
    expect(win.getAttribute('title')).toBe(`Each month. Resets ${day}.`);
    expect(rowOf('watch').querySelector('.bud-when')!.textContent).toMatch(/^Resets \w+ \d+$/);
  });

  it('draws every row one height: a long scope takes a second line, the window says when it starts again on a small line under it, and under the bar one line holds the amounts and the reason, whole at 1280px', async () => {
    const now = new Date();
    renderWithApp({ hash: '#/budgets', routes: [blockingRoute(), ...budgetFixtures(now)] });
    await screen.findByRole('link', { name: 'fc' });
    // A time zone that is not UTC is in the window's tooltip, and written on a phone, which has none.
    const win = rowOf('fc').querySelector('.bud-win')!;
    expect(win.getAttribute('title')).toMatch(/^Total since \w+ \d+, Europe\/Berlin$/);
    expect(win.querySelector('.bud-win-w')!.textContent).toBe('Total, Europe/Berlin');
    expect(win.querySelector('.bud-zone')!.textContent).toBe(', Europe/Berlin');
    expect(rowOf('new-one').querySelector('.bud-zone')).toBeNull();
    // The scope has links, so the sheet lays it out: two lines at most, and its tooltip says it whole.
    const scope = rowOf('new-one').querySelector('.bud-scope-l')!;
    expect(scope.getAttribute('title')).toBe('model large-1 or small-2, not vendor fake-c');
    // Under the bar there is one line: what was spent, then why the row matters now, when it runs out or whose
    // calls it blocks. The line's tooltip says all of it.
    const line = (name: string) => rowOf(name).querySelector('.bud-used > .bud-line')!;
    const out = `Runs out ${dateShort(new Date(now.getTime() + 3 * DAY).toISOString())}`;
    expect([...line('fc').children].map((c) => [c.className, c.textContent])).toEqual([['bud-amt', '$300.00 of $500.00'], ['bud-why', out]]);
    expect(line('fc').getAttribute('title')).toBe(`$300.00 of $500.00. ${out}.`);
    expect([...line('fake-a-monthly').children].map((c) => [c.className, c.textContent]))
      .toEqual([['bud-amt', '$6.00 of $5.00'], ['bud-why', 'Blocks ana@example.com']]);
    expect(line('fake-a-monthly').getAttribute('title')).toBe('$6.00 of $5.00. Blocks ana@example.com.');
    expect([...line('tenant-cap').children].map((c) => c.className)).toEqual(['bud-amt']);
    expect(line('tenant-cap').getAttribute('title')).toBe('$9.60 across 5 tenants, $3.00 each');
    for (const b of listed()) expect(rowOf(b).querySelector('.bud-used')!.children.length).toBe(2);
    const css = await cssOf('budgets.css');
    // A scope too long for its column goes on to a second line, which the row's height has room for, and is cut
    // only after that.
    expect(css).toMatch(/\.bud \.bud-scope-l\{[^}]*-webkit-line-clamp:2[^}]*\}/);
    expect(css).not.toMatch(/\.bud \.bud-scope-l\{[^}]*white-space:nowrap/);
    // The line is one line. The reason gives way long before the amounts do, and each ends in an ellipsis only
    // when the cell is out of width.
    expect(css).toMatch(/\.bud \.bud-line\{display:flex;min-width:0;[^}]*white-space:nowrap\}/);
    expect(css).toMatch(/\.bud \.bud-amt\{flex:0 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;/);
    expect(css).toMatch(/\.bud \.bud-why\{flex:0 100000 auto;min-width:0;overflow:hidden;text-overflow:ellipsis\}/);
    // The line ends where the bar ends: the percent's 34px and the 8px before it are left clear, so no line runs
    // on under the percent. On a phone, where the line wraps, it has the cell's width.
    expect(css.split('@media')[0]).toMatch(/\.bud \.bud-line\{[^}]*padding-right:42px[^}]*\}/);
    expect(css).toMatch(/\.bud \.bud-meter\{[^}]*gap:8px[^}]*\}/);
    expect(css).toMatch(/\.bud \.bud-pct\{[^}]*min-width:34px[^}]*\}/);
    // Two lines in a cell are 16px each, so they stand 6px clear of the hairlines of a 44px row, the same above and
    // below.
    for (const two of ['.bud .bud-scope-l', '.bud .bud-win', '.bud .dtbl .dtbl-row > .dtbl-title > .dtbl-link']) {
      expect(css).toContain(`${two}{`);
      expect(css.slice(css.indexOf(`${two}{`)).split('}')[0]).toContain('margin-block:-3px;line-height:16px');
    }
    // The scope's kind word, in a smaller face, does not make its line taller than that.
    expect(css).toContain('.bud .bud-scope-l .bud-k{line-height:15px}');
    // At 1280px the cell is 312px, which holds the longest line a row writes ("$5.17 of $5.00 · Blocks
    // ana@example.com") in the 270px beside the percent, and it grows to 330px with the window: the rest is the
    // name's. The window's column is as wide as its two short lines.
    expect(css).toMatch(/\.bud \.bud-used\{[^}]*width:clamp\(312px,calc\(100vw - 968px\),330px\)\}/);
    expect(css.split('@media')[0]).not.toMatch(/\.bud \.bud-win\{[^}]*max-width/);
    // No rule is left for the sentence the row does not draw.
    expect(css).not.toMatch(/bud-out|bud-blocks/);
    // A name too long for its column is not cut while the row has room: it goes on to a second line, as a long
    // scope does, and only what two lines cannot hold ends in an ellipsis. It never breaks inside a word.
    const wide = css.slice(css.indexOf('@media (min-width:768px){'));
    expect(wide).toMatch(/\.bud \.dtbl \.dtbl-row > \.dtbl-title\{[^}]*white-space:normal[^}]*\}/);
    expect(wide).toMatch(/\.bud \.dtbl \.dtbl-row > \.dtbl-title > \.dtbl-link\{[^}]*-webkit-line-clamp:2;[^}]*overflow-wrap:normal[^}]*\}/);
    // The link is the name's own text, with all of it in its tooltip.
    const long = rowOf('fc').querySelector<HTMLElement>('.dtbl-title > a.dtbl-link')!;
    expect([long.getAttribute('title'), long.textContent]).toEqual(['fc', 'fc']);
  });

  it('breaks a name too long for its line only after a dot or a hyphen, and says all of it in its tooltip', async () => {
    const name = 'quota.support-reply.enterprise-customers';
    const base = budgetFixtures().find((r) => r.method === 'GET' && r.path === '/admin/v1/budgets')!;
    const one: FixtureRoute = {
      method: 'GET', path: base.path,
      reply: (req, m) => ({ body: { budgets: (base.reply(req, m) as { body: BudgetList }).body.budgets.slice(0, 1).map((b) => ({ ...b, name })) } }),
    };
    renderWithApp({ hash: '#/budgets', routes: [one, ...budgetFixtures()] });
    const link = await screen.findByRole('link', { name });
    expect(link.innerHTML.split('<wbr>')).toEqual(['quota.', 'support-', 'reply.', 'enterprise-', 'customers']);
    expect(link.getAttribute('title')).toBe(name);
  });

  it('says whose calls a spent hard budget on callers blocks', async () => {
    renderWithApp({ hash: '#/budgets', routes: [blockingRoute(), ...budgetFixtures()] });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    // On the line under the bar, after the amounts, and in its tooltip: the row's mark says Blocking.
    expect(rowOf('fake-a-monthly').querySelector('.bud-why')!.textContent).toBe('Blocks ana@example.com');
    expect(rowOf('fake-a-monthly').querySelector('.bud-line')!.getAttribute('title')).toBe('$6.00 of $5.00. Blocks ana@example.com.');
    expect(mark('fake-a-monthly').getAttribute('aria-label')).toBe('Blocking');
    // tenant-cap is hard and spent, but splits by tenant and switches model: no sentence.
    expect(rowOf('tenant-cap').querySelector('.bud-line')!.getAttribute('title')).not.toContain('Blocks ');
    // The caller it counts opens that caller's calls this month: a caller has no page of its own.
    const caller = within(rowOf('fake-a-monthly').querySelector('.bud-scope') as HTMLElement).getByRole('link', { name: 'ana@example.com' });
    expect(caller.className).toBe('ent');
    expect(caller.getAttribute('href')).toMatch(/^#\/calls\?q=caller%3Aana%40example\.com&since=\d{4}-\d{2}-01&until=\d{4}-\d{2}-01$/);
  });

  it('on a phone the Filters button counts the state switch off All, and Clear filters puts it back', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ hash: '#/budgets?state=ok', routes: budgetFixtures() });
      await screen.findByRole('table', { name: 'Budgets' });
      // No chip is set: the one thing that narrows the list is the switch.
      await user.click(await screen.findByRole('button', { name: 'Filters, 1 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      expect(within(sheet).getByRole('group', { name: 'Filter by state' })).toBeTruthy();
      await user.click(within(sheet).getByRole('button', { name: 'Clear filters' }));
      await waitFor(() => expect(location.hash).toBe('#/budgets'));
      expect(screen.getByRole('button', { name: 'Filters', hidden: true }).textContent).toBe('Filters');
    } finally {
      vi.unstubAllGlobals();
    }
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

  it('on a phone draws the name and its type, then what it counts, its window and the bar as wide as the row with the amounts whole', async () => {
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    const row = rowOf('fake-a-monthly');
    const cellOf = (text: string) => within(row).getByText(text).closest('td') as HTMLElement;
    // The first line: the mark, the name, and the type at the end.
    expect(row.querySelector('th')!.textContent).toBe('fake-a-monthly');
    expect(cellOf('Soft').classList.contains('dtbl-aside')).toBe(true);
    // Under it, in one order in every card: what the budget counts, so a name like metered-op says what it limits,
    // then the window and the bar with what was spent. Each says what it is, so none has its header before it.
    const lines = [cellOf('fake-a'), cellOf('Each month'), cellOf('$4.10 of $5.00')];
    for (const cell of lines) {
      expect(cell.className).not.toMatch(/hide-phone|dtbl-aside|dtbl-named/);
      // A screen reader still gets the header.
      expect(cell.querySelector('.dtbl-lbl')).not.toBeNull();
    }
    expect(lines.map((c) => c.querySelector('.dtbl-lbl')!.textContent)).toEqual(['Scope', 'Window', 'Used']);
    expect([...row.children].filter((c) => lines.includes(c as HTMLElement))).toEqual(lines);
    expect(within(cellOf('$4.10 of $5.00')).getByRole('meter', { name: 'fake-a-monthly used' })).toBeTruthy();
    const phone = (await cssOf('budgets.css')).split('@media (max-width:767px)')[1];
    // The bar with what was spent has a line of its own in every row, so "of" and the limit are never cut.
    expect(phone).toMatch(/\.bud \.bud-used\{width:640px;max-width:100%\}/);
    expect(phone).not.toMatch(/dtbl-cut|100vw/);
    // The line under the bar has the space above it that it has in the table. There it is the gap of the cell's
    // column; the kit draws what a card's cell with a meter holds as a block (styles/datatable.css), which has no
    // gap, so on a phone the line brings the same 5px itself.
    expect(await cssOf('budgets.css')).toMatch(/\.bud \.bud-used\{display:flex;flex-direction:column;gap:5px;width:clamp\(312px,calc\(100vw - 968px\),330px\)\}/);
    expect(phone).toMatch(/\.bud \.bud-used > \.bud-line\{margin-top:5px\}/);
    // The line wraps between its words there: a phone has no tooltip to say whose calls are blocked.
    expect(phone).toMatch(/\.bud \.bud-line\{display:block;padding-right:0;white-space:normal;overflow-wrap:anywhere\}/);
    expect(await cssOf('../../styles/datatable.css')).toContain('.dtbl:is(:not(.brief),.two) .dtbl-row > td:has([role="meter"]) > .dtbl-v > *{display:block');
  });

  it('tints a bar by the state of its row, so a budget exactly at its alert mark has an amber end beside its amber mark', async () => {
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
    // The mark is past the end of the fill by a hair: the last of the fill is tinted all the same.
    expect(fills('fake-a-monthly').map(([c, w]) => [c, Math.round(parseFloat(w))])).toEqual([['mtr-fill warn', 80], ['mtr-fill', 77]]);
  });

  it('draws red only for a budget that blocks, and says what each state shown means in one fold', async () => {
    renderWithApp({ hash: '#/budgets', routes: [blockingRoute(), ...budgetFixtures()] });
    await screen.findByRole('link', { name: 'fake-a-monthly' });
    const read = (name: string) => [mark(name).getAttribute('aria-label'), mark(name).getAttribute('data-tone')];
    expect(read('fake-a-monthly')).toEqual(['Blocking', 'fail']);
    expect(read('watch')).toEqual(['Over, not blocking', 'warn']);
    expect(['tenant-cap', 'metered-op', 'new-one'].map((n) => read(n)[0])).toEqual(['Over, not blocking', 'Over, not blocking', 'Catching up']);
    expect(document.querySelectorAll('.bud [data-tone="fail"]')).toHaveLength(1);
    // Red is the tint of a bar over its limit, from its alert mark on, whether the budget blocks or lets calls through:
    // which of the two it does is the mark's to say, and only the one that blocks has a red mark.
    // fake-a-monthly is at 120% here, so its alert mark, 80% of the limit, sits two thirds along the bar.
    expect(fills('fake-a-monthly').map(([c, w]) => [c, Math.round(parseFloat(w))])).toEqual([['mtr-fill fail', 100], ['mtr-fill', 67]]);
    expect(fills('watch')).toEqual([['mtr-fill fail', '100%'], ['mtr-fill', '80%']]);
    expect(document.querySelectorAll('.bud .mtr-fill.fail')).toHaveLength(4);
    // The state sentences sit in one closed fold, the kit's, with the bar's sentence last.
    expect(document.querySelector('.bud details')).toBeNull();
    const states = document.querySelector('section.bud-states') as HTMLElement;
    expect(states.className).toBe('fsec fold closed bud-states');
    const toggle = within(states).getByRole('button', { name: 'What the marks and the bars mean' });
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect([...states.querySelectorAll('li')].map((li) => li.textContent)).toEqual([
      'Blocking: spent, and a call it counts is refused when no vendor it leaves open and no cheaper model can take it.',
      'Over, not blocking: spent, but its calls still go through, on another vendor, on a cheaper model or past the limit.',
      'Catching up: bobr is adding up the calls already made in its window, after the budget was made or what it counts changed; calls go through meanwhile.',
      'OK: under its first alert mark.',
      'A tick on a bar marks where the budget alerts. The bar is amber past the first one, and red once the budget is over its limit.',
      // One of the bars shown is past its limit, so the fold says what its darker mark is.
      'A bar past its limit stands for all that was used, and a darker mark shows where the limit was passed.',
    ]);
    // Nothing follows the fold: a second line there showed half cut above the list's footer.
    expect(states.nextElementSibling).toBeNull();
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

  it('keeps a long name the row\'s link and the one thing in its cell, whole in its tooltip', async () => {
    const dotted: FixtureRoute = { method: 'GET', path: '/admin/v1/budgets', reply: () => ({ body: { budgets: [{ ...budgetList()[0], name: 'quota.caller.ana-example-com' }] } }) };
    renderWithApp({ hash: '#/budgets', routes: [dotted, ...budgetFixtures()] });
    const link = await screen.findByRole('link', { name: 'quota.caller.ana-example-com' });
    const cell = link.closest('th') as HTMLElement;
    // The tooltip is the link's own, and the cell has none to say it a second time.
    expect([link.getAttribute('title'), cell.getAttribute('title')]).toEqual(['quota.caller.ana-example-com', null]);
    expect(link.classList.contains('dtbl-link')).toBe(true);
    // The name is all the header cell holds, and nothing follows it.
    expect(cell.textContent).toBe('quota.caller.ana-example-com');
    const css = await cssOf('budgets.css');
    // The link is the table's: the sheet has no class of its own for the name.
    expect(css).not.toContain('bud-link');
    // The meter is the kit's (ui/Meter.tsx, styles/meter.css): 6px, fully rounded, grey. The sheet draws no bar and
    // names no color or class of the kit's: the kit's meter tints the part past the mark itself.
    expect(css).not.toMatch(/bud-fill|bud-tick|bud-bar-[om]|mtr|var\(--(track|amber-dot|red-dot)\)/);
    const kit = await cssOf('../../styles/meter.css');
    expect(kit).toMatch(/\.mtr\{[^}]*height:6px;border-radius:99px;background:var\(--track\)\}/);
    expect(kit).toMatch(/\.mtr-fill\{[^}]*background:var\(--text-2\)\}/);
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
    expect(screen.getAllByRole('columnheader').map(headText)).not.toContain('Type');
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
  const named = () => screen.getAllByRole('columnheader').map(headText).filter((h) => h && h !== 'State' && h !== 'Select');
  const WHOLE = ['Name', 'Scope', 'Window', 'Used', 'Type'];

  it('shows every column from 1280px up', async () => {
    windowOf(1280);
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'fc' });
    expect(named()).toEqual(WHOLE);
  });

  it('leaves out Type under 1280px, Window under 1160px and Scope under 1020px, so the list never scrolls sideways', async () => {
    const w = windowOf(1279);
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'fc' });
    expect(named()).toEqual(['Name', 'Scope', 'Window', 'Used']);
    w.resize(1160);
    expect(named()).toEqual(['Name', 'Scope', 'Window', 'Used']);
    w.resize(1159);
    expect(named()).toEqual(['Name', 'Scope', 'Used']);
    w.resize(1020);
    expect(named()).toEqual(['Name', 'Scope', 'Used']);
    w.resize(1019);
    expect(named()).toEqual(['Name', 'Used']);
    w.resize(768);
    expect(named()).toEqual(['Name', 'Used']);
    // The state's mark and the bar stay at every width, and the columns come back with the room.
    expect(mark('fake-a-monthly').getAttribute('aria-label')).toBe('Alert');
    expect(within(rowOf('fake-a-monthly')).getByRole('meter', { name: 'fake-a-monthly used' })).toBeTruthy();
    w.resize(1440);
    expect(named()).toEqual(WHOLE);
  });

  it('offers in the columns menu only the columns the window has room for', async () => {
    windowOf(1100);
    const { user } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await screen.findByRole('link', { name: 'fc' });
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const offered = within(screen.getByRole('dialog', { name: 'Columns' })).getAllByRole('checkbox').map((b) => b.getAttribute('aria-label') ?? b.closest('label')?.textContent);
    expect(offered).toEqual(['State', 'Name', 'Scope', 'Used']);
  });

  it('lets the name give way from 768px up, so the list never scrolls sideways: its cell takes what the other columns leave, and is cut there', async () => {
    const css = await cssOf('budgets.css');
    const step = (query: string) => css.split(`@media ${query}{`)[1].split('@media')[0];
    // The table reads a cell with max-width 0 as needing no room, so the name column is the one that shrinks, down
    // to the 220px the cell keeps. What it holds may take a second line there (the row's height has room for it).
    const wide = step('(min-width:768px)');
    expect(wide).toContain('.bud .dtbl .dtbl-row > .dtbl-title{width:100%;min-width:220px;max-width:0;padding-right:2px;white-space:normal}');
    expect(wide).toContain('.bud .dtbl .dtbl-name{max-width:100%}');
    // Under 1280px the used cell gives way with the window, and takes the room of each column that goes; it never
    // gets under what the amounts need.
    expect(step('(min-width:768px) and (max-width:1279px)')).toContain('.bud .bud-used{width:clamp(260px,calc(100vw - 853px),330px)}');
    expect(step('(min-width:768px) and (max-width:1159px)')).toContain('.bud .bud-used{width:clamp(260px,calc(100vw - 750px),330px)}');
    expect(step('(min-width:768px) and (max-width:1019px)')).toContain('.bud .bud-used{width:clamp(220px,calc(100vw - 548px),330px)}');
    expect(css).not.toContain(':has(');
  });

  it("still says what a narrow row leaves out on the budget's page: its type, its window and what it counts", async () => {
    windowOf(800);
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: [...budgetDetailFixtures(), ...budgetFixtures()] });
    const page = await screen.findByRole('main');
    await waitFor(() => expect(page.textContent).toContain('WindowMonth, UTC'));
    expect(page.textContent).toContain('Dollars of calls through bobr with vendor fake-a');
    expect(within(page).getAllByText('Soft').length).toBeGreaterThan(0);
  });
});
