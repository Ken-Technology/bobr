// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { money } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { inboxItems, inboxRoutes } from './fixtures';
import { dueText, failingWord, impactText, ItemDetails, touchGroups } from './ItemDetails';
import { sentenceText } from './Sentence';
import { findTitle } from './testTitle';

const byId = (id: string) => inboxItems(new Date()).find((i) => i.id === id)!;
const day = (n: number) => new Date(Date.now() + n * 86_400_000).toISOString().slice(0, 10);

afterEach(() => vi.useRealTimers());

describe('item details', () => {
  it('says what last week cost and would have cost', () => {
    expect(impactText({ operations: 2, calls_7d: 2904, cost_usd_7d: 61.2, new_cost_usd_7d: 48.96 }))
      .toBe("$12.24 less a week: last week's 2,904 calls would have cost $48.96 in place of $61.20.");
    expect(impactText({ operations: 2, calls_7d: 1840, cost_usd_7d: 3.12, new_cost_usd_7d: 3.12 }))
      .toBe("The same cost: last week's 1,840 calls would have cost $3.12 either way.");
    expect(impactText({ operations: 0, calls_7d: 0, cost_usd_7d: 0, new_cost_usd_7d: 0 })).toBe('No calls in the last 7 days, so the new price changes no cost yet.');
    expect(impactText({ operations: 1, calls_7d: 10, cost_usd_7d: null, new_cost_usd_7d: 1 }))
      .toBe("Last week's 10 calls; what the new price changes is unknown.");
    // money's words under a dollar belong to the money format, which a separate change sets.
    expect(impactText({ operations: 0, calls_7d: 5, cost_usd_7d: 1, new_cost_usd_7d: 1.5 }))
      .toBe(`${money(0.5)} more a week: last week's 5 calls would have cost $1.50 in place of $1.00.`);
    expect(impactText({ operations: 2, calls_7d: 1840, cost_usd_7d: 3.12, new_cost_usd_7d: null }, false))
      .toBe("2 operations use it: last week's 1,840 calls cost $3.12.");
    expect(impactText({ operations: 1, calls_7d: 10, cost_usd_7d: null, new_cost_usd_7d: null }, false)).toBe('1 operation uses it: 10 calls last week.');
    expect(impactText({ operations: 1, calls_7d: 0, cost_usd_7d: 0, new_cost_usd_7d: null }, false)).toBe('1 operation uses it: no calls in the last 7 days.');
  });

  it('counts days to a date', () => {
    const now = new Date('2026-12-15T18:00:00Z');
    expect(dueText('2027-01-15', now)).toEqual({ text: 'In 31 days', soon: true });
    expect(dueText('2026-12-16', now)).toEqual({ text: 'Tomorrow', soon: true });
    expect(dueText('2026-12-15', now)).toEqual({ text: 'Today', soon: true });
    expect(dueText('2026-12-14', now)).toEqual({ text: 'Yesterday', soon: false });
    expect(dueText('2026-12-12', now)).toEqual({ text: '3 days ago', soon: false });
  });

  it('groups what an item touches by kind', () => {
    expect(touchGroups([
      { kind: 'operation', name: 'a' }, { kind: 'group', name: 'g' }, { kind: 'operation', name: 'b' },
      { kind: 'operation', name: 'c' }, { kind: 'operation', name: 'd' }, { kind: 'operation', name: 'e' },
    ])).toEqual([
      { kind: 'operation', noun: 'operations', names: ['a', 'b', 'c'], more: 2 },
      { kind: 'group', noun: 'group', names: ['g'], more: 0 },
    ]);
    expect(touchGroups([{ kind: 'rate_limit', name: 'r' }, { kind: 'eval_run', name: 'x' }, { kind: 'eval_run', name: 'y' }, { kind: 'new_thing', name: 'n' }]))
      .toEqual([
        { kind: 'rate_limit', noun: 'rate limit', names: ['r'], more: 0 },
        { kind: 'eval_run', noun: 'runs', names: ['x', 'y'], more: 0 },
        { kind: 'new_thing', noun: 'new thing', names: ['n'], more: 0 },
      ]);
  });

  it('marks a guess, a copied price and a price set by hand', () => {
    const version = byId('new_version:fake-b/small-1-1214:small-1');
    render(<ItemDetails item={version} />);
    const guess = screen.getByText('A guess from its name');
    expect([guess.className, guess.getAttribute('title')])
      .toEqual(['chip sm ol', 'bobr matched the id by its name and a later stamp; no catalog names it the successor']);
    const copied = screen.getByText('Price not confirmed');
    expect([copied.className, copied.getAttribute('title')]).toEqual(['chip warn sm', 'Copied from the model it replaces until a catalog lists a price']);
    // The impact is small-1's calls and cost as its model page reads them; support.classify, lead.fit and support.draft run it.
    expect(impactText(version.impact!, false)).toMatch(/^3 operations use it: last week's [\d,]+ calls cost \$[\d,]+\.\d\d\.$/);
    expect(screen.getByText(impactText(version.impact!, false))).toBeTruthy();
    expect(screen.queryByText('Price set by hand')).toBeNull();
  });

  it('marks a new model with no price as having none, not as copied', () => {
    render(<ItemDetails item={{ ...byId('new_model:fake-a/nimbus-2'), price_confirmed: false }} />);
    expect(screen.getByText('No price yet').getAttribute('title')).toBe('No catalog lists a price for it yet, so its calls would be recorded at no cost');
    expect(screen.queryByText('Price not confirmed')).toBeNull();
  });

  it('names project settings without a name, and kinds with no page as text', () => {
    const it0 = inboxItems(new Date()).find((i) => i.kind === 'budget')!;
    const { container } = render(<ItemDetails item={{ ...it0, touches: [{ kind: 'settings', name: 'project' }, { kind: 'family', name: 'swift' }] }} />);
    expect(container.querySelector('.ib-meta')?.textContent).toBe('Touchesproject settings; family swift');
    expect(screen.queryAllByRole('link')).toHaveLength(0);
    expect(container.querySelector('.mono')).toBeNull(); // a name with no page is plain words
  });

  it('says what an item touches only when that names an object its sentence does not', () => {
    const key = inboxItems(new Date()).find((i) => i.kind === 'vendor_key')!;
    expect(key.title).toMatch(/^fake-c /);
    const { container, rerender } = render(<ItemDetails item={key} />);
    expect(container.querySelector('.ib-touch')).toBeNull();
    rerender(<ItemDetails item={{ ...key, touches: [...key.touches, { kind: 'operation', name: 'support.reply' }] }} />);
    expect(container.querySelector('.ib-touch')?.textContent).toBe('Touchesvendor fake-c; operation support.reply');
    // Project settings are never a name in a sentence: they always say something new.
    rerender(<ItemDetails item={{ ...key, touches: [{ kind: 'settings', name: 'project' }] }} />);
    expect(container.querySelector('.ib-touch')?.textContent).toBe('Touchesproject settings');
  });

  it('draws nothing for an item with no marks, touches or impact', () => {
    const { container } = render(<ItemDetails item={byId('catalog_review:14')} />);
    expect(container.innerHTML).toBe('');
  });

  it('draws the details in the list, names as links', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    const title = 'fake-a lowered the price of large-1: input $3.00 -> $2.40, output $15.00 -> $12.00 per 1M tokens. You set this price by hand.';
    const row = (await findTitle(title)).closest('tr') as HTMLElement;
    expect(within(row).getByText('Price set by hand').className).toBe('chip sm ol');
    expect(row.querySelector('.ib-meta')?.textContent).toBe('Touchesoperations support.reply and agents.plan');
    expect(within(row).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    // The impact is large-1's calls and cost as its model page reads them, the fake-a calls at the new price.
    const impact = byId('price_change:large-1:fake-a:3f9a0c1b2d4e').impact!;
    expect(impactText(impact)).toMatch(/^\$[\d,.]+ less a week: last week's [\d,]+ calls would have cost \$[\d,.]+ in place of \$[\d,.]+\.$/);
    const cost = row.querySelector('.ib-title')!.nextElementSibling as HTMLElement;
    expect([cost.className, cost.textContent]).toEqual(['ib-cost', impactText(impact)]);
    const guess = (await findTitle(/^fake-b lists small-1-1214/)).closest('tr') as HTMLElement;
    const version = byId('new_version:fake-b/small-1-1214:small-1');
    const gcost = guess.querySelector('.ib-title')!.nextElementSibling as HTMLElement;
    expect([gcost.className, gcost.textContent]).toEqual(['ib-cost', impactText(version.impact!, false)]);
    expect(guess.querySelectorAll('.ib-cost')).toHaveLength(1);
    expect(within(guess).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
    const retiring = (await findTitle(/^mid-1 retires on/)).closest('tr') as HTMLElement;
    expect(within(retiring).getByText('In 31 days').className).toBe('chip warn sm');
  });

  // A state is said once: the row's red mark says it fails, so no red chip repeats it. What fails is a plain word
  // that starts the row's last line.
  it('says what fails now in a plain word on the last line of an open item, never in a red chip beside the red mark', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    const key = (await findTitle(/^fake-c has refused/)).closest('tr') as HTMLElement;
    expect(within(key).getByRole('img', { name: 'Failing' }).getAttribute('data-tone')).toBe('fail');
    const word = within(key).getByText('Calls failing');
    expect([word.className, word.parentElement!.className]).toEqual(['ib-state', 'ib-sub']);
    expect(word.parentElement!.textContent).toMatch(/^Calls failing · Vendors · Check: Vendor keys · /);
    const alert = inboxItems(new Date()).find((i) => i.kind === 'alert')!;
    const row = (await findTitle(alert.title)).closest('tr') as HTMLElement;
    expect(within(row).getByText('Firing').className).toBe('ib-state');
    expect(screen.getAllByText('Calls failing')).toHaveLength(1);
    expect(document.querySelector('.ib-list .chip.fail')).toBeNull();
    // An item that waits for a decision has no such word.
    const waits = (await findTitle(/^mid-1 retires on/)).closest('tr') as HTMLElement;
    expect(waits.querySelector('.ib-state')).toBeNull();
  });

  it('says no failing word of an item that is no longer open', () => {
    const key = inboxItems(new Date()).find((i) => i.kind === 'vendor_key')!;
    expect(failingWord(key)).toBe('Calls failing');
    expect(failingWord({ ...key, state: 'dismissed' })).toBeUndefined();
    expect(failingWord(byId('catalog_review:14'))).toBeUndefined();
    // The lines under the sentence hold no chip for it either way.
    const { container } = render(<ItemDetails item={key} />);
    expect(container.querySelector('.chip.fail')).toBeNull();
    expect(screen.queryByText('Calls failing')).toBeNull();
  });
});

describe('item details, edges', () => {
  it('writes the impact sentence for one operation, no calls, a rounding-sized change and big numbers', () => {
    expect(impactText({ operations: 1, calls_7d: 3, cost_usd_7d: 2, new_cost_usd_7d: 1 }))
      .toBe("$1.00 less a week: last week's 3 calls would have cost $1.00 in place of $2.00.");
    expect(impactText({ operations: 1, calls_7d: 1, cost_usd_7d: 2, new_cost_usd_7d: 1 }))
      .toBe("$1.00 less a week: last week's 1 call would have cost $1.00 in place of $2.00.");
    expect(impactText({ operations: 2, calls_7d: 0, cost_usd_7d: 0, new_cost_usd_7d: 0 })).toBe('No calls in the last 7 days, so the new price changes no cost yet.');
    expect(impactText({ operations: 1, calls_7d: 4, cost_usd_7d: 3.12, new_cost_usd_7d: 3.124 }))
      .toBe("The same cost: last week's 4 calls would have cost $3.12 either way.");
    expect(impactText({ operations: 0, calls_7d: 9, cost_usd_7d: 1, new_cost_usd_7d: null }))
      .toBe("Last week's 9 calls cost $1.00; what they would cost at the new price is unknown.");
    expect(impactText({ operations: 1200, calls_7d: 1234567, cost_usd_7d: 2469, new_cost_usd_7d: 1234.5 }))
      .toBe("$1,234.50 less a week: last week's 1,234,567 calls would have cost $1,234.50 in place of $2,469.00.");
  });

  it('draws a date that has passed in neutral, and one ahead in amber', () => {
    const base = byId('catalog_review:14');
    const { unmount } = render(<ItemDetails item={{ ...base, due: day(-3) }} />);
    const past = screen.getByText('3 days ago');
    expect(past.className).toBe('chip sm');
    unmount();
    render(<ItemDetails item={{ ...base, due: day(1) }} />);
    expect(screen.getByText('Tomorrow').className).toBe('chip warn sm');
  });

  it('links each kind that has a page to that page, and opens no hover card', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const base = byId('catalog_review:14');
    render(<ItemDetails item={{ ...base, touches: [
      { kind: 'model', name: 'small-1' }, { kind: 'vendor', name: 'fake-a' }, { kind: 'budget', name: 'fake-a-monthly' },
      { kind: 'alert', name: 'support-errors' }, { kind: 'judge', name: 'tone' }, { kind: 'eval_run', name: 'run-q2' },
      { kind: 'override', name: 'acme/support.reply' },
    ] }} />);
    const href = (name: string) => screen.getByRole('link', { name }).getAttribute('href');
    expect(href('small-1')).toBe('#/models/small-1');
    expect(href('fake-a')).toBe('#/vendors/fake-a');
    expect(href('fake-a-monthly')).toBe('#/budget/fake-a-monthly');
    expect(href('support-errors')).toBe('#/alerts/support-errors');
    expect(href('tone')).toBe('#/judges/tone');
    expect(href('run-q2')).toBe('#/evals/runs/run-q2');
    // Only an id is in the code font: the run. A model's name is a name.
    expect([...document.querySelectorAll('.ib-meta .mono')].map((e) => e.textContent)).toEqual(['run-q2']);
    expect(screen.getAllByRole('link')).toHaveLength(6);
    expect(document.querySelector('.ib-meta')?.textContent)
      .toBe('Touchesmodel small-1; vendor fake-a; budget fake-a-monthly; alert support-errors; judge tone; run run-q2; override acme/support.reply');
    fireEvent.mouseEnter(screen.getByRole('link', { name: 'small-1' }));
    await act(async () => {
      vi.advanceTimersByTime(600);
    });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('leaves the title, the time and the actions of a row as they were, and marks nothing on a confirmed price', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    const title = 'fake-a lowered the price of large-1: input $3.00 -> $2.40, output $15.00 -> $12.00 per 1M tokens. You set this price by hand.';
    const row = (await findTitle(title)).closest('tr') as HTMLElement;
    expect(row.querySelector('.ib-title')?.textContent).toBe(sentenceText(title));
    expect(within(row).getByText('5 h ago')).toBeTruthy();
    expect(within(row).getAllByRole('button').map((b) => b.textContent)).toEqual(['Use this price', 'Always follow', 'Dismiss']);
    const confirmed = (await findTitle(/^fake-a lists fake-a\/nimbus-2/)).closest('tr') as HTMLElement;
    expect(confirmed.querySelector('.ib-marks')).toBeNull();
    expect(confirmed.querySelector('.ib-meta')).toBeNull();
  });
});
