// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import { dateShort, NONE } from '../../lib/format';
import type { FixtureRoute } from '../../fixtures/transport';
import { findScreen } from '../../shell/screens';
import { sectionOf } from '../../shell/sections';
import { renderWithApp } from '../../test/render';
import { retiringRows, reviewRoutes } from './fixtures';
import type { ReviewItem } from './types';

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const GUARD_PRICE =
  'The catalog source demo needs a check: offer fake-a/swift-3 input price would change from $3.00 to $3,000.00: more than 3x, and outside 0.001 to 1000 USD per million tokens.';
const GUARD_SHRINK = 'The catalog source demo needs a check: the source shrank from 4 to 2 models, below 80% of its last good run 6.';
// ACCEPT is any accept button: its words say what accepting does to the item's kind.
const ACCEPT = /^(Map this id|Write this price|Run without guards|Keep the current model|Keep this link)$/;
// REJECT is any reject button: its words say what rejecting does to the item, never the bare verb.
const REJECT = /^(Reject this id|Keep the current price|Reject the change|Dismiss)$/;
const UNDO = 'A later catalog run does not open this id again, so it stays rejected until someone reopens it.';

// itemOf is the queue row whose subject is subject: the stored key, which is its label's tooltip.
const subjectEl = (subject: string) =>
  [...document.querySelectorAll('.rv-subject')].find((e) => e.getAttribute('title') === subject) as HTMLElement | undefined;
const itemOf = (subject: string) => {
  const el = subjectEl(subject);
  if (!el) throw new Error(`no review item ${subject}`);
  return el.closest('.rv-item') as HTMLElement;
};
const findItem = (subject: string) => waitFor(() => itemOf(subject));
const subjects = () => [...document.querySelectorAll('.rv-subject')].map((e) => e.getAttribute('title'));
const sentenceOf = (subject: string) => itemOf(subject).querySelector('.rv-sentence')?.textContent;
// subOf is a row's last line: its kind, what it is about and when it opened.
const subOf = (subject: string) => itemOf(subject).querySelector('.rv-sub')?.textContent;
// markOf is a row's status mark, first in the row: what it says and its tone.
const markOf = (subject: string) => {
  const mark = within(itemOf(subject)).getAllByRole('img')[0];
  return [mark.getAttribute('aria-label'), mark.getAttribute('data-tone')];
};
// formOf is the one decide form that is open, in the row under its item's.
const formOf = () => {
  const el = document.querySelector('.rv-form');
  if (!el) throw new Error('no decide form is open');
  return el as HTMLElement;
};
const noteOf = () => within(formOf()).getByLabelText('Note (optional)');
const submitOf = (name: string | RegExp) => within(formOf()).getByRole('button', { name });
const waits = (el: HTMLElement) => el.getAttribute('aria-disabled') === 'true';
// showOf is a choice of the Show switch, which may end in its count: "Open 10".
const showOf = (name: string) => within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: new RegExp(`^${name}`) });
const listAsks = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/catalog/review');
const lists = (calls: ApiRequest[]) => listAsks(calls).length;
const retiringAsks = (calls: ApiRequest[]) => calls.filter((c) => c.path === '/admin/v1/catalog/retiring').map((c) => c.query.get('within_days'));
const models = () => within(screen.getByRole('table', { name: 'Retiring models' })).getAllByRole('rowheader').map((e) => e.textContent);
const rowOf = (model: string) => screen.getByRole('link', { name: model }).closest('tr') as HTMLElement;
// count is the list's count, in its footer.
const count = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;
// toastOf is the toast that says text. The list's count is a status too, so the toast is looked for among the toasts.
const toastOf = (text: string) => waitFor(() => {
  const found = [...document.querySelectorAll('.toasts .toast')].find((t) => t.querySelector('.toast-m')?.textContent === text);
  if (!found) throw new Error(`no toast says ${text}`);
  return found as HTMLElement;
});
const linkIn = (el: HTMLElement, name: string) => within(el).getByRole('link', { name }).getAttribute('href');

describe('review screen', () => {
  it('is a tab of Models', () => {
    expect(findScreen('review')?.nav).toBeUndefined();
    expect(sectionOf('review')?.label).toBe('Models');
  });

  it('is reached by its own tab of Models, with no scope switch in the toolbar', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    const tabs = screen.getByRole('navigation', { name: 'Models' });
    expect(within(tabs).getAllByRole('link').map((a) => (a.firstChild?.textContent ?? '').trim())).toEqual(['Models', 'Vendors', 'Catalog', 'Families', 'Review']);
    // Its tab says how many items are open, the number the Show switch has.
    const open = within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { pressed: true }).textContent!.replace('Open ', '');
    await waitFor(() => expect(within(tabs).getByRole('link', { current: 'page' }).textContent).toBe(`Review ${open}`));
    expect(within(tabs).getByRole('link', { name: 'Families' }).getAttribute('href')).toBe('#/families');
    expect(screen.queryByRole('group', { name: 'Catalog' })).toBeNull();
    expect(screen.getByRole('navigation', { name: 'Breadcrumb' }).textContent).toBe('demo/Models/Review');
  });

  it('lists each item as a sentence, with no help line over the list', async () => {
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    expect(document.querySelector('.rv-how')).toBeNull();
    expect(screen.queryByText(/Close item/)).toBeNull();
    expect(subjects()).toEqual([
      'demo:size',
      'demo:offer:fake-a/swift-3 price.input',
      'family:cirrus:nimbus/cirrus-1',
      'family:swift:acme/swift-4b',
      'family:swift:acme/swift-4',
      'fake-b/mid-1-b',
      'fake-a/swift-2-0611',
      'fake-a/Swift-2',
      'fake-a/swift-latest',
      'offer:fake-a/swift-3',
    ]);
    expect(sentenceOf('demo:offer:fake-a/swift-3 price.input')).toBe(GUARD_PRICE);
    expect(sentenceOf('demo:size')).toBe(GUARD_SHRINK);
    expect(sentenceOf('family:swift:acme/swift-4')).toBe(
      'Family swift will not move to acme/swift-4 on its own: acme/swift-4 lacks tools, which large-1 has.',
    );
    expect(sentenceOf('offer:fake-a/swift-3')).toBe(
      'Two sources link fake-a/swift-3 to different catalog models: bobr kept acme/swift-3 and set acme/swift-3-mini aside.',
    );
    expect(sentenceOf('fake-a/Swift-2')).toBe('fake-a lists Swift-2, and no catalog model matches it.');
    // The kind is words in the row's last line, before what the item is about and when it opened. No pill.
    expect(subOf('fake-a/Swift-2')).toMatch(/^No catalog match · fake-a\/Swift-2 fake-a · /);
    expect(subOf('demo:size')).toMatch(/^Source to check · Source demo, size check · /);
    expect(subOf('family:swift:acme/swift-4')).toMatch(/^Family held · swift large-1 acme\/swift-4 · /);
    expect(subOf('family:cirrus:nimbus/cirrus-1')).toMatch(/^Test calls fail · cirrus fake-b nimbus\/cirrus-1 · /);
    expect(itemOf('fake-a/Swift-2').querySelector('.rv-sub time')?.getAttribute('datetime')).toBe('2026-11-24T08:00:01Z');
    expect(document.querySelector('.rv .pill')).toBeNull();
    // Each row leads with its status mark, as an inbox row: an open item waits, and failing test calls are red.
    expect(markOf('fake-a/swift-latest')).toEqual(['Waiting', 'warn']);
    expect(markOf('family:swift:acme/swift-4')).toEqual(['Waiting', 'warn']);
    expect(markOf('family:cirrus:nimbus/cirrus-1')).toEqual(['Failing', 'fail']);
    expect(itemOf('fake-a/Swift-2').firstElementChild?.className).toContain('dtbl-ic');
    expect(screen.queryByText('unmatched')).toBeNull();
    expect(within(itemOf('fake-a/swift-latest')).getByText(
      'It is a moving alias: its target changes without notice, so it cannot be mapped. Reject it.',
    )).toBeTruthy();
    expect(within(itemOf('family:cirrus:nimbus/cirrus-1')).getByText('three probes in a row failed on fake-b: unavailable, HTTP 500')).toBeTruthy();
    expect(within(itemOf('fake-a/swift-latest')).queryByText('Vendor: fake-a')).toBeNull();
    expect(within(itemOf('demo:size')).queryByText('Run 7')).toBeNull();
    // The shared catalog's item says so in words on its last line, not in a tooltip.
    const shared = within(itemOf('offer:fake-a/swift-3')).getByText('Shared catalog');
    expect(shared.getAttribute('title')).toBeNull();
    expect(shared.parentElement!.className).toBe('rv-sub');
    expect(subOf('offer:fake-a/swift-3')).toMatch(/^Sources disagree · Offer fake-a\/swift-3 acme\/swift-3 acme\/swift-3-mini · Shared catalog · /);
    expect(screen.queryByText('server')).toBeNull();
    expect(screen.getAllByText('Shared catalog')).toHaveLength(1);
    expect(screen.queryByText('fake-b/swift-x')).toBeNull();
    expect(screen.getByRole('group', { name: 'Show' })).toBeTruthy();

    await user.click(showOf('All'));
    const resolved = await findItem('fake-b/swift-x');
    expect(subjects()).toHaveLength(11);
    expect(subjects()[10]).toBe('fake-b/swift-x');
    expect(markOf('fake-b/swift-x')).toEqual(['Rejected', 'off']);
    expect(resolved.querySelector('.rv-res')?.textContent).toMatch(/^Rejected by ana@example\.com · /);
    expect(resolved.querySelector('.rv-res time')?.getAttribute('datetime')).toBe('2026-11-21T10:30:00Z');
    // The reason a person gave is the kit's note.
    expect(resolved.querySelector('.rv-why')?.textContent).toBe('Reason: not a real model');
    expect(resolved.querySelector('.rv-why')?.className).toBe('note rv-why');
    expect(subOf('fake-b/swift-x')).toMatch(/^No catalog match · fake-b\/swift-x fake-b · Opened /);
    expect(resolved.querySelector('.rv-undo')?.textContent).toBe(UNDO);
    // The inbox reads open items only, so a decided id does not say the inbox counts it.
    expect(resolved.querySelector('.rv-routed')?.textContent).toBe('No route of this project sends this id, so it prices no call.');
    expect(within(resolved).getAllByRole('button').map((b) => b.textContent)).toEqual(['Reopen']);
    expect(location.hash).toContain('status=all');
  });

  it('picks Open, All or Retiring with one switch at the left of the row', async () => {
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    const show = screen.getByRole('group', { name: 'Show' });
    expect(within(show).getAllByRole('button').map((b) => b.textContent)).toEqual(['Open 10', 'All', 'Retiring']);
    // One toolbar, which starts with what this page shows: the tab row says where the page is.
    const bar = screen.getByRole('toolbar', { name: 'Review' });
    expect(bar.firstElementChild?.firstElementChild).toBe(show);
    expect(screen.queryByRole('navigation', { name: 'Catalog' })).toBeNull();
    expect(showOf('Open').getAttribute('aria-pressed')).toBe('true');
    // The queue has no columns and no row height to pick.
    expect(within(bar).queryByRole('button', { name: 'Columns' })).toBeNull();
    // Nothing is created here: the page has no filled button.
    expect(document.querySelector('.rv .btn.pri')).toBeNull();
    expect(screen.queryByRole('group', { name: 'View' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Status' })).toBeNull();
    await user.click(showOf('Retiring'));
    await waitFor(() => expect(location.hash).toBe('#/review?view=retiring'));
    await user.click(showOf('All'));
    await waitFor(() => expect(location.hash).toBe('#/review?status=all'));
    await user.click(showOf('Open'));
    await waitFor(() => expect(location.hash).toBe('#/review'));
  });

  it('counts the choices of the Show switch that it has read, as the inbox counts its own', async () => {
    const texts = () => within(screen.getByRole('group', { name: 'Show' })).getAllByRole('button').map((b) => b.textContent);
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    // Open's list says how many are open; All's count is not known until All was read.
    expect(texts()).toEqual(['Open 10', 'All', 'Retiring']);
    expect(showOf('Open').querySelector('.rv-n')?.textContent).toBe('10');
    await user.click(showOf('All'));
    await findItem('fake-b/swift-x');
    expect(texts()).toEqual(['Open 10', 'All 11', 'Retiring']);
    // Back on Open the switch keeps what it read. A search does not change a count: it counts the list, not the matches.
    await user.click(showOf('Open'));
    await waitFor(() => expect(subjects()).toHaveLength(10));
    await user.type(screen.getByLabelText('Search review items'), 'swift-latest');
    await waitFor(() => expect(subjects()).toEqual(['fake-a/swift-latest']));
    expect(texts()).toEqual(['Open 10', 'All 11', 'Retiring']);
  });

  it('opens one decide form at a time, in the row under its item', async () => {
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const row = await findItem('fake-a/Swift-2');
    const map = within(row).getByRole('button', { name: 'Map this id' });
    expect(map.getAttribute('aria-expanded')).toBe('false');
    await user.click(map);
    expect(document.querySelectorAll('.rv-form')).toHaveLength(1);
    expect(formOf().getAttribute('aria-label')).toBe('Map this id fake-a/Swift-2');
    expect(formOf().closest('tr')).toBe(row.nextElementSibling);
    expect(map.getAttribute('aria-expanded')).toBe('true');
    expect(map.getAttribute('aria-controls')).toBe(formOf().id);
    // The row keeps its buttons; the form has Cancel and the page's one filled button.
    expect(within(row).getAllByRole('button').map((b) => b.textContent)).toEqual(['Map this id', 'Reject this id']);
    expect(within(formOf()).getAllByRole('button').map((b) => b.textContent)).toEqual(['Cancel', 'Map this id']);
    expect(document.querySelectorAll('.rv .btn.pri')).toHaveLength(1);

    // Another row's button moves the form there: two are never open together.
    const other = itemOf('fake-a/swift-latest');
    await user.click(within(other).getByRole('button', { name: 'Reject this id' }));
    expect(document.querySelectorAll('.rv-form')).toHaveLength(1);
    expect(formOf().getAttribute('aria-label')).toBe('Reject this id fake-a/swift-latest');
    expect(formOf().closest('tr')).toBe(other.nextElementSibling);
    expect(map.getAttribute('aria-expanded')).toBe('false');
    expect(document.querySelectorAll('.rv .btn.pri')).toHaveLength(1);

    // The row's other action replaces its form, and the open button closes it.
    await user.click(within(row).getByRole('button', { name: REJECT }));
    expect(formOf().getAttribute('aria-label')).toBe('Reject this id fake-a/Swift-2');
    await user.click(within(row).getByRole('button', { name: REJECT }));
    expect(document.querySelector('.rv-form')).toBeNull();
    expect(document.querySelector('.rv .btn.pri')).toBeNull();
  });

  it('gives a form the keyboard when it opens, and Escape or Cancel gives it back to the button', async () => {
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const row = await findItem('fake-a/swift-latest');
    const reject = within(row).getByRole('button', { name: REJECT });
    await user.click(reject);
    expect(document.activeElement).toBe(noteOf());
    await user.keyboard('{Escape}');
    expect(document.querySelector('.rv-form')).toBeNull();
    expect(document.activeElement).toBe(reject);

    // The keyboard alone: Enter on the button opens the form, and Cancel closes it.
    await user.keyboard('{Enter}');
    expect(document.activeElement).toBe(noteOf());
    await user.click(within(formOf()).getByRole('button', { name: 'Cancel' }));
    expect(document.querySelector('.rv-form')).toBeNull();
    expect(document.activeElement).toBe(reject);

    // An unmatched id starts at its identity: the picked suggestion, or the field when bobr suggests none.
    await user.click(within(itemOf('fake-a/Swift-2')).getByRole('button', { name: 'Map this id' }));
    expect(document.activeElement).toBe(within(formOf()).getByRole('radio', { name: 'acme/swift-2' }));
    await user.click(within(itemOf('fake-b/mid-1-b')).getByRole('button', { name: 'Map this id' }));
    expect(document.activeElement).toBe(within(formOf()).getByPlaceholderText('lab/model'));
  });

  it.each([
    ['#/review', 'Open'], ['#/review?status=all', 'All'], ['#/review?view=retiring', 'Retiring'],
    ['#/review?view=retiring&status=all', 'Retiring'], ['#/review?view=queue', 'Open'],
  ])('reads the old address %s as %s', async (hash, on) => {
    renderWithApp({ hash, routes: reviewRoutes() });
    const show = await screen.findByRole('group', { name: 'Show' });
    expect(within(show).getByRole('button', { name: on }).getAttribute('aria-pressed')).toBe('true');
  });

  it('says whether a route of the project sends an unmatched id', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const routed = await findItem('fake-b/mid-1-b');
    expect(routed.querySelector('.rv-routed')?.textContent).toBe(
      'A route of this project sends this id, so mapping it lets the catalog price and describe those calls.',
    );
    expect(itemOf('fake-a/Swift-2').querySelector('.rv-routed')?.textContent).toBe(
      'No route of this project sends this id, so it prices no call. The inbox leaves it out and counts it in one line.',
    );
    expect(itemOf('demo:size').querySelector('.rv-routed')).toBeNull();
  });

  it("draws each name an item's details hold as the inbox does: a link where it has a page, an id in the code font", async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const hold = (await findItem('family:swift:acme/swift-4')).querySelector('.rv-sentence') as HTMLElement;
    expect(hold.textContent).toBe('Family swift will not move to acme/swift-4 on its own: acme/swift-4 lacks tools, which large-1 has.');
    expect([...hold.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([
      ['swift', '#/families/swift', 'ent'],
      ['acme/swift-4', '#/catalog/acme/swift-4', 'ent mono'],
      ['acme/swift-4', '#/catalog/acme/swift-4', 'ent mono'],
      ['large-1', '#/models/large-1', 'ent'],
    ]);
    // The sentence is regular weight, as the inbox's: no class of its own sets it heavier.
    expect(hold.className).toBe('rv-sentence');
    const unmatched = itemOf('fake-a/Swift-2').querySelector('.rv-sentence') as HTMLElement;
    expect(within(unmatched).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(within(unmatched).getByRole('link', { name: 'fake-a' }).className).toBe('ent');
    expect(within(unmatched).getByText('Swift-2').className).toBe('mono'); // a vendor's id has no page
    const guard = itemOf('demo:offer:fake-a/swift-3 price.input').querySelector('.rv-sentence') as HTMLElement;
    // A source's name is a word; the offer it read is an id.
    expect([...guard.querySelectorAll('.mono')].map((e) => [e.tagName, e.textContent])).toEqual([['SPAN', 'fake-a/swift-3']]);
    const conflict = itemOf('offer:fake-a/swift-3').querySelector('.rv-sentence') as HTMLElement;
    expect(within(conflict).getByRole('link', { name: 'acme/swift-3-mini' }).getAttribute('href')).toBe('#/catalog/acme/swift-3-mini');
  });

  it('keeps an id or a name whole in a row, with the mark that ends it: a phone never breaks one at its hyphen', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const failing = (await findItem('family:cirrus:nimbus/cirrus-1')).querySelector('.rv-sentence') as HTMLElement;
    expect(failing.textContent).toBe('Family cirrus will not move to nimbus/cirrus-1: its test calls on fake-b keep failing.');
    // Each is one piece that goes to the next line whole (review.css). The colon after an id is in its piece, so a
    // line never starts with it; the words between the pieces wrap as words do.
    const pieces = [...failing.childNodes].map((n) => (n.nodeType === Node.TEXT_NODE ? n.textContent : `[${n.textContent}]`)).join('');
    expect(pieces).toBe('Family [cirrus] will not move to [nimbus/cirrus-1:] its test calls on [fake-b] keep failing.');
    expect([...failing.children].map((c) => c.className)).toEqual(['rv-whole', 'rv-whole', 'rv-whole']);
    // The row's last line keeps an id whole the same way.
    const plain = subjectEl('fake-a/Swift-2')!.querySelector('.rv-whole') as HTMLElement;
    expect([plain.textContent, plain.firstElementChild!.className]).toEqual(['fake-a/Swift-2', 'mono']);
  });

  it('names the records an item is about as their chips on its last line, each a link to its page', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    // chips are the linked records on a row's last line: [name, address], in the order drawn.
    const chips = (subject: string) => [...itemOf(subject).querySelectorAll<HTMLAnchorElement>('.rv-sub a.chip')].map((a) => [a.textContent, a.getAttribute('href')]);
    await findItem('family:cirrus:nimbus/cirrus-1');
    // The family the item is about first, in place of the words "Family cirrus"; then the vendor and the catalog
    // model its details name. Each is the kit's tag of a linked record: an outlined chip with the kind's icon.
    expect(chips('family:cirrus:nimbus/cirrus-1')).toEqual([
      ['cirrus', '#/families/cirrus'], ['fake-b', '#/vendors/fake-b'], ['nimbus/cirrus-1', '#/catalog/nimbus/cirrus-1'],
    ]);
    expect(chips('family:swift:acme/swift-4')).toEqual([
      ['swift', '#/families/swift'], ['large-1', '#/models/large-1'], ['acme/swift-4', '#/catalog/acme/swift-4'],
    ]);
    for (const a of itemOf('family:swift:acme/swift-4').querySelectorAll('.rv-sub a.chip')) {
      expect(a.className).toBe('chip ol sm');
      expect(a.querySelector('svg')).toBeTruthy();
    }
    // The family's chip is the item's subject: the stored key is still its tooltip.
    expect(subjectEl('family:swift:acme/swift-4')!.querySelector('a.chip')!.textContent).toBe('swift');
    // A vendor's id has no page: it stays an id in the code font, beside its vendor's chip.
    expect(chips('fake-a/Swift-2')).toEqual([['fake-a', '#/vendors/fake-a']]);
    expect(subjectEl('fake-a/Swift-2')!.querySelector('.mono')!.textContent).toBe('fake-a/Swift-2');
    // A source has no page either: a guard's row names it in words and has no chip.
    expect(chips('demo:size')).toEqual([]);
  });

  it("starts every row's outlined button at one place: the actions are a column read from its left (its one width is the stylesheet's)", async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('demo:size');
    const table = screen.getByRole('table', { name: 'Review items' });
    // The column is not right-aligned: its header stands over the buttons' first, and the buttons start there.
    const head = within(table).getByRole('columnheader', { name: 'Action' });
    expect(head.classList.contains('r')).toBe(false);
    for (const acts of table.querySelectorAll('.rv-acts')) expect(acts.closest('td')!.classList.contains('r')).toBe(false);
  });

  it("labels each item's key in words, with the stored key as its tooltip", async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    const label = (s: string) => subjectEl(s)!.textContent;
    // A family is its chip: the chip's icon says what it is, so the word "Family" is not written before it.
    expect(label('family:cirrus:nimbus/cirrus-1')).toBe('cirrus');
    expect(label('family:swift:acme/swift-4b')).toBe('swift');
    expect(label('demo:size')).toBe('Source demo, size check');
    expect(label('demo:offer:fake-a/swift-3 price.input')).toBe('Source demo, price check');
    expect(label('offer:fake-a/swift-3')).toBe('Offer fake-a/swift-3');
    expect(label('fake-a/Swift-2')).toBe('fake-a/Swift-2');
    // A family's and a source's name are in the text face, as in the sentence; an id is in the code font.
    expect(subjectEl('family:cirrus:nimbus/cirrus-1')!.querySelector('.mono')).toBeNull();
    expect(subjectEl('demo:size')!.querySelector('.mono')).toBeNull();
    expect(subjectEl('fake-a/Swift-2')!.querySelector('.mono')!.textContent).toBe('fake-a/Swift-2');
    expect(subjectEl('offer:fake-a/swift-3')!.querySelector('.mono')!.textContent).toBe('fake-a/swift-3');
  });

  it('shows the subject when an item has no sentence', async () => {
    const bare = { id: 2, project: 'demo', kind: 'hold', subject: 'family:x:a/b', details: {}, status: 'open', opened_at: '2026-11-24T08:00:00Z' };
    renderWithApp({ hash: '#/review', routes: reviewRoutes({ items: [bare as unknown as ReviewItem] }) });
    const row = await findItem('family:x:a/b');
    expect(row.querySelector('.rv-sentence')?.textContent).toBe('family:x:a/b');
  });

  it('reopens a rejected unmatched id', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ hash: '#/review?status=all', routes: [signedInAs('change'), ...reviewRoutes({ writes })] });
    const row = await findItem('fake-b/swift-x');
    await user.click(within(row).getByRole('button', { name: 'Reopen' }));
    expect(formOf().querySelector('p')?.textContent).toBe(
      'Reopening puts this id back in the queue as an open item: then it can be accepted, which maps it, or rejected again.',
    );
    await user.type(noteOf(), 'a real model after all');
    await user.type(within(formOf()).getByLabelText('On behalf of'), 'TICKET-9');
    const before = lists(calls);
    await user.click(submitOf('Reopen'));
    await waitFor(() => expect(lists(calls)).toBe(before + 1));
    expect(await toastOf('Reopened the review item about fake-b/swift-x.')).toBeTruthy();
    // The next list holds what the toast said: the id is open again, with the button a person who changes gets.
    await waitFor(() => expect(markOf('fake-b/swift-x')).toEqual(['Waiting', 'warn']));
    expect(within(itemOf('fake-b/swift-x')).getAllByRole('button').map((b) => b.textContent)).toEqual(['Reject this id']);
    expect(writes).toHaveLength(1);
    expect(writes[0].method).toBe('POST');
    expect(writes[0].path).toBe('/admin/v1/catalog/review/5/reject');
    expect(writes[0].query.get('undo')).toBe('true');
    expect(writes[0].body).toBeUndefined();
    expect(writes[0].headers['X-Bobr-Reason']).toBe('a real model after all');
    expect(writes[0].headers['X-Bobr-On-Behalf-Of']).toBe('TICKET-9');
  });

  it('shows the refusal of a reopen', async () => {
    const refuse: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/catalog/review/5/reject',
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'reopening an unmatched needs the admin role in project demo' } } }),
    };
    const { user } = renderWithApp({ hash: '#/review?status=all', routes: [refuse, ...reviewRoutes()] });
    const row = await findItem('fake-b/swift-x');
    await user.click(within(row).getByRole('button', { name: 'Reopen' }));
    await user.click(submitOf('Reopen'));
    const said = await within(formOf()).findByRole('alert');
    expect(said.textContent).toBe('reopening an unmatched needs the admin role in project demo');
    expect(said.className).toBe('dlg-err');
    // A refusal stays in the form and says no toast.
    expect(document.querySelector('.toasts .toast')).toBeNull();
  });

  it('tells a reader who reopens a rejected id', async () => {
    renderWithApp({ hash: '#/review?status=all', routes: [signedInAs('read'), ...reviewRoutes()] });
    const row = await findItem('fake-b/swift-x');
    expect(row.querySelector('.rv-undo')?.textContent).toBe(`${UNDO} A person with the change role can reopen it.`);
    expect(within(row).queryByRole('button')).toBeNull();
  });

  it('asks the server for the items of the status it shows', async () => {
    const { calls, user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    expect(listAsks(calls).map((c) => c.query.get('status'))).toEqual(['open']);
    await user.click(showOf('All'));
    await findItem('fake-b/swift-x');
    expect(listAsks(calls).map((c) => c.query.get('status'))).toEqual(['open', 'all']);
  });

  it('says what accepting each kind does', async () => {
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const saysOf = async (subject: string) => {
      const row = await findItem(subject);
      await user.click(within(row).getByRole('button', { name: ACCEPT }));
      return formOf().querySelector('p') as HTMLElement;
    };

    expect((await saysOf('fake-a/Swift-2')).textContent).toBe(
      "Accepting maps fake-a's id Swift-2 to the identity you pick, in vendor fake-a's catalog map (one audited change), then closes the item.",
    );
    const hold = await saysOf('family:swift:acme/swift-4');
    expect(hold.textContent).toBe(
      'Accepting closes this item and changes nothing else: family swift stays on large-1 and does not move to acme/swift-4. ' +
        'bobr checks again after each catalog run and opens a new item while acme/swift-4 is still held. ' +
        'To move the family anyway, use Move on the family page.',
    );
    expect(linkIn(hold, 'the family page')).toBe('#/families/swift');
    const tie = await saysOf('family:swift:acme/swift-4b');
    expect(tie.textContent).toBe(
      'Accepting closes this item and changes nothing else: family swift stays on large-1 and moves to neither model released on Nov 22, 2026. ' +
        'bobr opens a new item after the next catalog run while the tie lasts. To pick one, use Move on the family page.',
    );
    expect(linkIn(tie, 'the family page')).toBe('#/families/swift');
    expect((await saysOf('offer:fake-a/swift-3')).textContent).toBe(
      'Accepting closes this item and keeps the link bobr kept: acme/swift-3 (linked by file), not acme/swift-3-mini (linked by modelsdev). ' +
        'Nothing else changes. A later catalog run that sees the two links disagree again opens a new item. ' +
        'It needs the admin role in the catalog admin project.',
    );
    expect((await saysOf('family:cirrus:nimbus/cirrus-1')).textContent).toBe(
      'Accepting closes this item and changes nothing else: family cirrus does not move to cirrus-1 until a probe on fake-b passes. ' +
        'bobr probes again the next day (UTC), and the next failed probe opens a new item.',
    );
  });

  it('leaves out a clause whose detail is missing', async () => {
    const hold = { id: 1, project: 'demo', kind: 'hold', subject: 'family:x:a/b', details: { reason: 'held' }, status: 'open', opened_at: '2026-11-24T08:00:00Z' };
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ items: [hold as unknown as ReviewItem] }) });
    const row = await findItem('family:x:a/b');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect(formOf().querySelector('p')?.textContent).toBe(
      'Accepting closes this item and changes nothing else. bobr checks again after each catalog run and opens a new item while the model is still held.',
    );
    // The sentence links nothing. The row's one link is the chip of the family its stored key names.
    expect(row.querySelector('.rv-sentence a')).toBeNull();
    expect(within(row).getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['#/families/x']);
    expect(within(formOf()).queryByRole('link')).toBeNull();
  });

  it('offers no accept on a moving alias, whose line says why', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const row = await findItem('fake-a/swift-latest');
    expect(within(row).getByText('It is a moving alias: its target changes without notice, so it cannot be mapped. Reject it.')).toBeTruthy();
    expect(within(row).getAllByRole('button').map((b) => b.textContent)).toEqual(['Reject this id']);
  });

  it('names each accept button by what accepting does', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    const first = (subject: string) => within(itemOf(subject)).getByRole('button', { name: ACCEPT }).textContent;
    expect(first('fake-a/Swift-2')).toBe('Map this id');
    expect(first('fake-b/mid-1-b')).toBe('Map this id');
    expect(first('demo:offer:fake-a/swift-3 price.input')).toBe('Run without guards');
    expect(first('demo:size')).toBe('Run without guards');
    for (const s of ['family:swift:acme/swift-4', 'family:swift:acme/swift-4b', 'offer:fake-a/swift-3', 'family:cirrus:nimbus/cirrus-1']) {
      expect(first(s)).toBe(s.startsWith('offer:') ? 'Keep this link' : 'Keep the current model');
    }
  });

  // "Keep as is" beside "Reject" read as one choice. Each button now says what it does to this item.
  it('names the two choices of a row as different things, by what each does to the item', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    const pair = (subject: string) => within(itemOf(subject)).getAllByRole('button').map((b) => b.textContent);
    expect(pair('fake-a/Swift-2')).toEqual(['Map this id', 'Reject this id']);
    expect(pair('demo:offer:fake-a/swift-3 price.input')).toEqual(['Keep the current price', 'Run without guards']);
    expect(pair('demo:size')).toEqual(['Reject the change', 'Run without guards']);
    expect(pair('family:swift:acme/swift-4')).toEqual(['Keep the current model', 'Dismiss']);
    expect(pair('family:swift:acme/swift-4b')).toEqual(['Keep the current model', 'Dismiss']);
    expect(pair('family:cirrus:nimbus/cirrus-1')).toEqual(['Keep the current model', 'Dismiss']);
    expect(pair('offer:fake-a/swift-3')).toEqual(['Keep this link', 'Dismiss']);
    // No row offers the bare verb or the words that read as one choice.
    const all = screen.getAllByRole('button').map((b) => b.textContent);
    expect(all).not.toContain('Reject');
    expect(all).not.toContain('Keep as is');
  });

  it('draws the second choice as a quiet text button, last in the row', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    const buttons = within(itemOf('family:swift:acme/swift-4')).getAllByRole('button');
    expect(buttons.map((b) => b.textContent)).toEqual(['Keep the current model', 'Dismiss']);
    expect(buttons[1].classList.contains('gh')).toBe(true);
    expect(buttons[0].classList.contains('gh')).toBe(false);
  });

  it('outlines the action that changes nothing in every row, and keeps the one that skips a guard quiet, also on a price that would change more than 10x', async () => {
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    // $3.00 to $3,000.00. The button that keeps the stored price is first and outlined; the one that runs the source
    // without its guards is the quiet one after it. The warning is in the form.
    const row = await findItem('demo:offer:fake-a/swift-3 price.input');
    const [keep, run] = within(row).getAllByRole('button');
    expect([keep.textContent, keep.classList.contains('gh')]).toEqual(['Keep the current price', false]);
    expect([run.textContent, run.classList.contains('gh')]).toEqual(['Run without guards', true]);
    const [reject, again] = within(itemOf('demo:size')).getAllByRole('button');
    expect([reject.textContent, reject.classList.contains('gh')]).toEqual(['Reject the change', false]);
    expect([again.textContent, again.classList.contains('gh')]).toEqual(['Run without guards', true]);
    // Every open row that offers two: the first outlined, the second quiet.
    const pairs = [...document.querySelectorAll('.rv-acts')].map((a) => [...a.querySelectorAll('button')].map((b) => b.classList.contains('gh')));
    expect(pairs.filter((x) => x.length === 2).every(([first, second]) => !first && second)).toBe(true);
    // No row outlines an action that skips a guard or writes a held price.
    const outlined = [...document.querySelectorAll('.rv-acts button:not(.gh)')].map((b) => b.textContent);
    expect(outlined).not.toContain('Run without guards');
    expect(outlined).not.toContain('Write this price');
    // The form that would skip the guard says how large the change is, as a warning, before its button.
    await user.click(run);
    const warn = formOf().querySelector('.note.warn') as HTMLElement;
    expect(warn.textContent).toBe('This price would change 1,000x. Check the source before you skip its guards.');
    await user.click(within(row).getByRole('button', { name: 'Keep the current price' }));
    expect(formOf().querySelector('.note.warn')).toBeNull();
  });

  it('outlines keeping a held price whatever it would change by, and warns only in the form of one that moves more than 10x', async () => {
    const held = { id: 34, project: '', kind: 'guard', subject: 'demo:offer:demo-a/swift-3 price', status: 'open', opened_at: '2026-11-24T09:00:00Z',
      details: { run_id: 7, source: 'demo', guard: 'price', scope: 'price', offer: 'demo-a/swift-3', stored: { input: 2.4, output: 12 }, price: { input: 24, output: 12 },
        text: 'offer demo-a/swift-3 price.input would change from 2.4 to 24: more than 3x' } };
    const big = { ...held, id: 35, subject: 'demo:offer:demo-a/swift-4 price',
      details: { ...held.details, offer: 'demo-a/swift-4', stored: { input: 2.4, output: 12 }, price: { input: 0.02, output: 12 }, text: 'offer demo-a/swift-4 price.input would change from 2.4 to 0.02: more than 3x' } };
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ items: [held, big] as unknown as ReviewItem[] }) });
    const row = await findItem('demo:offer:demo-a/swift-3 price');
    const buttons = within(row).getAllByRole('button');
    expect(buttons.map((b) => [b.textContent, b.classList.contains('gh')])).toEqual([['Keep the current price', false], ['Write this price', true]]);
    // A fall counts as a rise does: 2.4 to 0.02 is 120x. Its row is drawn as the other is, and its form warns.
    const far = within(itemOf('demo:offer:demo-a/swift-4 price')).getAllByRole('button');
    expect(far.map((b) => [b.textContent, b.classList.contains('gh')])).toEqual([['Keep the current price', false], ['Write this price', true]]);
    await user.click(buttons[1]);
    expect(formOf().querySelector('.note.warn')).toBeNull();
    await user.click(far[1]);
    expect(formOf().querySelector('.note.warn')?.textContent).toBe('This price would change 120x. Check the source before you write it.');
  });

  it('says in the form what the second choice does', async () => {
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const hold = await findItem('family:swift:acme/swift-4');
    await user.click(within(hold).getByRole('button', { name: 'Dismiss' }));
    expect(formOf().querySelector('p')?.textContent).toBe(
      'Dismissing closes this item as rejected and changes nothing else. bobr opens a new item when it sees the same cause again.');
    await user.click(within(itemOf('demo:size')).getByRole('button', { name: 'Reject the change' }));
    expect(formOf().querySelector('p')?.textContent).toBe(
      'Rejecting closes this item and writes nothing: the catalog keeps what it has. A later run of source demo that trips the guard again opens a new item.');
    await user.click(within(itemOf('demo:offer:fake-a/swift-3 price.input')).getByRole('button', { name: 'Keep the current price' }));
    expect(formOf().querySelector('p')?.textContent).toBe(
      'Rejecting keeps the stored price and closes this item. A later run of source demo that reads the refused price again opens a new item.');
    await user.click(within(itemOf('fake-a/Swift-2')).getByRole('button', { name: 'Reject this id' }));
    expect(formOf().querySelector('p')?.textContent).toBe(
      'Rejecting leaves this id unmapped and closes the item. A later catalog run does not open it again; Reopen puts it back in the queue.');
  });

  it('accepts an unmatched id with a suggestion', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ writes }) });
    const row = await findItem('fake-a/Swift-2');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect((within(formOf()).getByRole('radio', { name: 'acme/swift-2' }) as HTMLInputElement).checked).toBe(true);
    expect((within(formOf()).getByRole('radio', { name: 'Another identity' }) as HTMLInputElement).checked).toBe(false);
    await user.type(noteOf(), 'same model, other case');
    const before = lists(calls);
    await user.click(submitOf(ACCEPT));

    await waitFor(() => expect(lists(calls)).toBe(before + 1));
    expect(writes).toHaveLength(1);
    expect(writes[0].method).toBe('POST');
    expect(writes[0].path).toBe('/admin/v1/catalog/review/12/accept');
    expect(JSON.parse(writes[0].body!)).toEqual({ identity: 'acme/swift-2' });
    expect(writes[0].headers['X-Bobr-Reason']).toBe('same model, other case');
    expect(await toastOf('Accepted the review item about fake-a/Swift-2.')).toBeTruthy();
    expect(document.querySelector('.rv-form')).toBeNull();
    // The next list holds what the toast said: the item left Open, and All shows how it ended.
    await waitFor(() => expect(subjectEl('fake-a/Swift-2')).toBeUndefined());
    expect(subjects()).toHaveLength(9);
    expect(showOf('Open').textContent).toBe('Open 9');
    await user.click(showOf('All'));
    await findItem('fake-a/Swift-2');
    expect(markOf('fake-a/Swift-2')).toEqual(['Accepted', 'ok']);
    expect(itemOf('fake-a/Swift-2').querySelector('.rv-why')?.textContent).toBe('Reason: same model, other case');
    expect(within(itemOf('fake-a/Swift-2')).queryByRole('button')).toBeNull();
  });

  it('accepts with a typed identity', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ writes }) });
    const row = await findItem('fake-a/swift-2-0611');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect(within(formOf()).getAllByRole('radio').map((r) => r.getAttribute('aria-label') ?? r.parentElement?.textContent)).toEqual([
      'acme/swift-2', 'acme/swift-1', 'Another identity',
    ]);
    await user.click(within(formOf()).getByRole('radio', { name: 'Another identity' }));
    await user.type(noteOf(), 'the June release');
    await user.click(submitOf(ACCEPT));
    expect(within(formOf()).getByText('Pick or type the identity this id is.').className).toBe('field-err');
    expect(writes).toHaveLength(0);

    await user.type(within(formOf()).getByPlaceholderText('lab/model'), 'acme/swift-1');
    await user.click(submitOf(ACCEPT));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].path).toBe('/admin/v1/catalog/review/13/accept');
    expect(JSON.parse(writes[0].body!)).toEqual({ identity: 'acme/swift-1' });
  });

  it('rejects with an empty note, sent as no header', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ hash: '#/review', routes: [signedInAs('change'), ...reviewRoutes({ writes })] });
    const row = await findItem('fake-a/swift-latest');
    expect(within(row).queryByRole('button', { name: ACCEPT })).toBeNull();
    expect(screen.queryAllByRole('button', { name: ACCEPT })).toHaveLength(0);
    await user.click(within(row).getByRole('button', { name: REJECT }));
    expect(noteOf().getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.type(within(formOf()).getByLabelText('On behalf of'), 'TICKET-7');
    const before = lists(calls);
    await user.click(submitOf(REJECT));
    await waitFor(() => expect(lists(calls)).toBe(before + 1));
    expect(await toastOf('Rejected the review item about fake-a/swift-latest.')).toBeTruthy();
    expect(writes).toHaveLength(1);
    expect(writes[0].path).toBe('/admin/v1/catalog/review/11/reject');
    expect(writes[0].body).toBeUndefined();
    expect(writes[0].headers).not.toHaveProperty('X-Bobr-Reason');
    expect(writes[0].headers['X-Bobr-On-Behalf-Of']).toBe('TICKET-7');
  });

  it('refuses a control character in the note or On behalf of', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/review', routes: [signedInAs('change'), ...reviewRoutes({ writes })] });
    const row = await findItem('fake-a/swift-latest');
    await user.click(within(row).getByRole('button', { name: REJECT }));
    const refused = 'A request header cannot carry "\u0007". Remove line breaks, tabs and other control characters.';
    fireEvent.change(noteOf(), { target: { value: 'an alias\u0007' } });
    await user.click(submitOf(REJECT));
    expect(within(formOf()).getByText(refused).previousElementSibling).toBe(noteOf());

    fireEvent.change(noteOf(), { target: { value: 'an alias' } });
    fireEvent.change(within(formOf()).getByLabelText('On behalf of'), { target: { value: 'TICKET\u0007' } });
    await user.click(submitOf(REJECT));
    expect(within(formOf()).getByText(refused).previousElementSibling).toBe(within(formOf()).getByLabelText('On behalf of'));
    expect(writes).toHaveLength(0);
  });

  it('holds the form while the request runs: one write, the focus kept, no way out', async () => {
    let release!: () => void;
    const answer = new Promise<void>((r) => {
      release = r;
    });
    const writes: ApiRequest[] = [];
    const slow: FixtureRoute = {
      method: 'POST', path: '/admin/v1/catalog/review/11/reject', reply: async (req) => {
        writes.push(req);
        await answer;
        return { body: { item: null, change: null, run: null } };
      },
    };
    const { user } = renderWithApp({ hash: '#/review', routes: [slow, ...reviewRoutes()] });
    const row = await findItem('fake-a/swift-latest');
    await user.click(within(row).getByRole('button', { name: REJECT }));
    await user.type(noteOf(), 'an alias');
    const button = submitOf(REJECT) as HTMLButtonElement;
    await user.click(button);
    await waitFor(() => expect(waits(button)).toBe(true));
    // Held, not disabled: the button keeps the keyboard, and a second press, Enter in a field, Cancel and Escape do nothing.
    expect(button.disabled).toBe(false);
    expect(document.activeElement).toBe(button);
    expect(waits(within(formOf()).getByRole('button', { name: 'Cancel' }))).toBe(true);
    await user.click(button);
    await user.click(within(formOf()).getByRole('button', { name: 'Cancel' }));
    await user.type(noteOf(), '{Enter}');
    await user.keyboard('{Escape}');
    expect(document.querySelector('.rv-form')).toBeTruthy();
    expect(writes).toHaveLength(1);
    release();
    await waitFor(() => expect(document.querySelector('.rv-form')).toBeNull());
  });

  it('keeps the picked suggestion when tabbing past the typed identity', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ writes }) });
    const row = await findItem('fake-a/Swift-2');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    const picked = within(formOf()).getByRole('radio', { name: 'acme/swift-2' }) as HTMLInputElement;
    // The form opened with the keyboard on the picked suggestion.
    expect(document.activeElement).toBe(picked);
    await user.tab();
    expect(document.activeElement).toBe(within(formOf()).getByPlaceholderText('lab/model'));
    await user.tab();
    expect(document.activeElement).toBe(noteOf());
    expect(picked.checked).toBe(true);
    // Enter in the note sends the form, as the filled button does.
    await user.keyboard('same model, other case{Enter}');
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(JSON.parse(writes[0].body!)).toEqual({ identity: 'acme/swift-2' });
  });

  it('says what accepting a guard does when it names no source', async () => {
    const guard = { id: 33, project: 'demo', kind: 'guard', subject: 'demo:churn', details: { guard: 'churn', text: 'too many changes' }, status: 'open', opened_at: '2026-11-24T09:00:00Z' };
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ items: [guard as unknown as ReviewItem] }) });
    const row = await findItem('demo:churn');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect(formOf().querySelector('p')?.textContent).toBe(
      'Accepting runs its source again with its guards skipped. Every other open guard item of this source is accepted with it. ' +
        'If the run does not finish, the item stays open.',
    );
  });

  it('says what accepting a held price does', async () => {
    const held = { id: 34, project: '', kind: 'guard', subject: 'demo:offer:demo-a/swift-3 price', status: 'open', opened_at: '2026-11-24T09:00:00Z',
      details: { run_id: 7, source: 'demo', guard: 'price', scope: 'price', offer: 'demo-a/swift-3', text: 'offer demo-a/swift-3 price.input would change from 2.4 to 24: more than 3x' } };
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ items: [held as unknown as ReviewItem] }) });
    const row = await findItem('demo:offer:demo-a/swift-3 price');
    expect(within(row).getByRole('button', { name: 'Write this price' })).toBeTruthy();
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect(formOf().querySelector('p')?.textContent).toBe(
      'Accepting writes the price source demo read to offer demo-a/swift-3, as one catalog change. Nothing else changes. ' +
        "Models that follow the catalog's price take it after the next good catalog run. " +
        'If the stored price changed since, nothing is written and the item stays open. ' +
        'It needs the admin role in the catalog admin project.',
    );
  });

  it("shows the server's refusal", async () => {
    const refuse: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/catalog/review/31/accept',
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'accepting a guard needs the admin role in project demo' } } }),
    };
    const { user } = renderWithApp({ hash: '#/review', routes: [refuse, ...reviewRoutes()] });
    const row = await findItem('demo:offer:fake-a/swift-3 price.input');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect(formOf().querySelector('p')?.textContent).toBe(
      'Accepting runs source demo again with its guards skipped. Every other open guard item of this source is accepted with it. ' +
        'If the run does not finish, the item stays open.',
    );
    await user.type(noteOf(), 'the price is right');
    await user.click(submitOf(ACCEPT));
    expect((await within(formOf()).findByRole('alert')).textContent).toBe('accepting a guard needs the admin role in project demo');
    // The form stays as it was typed, and its button takes a press again.
    expect((noteOf() as HTMLInputElement).value).toBe('the price is right');
    expect(waits(submitOf(ACCEPT))).toBe(false);
    expect((submitOf(ACCEPT) as HTMLButtonElement).disabled).toBe(false);
  });

  it('shows no buttons to a read user', async () => {
    renderWithApp({ hash: '#/review', routes: [signedInAs('read'), ...reviewRoutes()] });
    await findItem('fake-a/swift-latest');
    expect(subjects()).toHaveLength(10);
    expect(screen.queryAllByRole('button', { name: ACCEPT })).toHaveLength(0);
    expect(screen.queryAllByRole('button', { name: REJECT })).toHaveLength(0);
  });

  it('says the queue is not built yet', async () => {
    const notBuilt: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/catalog/review',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'GET /admin/v1/catalog/review is not built yet' } } }),
    };
    renderWithApp({ hash: '#/review', routes: [notBuilt, ...reviewRoutes()] });
    expect(await screen.findByText('GET /admin/v1/catalog/review is not built yet')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('names the item in the toast as its row does: a source, a family', async () => {
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const guard = await findItem('demo:size');
    await user.click(within(guard).getByRole('button', { name: 'Reject the change' }));
    await user.click(submitOf('Reject the change'));
    expect(await toastOf('Rejected the review item about source demo.')).toBeTruthy();
    const hold = await findItem('family:swift:acme/swift-4');
    await user.click(within(hold).getByRole('button', { name: ACCEPT }));
    await user.click(submitOf(ACCEPT));
    expect(await toastOf('Accepted the review item about family swift.')).toBeTruthy();
  });

  it('says when nothing is open, with a way to every item', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes({ items: [] }) });
    const box = (await screen.findByText('Nothing to review')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(within(box).getByText('bobr opens an item when it will not decide alone: an id it cannot match, a guard, a hold.')).toBeTruthy();
    const all = within(box).getByRole('link', { name: 'Show all items' });
    expect(all.getAttribute('href')).toBe('#/review?status=all');
    expect(all.className).toBe('btn out');
    cleanup();
    // With every item shown and still none, the way forward is the catalog.
    renderWithApp({ hash: '#/review?status=all', routes: reviewRoutes({ items: [] }) });
    const none = (await screen.findByText('Nothing to review')).closest('.empty') as HTMLElement;
    expect(within(none).getByRole('link', { name: 'Open the catalog' }).getAttribute('href')).toBe('#/catalog');
    expect(within(none).queryByRole('link', { name: 'Show all items' })).toBeNull();
  });

  it('shows the retirement map by days left, with spend', async () => {
    const { calls } = renderWithApp({ hash: '#/review?view=retiring', routes: reviewRoutes() });
    await screen.findByRole('link', { name: 'swift-2' });
    expect(retiringAsks(calls)).toEqual(['90']);
    expect(models()).toEqual(['tiny-1', 'swift-2']);
    expect(screen.getByText('Operations that name a model directly never move by themselves. Move them, or let them name a family.')).toBeTruthy();

    const swift = rowOf('swift-2');
    expect(linkIn(swift, 'swift-2')).toBe('#/models/swift-2');
    expect(linkIn(swift, 'acme/swift-2')).toBe('#/catalog/acme/swift-2');
    expect(screen.getByRole('table', { name: 'Retiring models' })).toBeTruthy();
    // The model is the row's link, in plain text; the days are a chip, amber inside a month; the day is written as
    // the lists write a date.
    expect(within(swift).getByRole('link', { name: 'swift-2' }).className).not.toContain('mono');
    expect(within(swift).getByText('20 days').className).toBe('chip warn');
    expect(within(swift).getByText('Dec 14').getAttribute('datetime')).toBe('2026-12-14');
    expect(linkIn(swift, 'support.classify')).toBe('#/operations/support.classify');
    expect(within(swift).getByText('5')).toBeTruthy();
    expect(within(swift).getByText('$0.0012')).toBeTruthy();
    // Spend has one precision down its column: a model with no spend has the decimals of the one under a cent.
    const spend = (r: HTMLElement) => [...r.querySelectorAll('td')].find((td) => td.querySelector('.dtbl-lbl')?.textContent === 'Spend, 30 days')!.querySelector('.dtbl-v')!.textContent;
    expect([spend(rowOf('tiny-1')), spend(swift)]).toEqual(['$0.0000', '$0.0012']);
    expect(linkIn(swift, 'acme/swift-3')).toBe('#/catalog/acme/swift-3');
    expect(within(swift).getByText('+$0.0042 a month')).toBeTruthy();
    // The row's mark says in words what the chip's color says.
    expect(within(swift).getByRole('img', { name: 'Retires within a month' }).getAttribute('data-tone')).toBe('warn');
    expect(swift.querySelector('.rv-succ')?.textContent).toBe('acme/swift-3 +$0.0042 a month');
    // An operation that names the model is an entity tag.
    expect(within(swift).getByRole('link', { name: 'support.classify' }).className).toContain('chip');

    const tiny = rowOf('tiny-1');
    // Three days left is a warning too: nothing has failed, so nothing on the map is red. The words tell the week apart.
    expect(within(tiny).getByText('3 days').className).toBe('chip warn');
    expect(within(tiny).getByRole('img', { name: 'Retires within a week' }).getAttribute('data-tone')).toBe('warn');
    expect(document.querySelector('.rv [data-tone="fail"], .rv .chip.fail')).toBeNull();
    const day = new Date(Date.now() + 3 * 86400e3).toISOString().slice(0, 10);
    expect(tiny.querySelector('.rv-days')?.textContent).toBe(`3 days${dateShort(`${day}T12:00:00`)}`);
    // A variant reads whole, in a tag of its operation.
    expect(linkIn(tiny, 'support.reply/low-thinking')).toBe('#/operations/support.reply');
    expect(within(tiny).getByRole('link', { name: 'support.reply/low-thinking' }).className).toContain('chip');
    expect(count()).toBe('2 models');
    expect(document.querySelector('.rv .st')).toBeNull();
  });

  it('keeps the window in the address', async () => {
    // The fixture's swift-2 retires in 20 days, inside 30; here it is 45, so the 30-day window drops it.
    const rows = retiringRows().map((r) => (r.model === 'swift-2' ? { ...r, days_left: 45 } : r));
    const { calls, user } = renderWithApp({ hash: '#/review?view=retiring', routes: reviewRoutes({ rows }) });
    await screen.findByRole('link', { name: 'swift-2' });
    // The window is the kit's range chip: one button, with the choices in its menu.
    await user.click(screen.getByRole('button', { name: 'Retires: Within 90 days' }));
    expect(screen.getAllByRole('menuitemradio').map((o) => o.textContent)).toEqual(['Within 30 days', 'Within 90 days', 'Within 1 year']);
    await user.click(screen.getByRole('menuitemradio', { name: 'Within 30 days' }));
    await waitFor(() => expect(location.hash).toBe('#/review?view=retiring&within=30'));
    await waitFor(() => expect(retiringAsks(calls)).toContain('30'));
    await waitFor(() => expect(screen.queryByRole('link', { name: 'swift-2' })).toBeNull());
    expect(models()).toEqual(['tiny-1']);
    expect(screen.getByRole('button', { name: 'Retires: Within 30 days' })).toBeTruthy();
    // The window is the map's: the queue's address does not carry it.
    await user.click(showOf('Open'));
    await waitFor(() => expect(location.hash).toBe('#/review'));
  });

  it('sorts the map from a header, and keeps the order in the address', async () => {
    const head = (name: RegExp) => screen.getByRole('columnheader', { name });
    const { user } = renderWithApp({ hash: '#/review?view=retiring', routes: reviewRoutes() });
    await screen.findByRole('link', { name: 'swift-2' });
    // The map's own order is the soonest first, and is written as nothing.
    expect(models()).toEqual(['tiny-1', 'swift-2']);
    expect(head(/^Days left/).getAttribute('aria-sort')).toBe('ascending');
    // A number sorts highest first on the first press.
    await user.click(within(head(/^Spend, 30 days/)).getByRole('button'));
    await waitFor(() => expect(location.hash).toBe('#/review?view=retiring&order=-spend'));
    expect(models()).toEqual(['swift-2', 'tiny-1']);
    await user.click(within(head(/^Model/)).getByRole('button'));
    await waitFor(() => expect(location.hash).toBe('#/review?view=retiring&order=model'));
    expect(models()).toEqual(['swift-2', 'tiny-1']);
    // A search keeps the order, and so does the window.
    await user.type(screen.getByLabelText('Search retiring models'), 'i');
    await waitFor(() => expect(location.hash).toBe('#/review?view=retiring&order=model&q=i'));
    await user.clear(screen.getByLabelText('Search retiring models'));
    await user.click(within(head(/^Days left/)).getByRole('button'));
    await waitFor(() => expect(location.hash).toBe('#/review?view=retiring'));
    await user.click(within(head(/^Days left/)).getByRole('button'));
    await waitFor(() => expect(location.hash).toBe('#/review?view=retiring&order=-days'));
    expect(models()).toEqual(['swift-2', 'tiny-1']);
    // The order is the map's: the queue's address does not carry it.
    await user.click(showOf('All'));
    await waitFor(() => expect(location.hash).toBe('#/review?status=all'));
  });

  it('reads the order of the map from the address', async () => {
    renderWithApp({ hash: '#/review?view=retiring&order=-days', routes: reviewRoutes() });
    await screen.findByRole('link', { name: 'swift-2' });
    expect(models()).toEqual(['swift-2', 'tiny-1']);
    expect(screen.getByRole('columnheader', { name: /^Days left/ }).getAttribute('aria-sort')).toBe('descending');
    cleanup();
    renderWithApp({ hash: '#/review?view=retiring&order=nothing', routes: reviewRoutes() });
    await screen.findByRole('link', { name: 'swift-2' });
    expect(models()).toEqual(['tiny-1', 'swift-2']);
  });

  it('says unknown for a successor with no monthly change, and - with no successor', async () => {
    const rows = retiringRows().map((r) => (r.model === 'swift-2' ? { ...r, successor: { identity: 'acme/swift-3', delta_monthly_usd: null } } : r));
    renderWithApp({ hash: '#/review?view=retiring', routes: reviewRoutes({ rows }) });
    await screen.findByRole('link', { name: 'swift-2' });
    expect(within(rowOf('swift-2')).getByText('unknown')).toBeTruthy();
    expect(linkIn(rowOf('swift-2'), 'acme/swift-3')).toBe('#/catalog/acme/swift-3');
    expect(rowOf('tiny-1').lastElementChild?.querySelector('.dtbl-v')?.textContent).toBe(NONE);
  });

  it('says when nothing retires in the window, and offers a longer one', async () => {
    const { user } = renderWithApp({ hash: '#/review?view=retiring&within=30', routes: reviewRoutes({ rows: [] }) });
    const box = (await screen.findByText('Nothing retires within 30 days')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(box.textContent).toContain('A model shows here once the catalog gives it a retirement date inside this window.');
    await user.click(within(box).getByRole('button', { name: 'Look a year ahead' }));
    await waitFor(() => expect(window.location.hash).toBe('#/review?view=retiring&within=365'));
    expect(await screen.findByText('Nothing retires within 1 year')).toBeTruthy();
    const catalog = screen.getByRole('link', { name: 'Open the catalog' });
    expect(catalog.getAttribute('href')).toBe('#/catalog');
    expect(catalog.className).toBe('btn out');
    expect(screen.queryByRole('button', { name: 'Look a year ahead' })).toBeNull();
  });

  it('searches the queue in the browser, and a new Show starts unfiltered', async () => {
    const { calls, user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    expect(count()).toBe('10 review items');
    const asked = lists(calls);
    await user.type(screen.getByLabelText('Search review items'), 'swift-latest');
    await waitFor(() => expect(subjects()).toEqual(['fake-a/swift-latest']));
    expect(window.location.hash).toBe('#/review?q=swift-latest');
    expect(count()).toBe('1 of 10 review items');
    // The browser filters: the server is not asked again.
    expect(lists(calls)).toBe(asked);
    await user.click(showOf('Retiring'));
    await waitFor(() => expect(window.location.hash).toBe('#/review?view=retiring'));
    await screen.findByRole('link', { name: 'swift-2' });
    expect((screen.getByLabelText('Search retiring models') as HTMLInputElement).value).toBe('');
  });

  it('searches the sentence of an item, not only its subject', async () => {
    renderWithApp({ hash: '#/review?q=shrank', routes: reviewRoutes() });
    await findItem('demo:size');
    expect(subjects()).toEqual(['demo:size']);
  });

  it('filters the queue by kind from the address, and keeps the status through a change of the filter', async () => {
    const { user } = renderWithApp({ hash: '#/review?status=all&kind=guard', routes: reviewRoutes() });
    await findItem('demo:size');
    expect(subjects()).toEqual(['demo:size', 'demo:offer:fake-a/swift-3 price.input']);
    await user.click(screen.getByRole('button', { name: 'Remove filter: Kind is Source to check' }));
    await findItem('fake-b/swift-x');
    expect(window.location.hash).toBe('#/review?status=all');
  });

  it('says when no item matches, with a way back', async () => {
    const { user } = renderWithApp({ hash: '#/review?q=nothing-like-it', routes: reviewRoutes() });
    const box = (await screen.findByText('No review items match')).closest('.empty') as HTMLElement;
    expect(box.textContent).toContain('Nothing matches these filters.');
    await user.click(within(box).getByRole('button', { name: 'Clear filters' }));
    await findItem('fake-a/swift-latest');
    expect(window.location.hash).toBe('#/review');
  });

  it("shows only one source's guard items with a line that says so, between the toolbar and the list", async () => {
    const { calls } = renderWithApp({ hash: '#/review?source=demo', routes: reviewRoutes() });
    await findItem('demo:size');
    // The page asks for its source's items. The shell asks for the whole queue, for the Review tab's number, which
    // the page leaves to it while it shows one source (shell/counts.tsx useTabCount skip).
    expect(listAsks(calls).map((c) => c.query.get('source')).filter(Boolean)).toEqual(['demo']);
    const line = screen.getByText(/Showing only the guard items of source/);
    expect(line.textContent).toBe('Showing only the guard items of source demo. Show all');
    expect(line.previousElementSibling).toBe(screen.getByRole('toolbar', { name: 'Review' }));
    expect(line.nextElementSibling?.className).toContain('lbody');
    expect(within(line).getByRole('link', { name: 'Show all' }).getAttribute('href')).toBe('#/review');
  });

  it('counts every open item on the Review tab while the queue shows one source, and again after a decision there', async () => {
    const all = reviewRoutes();
    const { user, calls } = renderWithApp({ hash: '#/review?source=demo', routes: all });
    await findItem('demo:size');
    const tab = () => within(screen.getByRole('navigation', { name: 'Models' })).getByRole('link', { current: 'page' }).textContent;
    // The tab's number is asked for with no source: the open items of the whole queue, more than this list shows.
    const whole = listAsks(calls).find((c) => !c.query.get('source'));
    expect(whole?.query.get('status')).toBe('open');
    const shown = document.querySelectorAll('.rv-item').length;
    await waitFor(() => expect(tab()).toMatch(/^Review \d+$/));
    const open = Number(tab()!.replace('Review ', ''));
    expect(open).toBeGreaterThan(shown);
    await user.click(within(itemOf('demo:size')).getByRole('button', { name: 'Reject the change' }));
    await user.click(submitOf('Reject the change'));
    await waitFor(() => expect(tab()).toBe(`Review ${open - 1}`));
  });

  it('filters the retirement map by the days left, and keeps the view and the window', async () => {
    const { user } = renderWithApp({ hash: '#/review?view=retiring&within=365&q=days:<8', routes: reviewRoutes() });
    await screen.findByRole('link', { name: 'tiny-1' });
    expect(models()).toEqual(['tiny-1']);
    expect(count()).toBe('1 of 2 models');
    const bar = screen.getByRole('toolbar', { name: 'Review' });
    expect(bar.firstElementChild?.firstElementChild).toBe(screen.getByRole('group', { name: 'Show' }));
    expect(within(bar).getByRole('button', { name: 'Retires: Within 1 year' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Columns' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: /^Row height/ })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Remove filter: Days left < 8' }));
    await screen.findByRole('link', { name: 'swift-2' });
    expect(window.location.hash).toBe('#/review?view=retiring&within=365');
  });

  it('searches the retirement map by what names a model, and says when none matches', async () => {
    const { user } = renderWithApp({ hash: '#/review?view=retiring', routes: reviewRoutes() });
    await screen.findByRole('link', { name: 'swift-2' });
    await user.type(screen.getByLabelText('Search retiring models'), 'low-thinking');
    await waitFor(() => expect(models()).toEqual(['tiny-1']));
    await user.clear(screen.getByLabelText('Search retiring models'));
    await user.type(screen.getByLabelText('Search retiring models'), 'nothing-like-it');
    const box = (await screen.findByText('No retiring models match')).closest('.empty') as HTMLElement;
    await user.click(within(box).getByRole('button', { name: 'Clear filters' }));
    await screen.findByRole('link', { name: 'swift-2' });
    expect(window.location.hash).toBe('#/review?view=retiring');
  });

  it('hides a column of the retirement map from the columns menu', async () => {
    const { user } = renderWithApp({ hash: '#/review?view=retiring', routes: reviewRoutes() });
    await screen.findByRole('link', { name: 'swift-2' });
    const table = screen.getByRole('table', { name: 'Retiring models' });
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual([
      'Status', 'Model', 'Identity', 'Days left', 'Named by', 'Calls, 30 days', 'Spend, 30 days', 'Successor',
    ]);
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Columns' })).getByRole('checkbox', { name: 'Identity' }));
    expect(within(table).queryByRole('columnheader', { name: 'Identity' })).toBeNull();
    expect(localStorage.getItem('bobr-cols:retiring')).toContain('identity');
  });

  it('shows the retirement map while it loads and when it did not load', async () => {
    const down: FixtureRoute = {
      method: 'GET', path: '/admin/v1/catalog/retiring', reply: () => ({ status: 503, body: { error: { code: 'unavailable', message: 'the catalog is not reachable' } } }),
    };
    renderWithApp({ hash: '#/review?view=retiring', routes: [down, ...reviewRoutes()] });
    expect(await screen.findByRole('status', { name: 'Loading retiring models' })).toBeTruthy();
    expect(await screen.findByText('Retiring models did not load')).toBeTruthy();
    expect(screen.getByText('the catalog is not reachable')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    // The toolbar stays, so a person can still leave for the queue.
    expect(screen.getByRole('group', { name: 'Show' })).toBeTruthy();
  });

  it('marks a decided item with its status mark, and says the word in its line, with no dot', async () => {
    const closed = { id: 40, project: 'demo', kind: 'hold', subject: 'family:x:a/b', details: {}, status: 'closed', opened_at: '2026-11-20T08:00:00Z', resolved_at: '2026-11-21T08:00:00Z', resolved_by: 'catalog' };
    const accepted = { ...closed, id: 41, subject: 'family:y:a/c', status: 'accepted', resolved_by: 'ana@example.com' };
    const rejected = { ...closed, id: 42, subject: 'family:z:a/d', status: 'rejected' };
    renderWithApp({ hash: '#/review?status=all', routes: reviewRoutes({ items: [closed, accepted, rejected] as unknown as ReviewItem[] }) });
    await findItem('family:x:a/b');
    // The mark leads the row, and the line under the sentence says the word and when.
    expect(markOf('family:y:a/c')).toEqual(['Accepted', 'ok']);
    expect(markOf('family:z:a/d')).toEqual(['Rejected', 'off']);
    expect(markOf('family:x:a/b')).toEqual(['Closed by bobr', 'off']);
    const resOf = (subject: string) => itemOf(subject).querySelector('.rv-res') as HTMLElement;
    expect(resOf('family:y:a/c').textContent).toMatch(/^Accepted by ana@example\.com · /);
    // bobr closed it itself: the server's name for that (catalog) is not a second "by".
    expect(resOf('family:x:a/b').textContent).toMatch(/^Closed by bobr · /);
    expect(resOf('family:x:a/b').querySelector('time')?.getAttribute('datetime')).toBe('2026-11-21T08:00:00Z');
    // One mark a row: the line does not draw it again.
    expect(within(itemOf('family:y:a/c')).getAllByRole('img')).toHaveLength(1);
    expect(document.querySelector('.rv .st')).toBeNull();
  });
});
