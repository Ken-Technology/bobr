// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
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
const ACCEPT = /^(Map this id|Write this price|Run without guards|Keep as is)$/;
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
const listAsks = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/catalog/review');
const lists = (calls: ApiRequest[]) => listAsks(calls).length;
const retiringAsks = (calls: ApiRequest[]) => calls.filter((c) => c.path === '/admin/v1/catalog/retiring').map((c) => c.query.get('within_days'));
const models = () => [...document.querySelectorAll('.rv-ret:not(.th) > a:first-child')].map((e) => e.textContent);
const rowOf = (model: string) => screen.getByRole('link', { name: model }).closest('.rv-tr') as HTMLElement;
const linkIn = (el: HTMLElement, name: string) => within(el).getByRole('link', { name }).getAttribute('href');

describe('review screen', () => {
  it('lights Models > Catalog and is not a tab of its own', () => {
    expect(findScreen('review')?.nav).toBe('catalog');
    expect(sectionOf('review')).toBeUndefined();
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
    expect(within(itemOf('fake-a/Swift-2')).getByText('No catalog match')).toBeTruthy();
    expect(within(itemOf('demo:size')).getByText('Source to check')).toBeTruthy();
    expect(within(itemOf('family:swift:acme/swift-4')).getByText('Family held')).toBeTruthy();
    expect(within(itemOf('family:cirrus:nimbus/cirrus-1')).getByText('Test calls fail').className).toBe('pill nt rv-kind rv-red');
    expect(within(itemOf('fake-a/swift-latest')).getByText('No catalog match').className).toBe('pill nt rv-kind');
    expect(within(itemOf('family:swift:acme/swift-4')).getByText('Family held').className).toBe('pill am rv-kind');
    expect(screen.queryByText('unmatched')).toBeNull();
    expect(within(itemOf('fake-a/swift-latest')).getByText(
      'It is a moving alias: its target changes without notice, so it cannot be mapped. Reject it.',
    )).toBeTruthy();
    expect(within(itemOf('family:cirrus:nimbus/cirrus-1')).getByText('three probes in a row failed on fake-b: unavailable, HTTP 500')).toBeTruthy();
    expect(within(itemOf('fake-a/swift-latest')).queryByText('Vendor: fake-a')).toBeNull();
    expect(within(itemOf('demo:size')).queryByText('Run 7')).toBeNull();
    const shared = within(itemOf('offer:fake-a/swift-3')).getByText('· shared catalog');
    expect(shared.getAttribute('title')).toBe('An item about the shared catalog');
    expect(shared.parentElement!.className).toBe('rv-idline');
    expect(screen.queryByText('server')).toBeNull();
    expect(screen.getAllByText('· shared catalog')).toHaveLength(1);
    expect(screen.queryByText('fake-b/swift-x')).toBeNull();
    expect(screen.getByRole('group', { name: 'Show' })).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'All' }));
    const resolved = await findItem('fake-b/swift-x');
    expect(subjects()).toHaveLength(11);
    expect(subjects()[10]).toBe('fake-b/swift-x');
    expect(within(resolved).getByText('Rejected')).toBeTruthy();
    expect(within(resolved).getByText('not a real model')).toBeTruthy();
    expect(within(resolved).getByText('by ana@example.com')).toBeTruthy();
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
    expect(within(show).getAllByRole('button').map((b) => b.textContent)).toEqual(['Open', 'All', 'Retiring']);
    expect(document.querySelector('.rv-bar')!.firstElementChild!.contains(show)).toBe(true);
    expect(screen.queryByRole('group', { name: 'View' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Status' })).toBeNull();
    await user.click(within(show).getByRole('button', { name: 'Retiring' }));
    await waitFor(() => expect(location.hash).toBe('#/review?view=retiring'));
    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: 'All' }));
    await waitFor(() => expect(location.hash).toBe('#/review?status=all'));
    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: 'Open' }));
    await waitFor(() => expect(location.hash).toBe('#/review'));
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

  it("sets each name an item's details hold in mono, and links the ones with a page", async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const hold = (await findItem('family:swift:acme/swift-4')).querySelector('.rv-sentence') as HTMLElement;
    expect(hold.textContent).toBe('Family swift will not move to acme/swift-4 on its own: acme/swift-4 lacks tools, which large-1 has.');
    expect([...hold.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([
      ['swift', '#/families/swift', 'mono ent'],
      ['acme/swift-4', '#/catalog/acme/swift-4', 'mono ent'],
      ['acme/swift-4', '#/catalog/acme/swift-4', 'mono ent'],
      ['large-1', '#/models/large-1', 'mono ent'],
    ]);
    const unmatched = itemOf('fake-a/Swift-2').querySelector('.rv-sentence') as HTMLElement;
    expect(within(unmatched).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(within(unmatched).getByText('Swift-2').className).toBe('mono'); // a vendor's id has no page
    const guard = itemOf('demo:offer:fake-a/swift-3 price.input').querySelector('.rv-sentence') as HTMLElement;
    expect([...guard.querySelectorAll('.mono')].map((e) => [e.tagName, e.textContent])).toEqual([['SPAN', 'demo'], ['SPAN', 'fake-a/swift-3']]);
    const conflict = itemOf('offer:fake-a/swift-3').querySelector('.rv-sentence') as HTMLElement;
    expect(within(conflict).getByRole('link', { name: 'acme/swift-3-mini' }).getAttribute('href')).toBe('#/catalog/acme/swift-3-mini');
  });

  it("labels each item's key in words, with the stored key as its tooltip", async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    const label = (s: string) => subjectEl(s)!.textContent;
    expect(label('family:cirrus:nimbus/cirrus-1')).toBe('Family cirrus');
    expect(label('family:swift:acme/swift-4b')).toBe('Family swift');
    expect(label('demo:size')).toBe('Source demo, size check');
    expect(label('demo:offer:fake-a/swift-3 price.input')).toBe('Source demo, price check');
    expect(label('offer:fake-a/swift-3')).toBe('Offer fake-a/swift-3');
    expect(label('fake-a/Swift-2')).toBe('fake-a/Swift-2');
    expect(subjectEl('family:cirrus:nimbus/cirrus-1')!.querySelector('.mono')!.textContent).toBe('cirrus');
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
    expect(row.querySelector('.rv-form p')?.textContent).toBe(
      'Reopening puts this id back in the queue as an open item: then it can be accepted, which maps it, or rejected again.',
    );
    await user.type(within(row).getByLabelText('Note (optional)'), 'a real model after all');
    await user.type(within(row).getByLabelText('On behalf of'), 'TICKET-9');
    const before = lists(calls);
    await user.click(within(row).getByRole('button', { name: 'Reopen' }));
    await waitFor(() => expect(lists(calls)).toBe(before + 1));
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
    await user.click(within(row).getByRole('button', { name: 'Reopen' }));
    expect(await within(row).findByText('reopening an unmatched needs the admin role in project demo')).toBeTruthy();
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
    await user.click(screen.getByRole('button', { name: 'All' }));
    await findItem('fake-b/swift-x');
    expect(listAsks(calls).map((c) => c.query.get('status'))).toEqual(['open', 'all']);
  });

  it('says what accepting each kind does', async () => {
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const noteOf = async (subject: string) => {
      const row = await findItem(subject);
      await user.click(within(row).getByRole('button', { name: ACCEPT }));
      return row.querySelector('.rv-form p') as HTMLElement;
    };

    expect((await noteOf('fake-a/Swift-2')).textContent).toBe(
      "Accepting maps fake-a's id Swift-2 to the identity you pick, in vendor fake-a's catalog map (one audited change), then closes the item.",
    );
    const hold = await noteOf('family:swift:acme/swift-4');
    expect(hold.textContent).toBe(
      'Accepting closes this item and changes nothing else: family swift stays on large-1 and does not move to acme/swift-4. ' +
        'bobr checks again after each catalog run and opens a new item while acme/swift-4 is still held. ' +
        'To move the family anyway, use Move on the family page.',
    );
    expect(linkIn(hold, 'the family page')).toBe('#/families/swift');
    const tie = await noteOf('family:swift:acme/swift-4b');
    expect(tie.textContent).toBe(
      'Accepting closes this item and changes nothing else: family swift stays on large-1 and moves to neither model released on 2026-11-22. ' +
        'bobr opens a new item after the next catalog run while the tie lasts. To pick one, use Move on the family page.',
    );
    expect(linkIn(tie, 'the family page')).toBe('#/families/swift');
    expect((await noteOf('offer:fake-a/swift-3')).textContent).toBe(
      'Accepting closes this item and keeps the link bobr kept: acme/swift-3 (linked by file), not acme/swift-3-mini (linked by modelsdev). ' +
        'Nothing else changes. A later catalog run that sees the two links disagree again opens a new item. ' +
        'It needs the admin role in the catalog admin project.',
    );
    expect((await noteOf('family:cirrus:nimbus/cirrus-1')).textContent).toBe(
      'Accepting closes this item and changes nothing else: family cirrus does not move to cirrus-1 until a probe on fake-b passes. ' +
        'bobr probes again the next day (UTC), and the next failed probe opens a new item.',
    );
  });

  it('leaves out a clause whose detail is missing', async () => {
    const hold = { id: 1, project: 'demo', kind: 'hold', subject: 'family:x:a/b', details: { reason: 'held' }, status: 'open', opened_at: '2026-11-24T08:00:00Z' };
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ items: [hold as unknown as ReviewItem] }) });
    const row = await findItem('family:x:a/b');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect(row.querySelector('.rv-form p')?.textContent).toBe(
      'Accepting closes this item and changes nothing else. bobr checks again after each catalog run and opens a new item while the model is still held.',
    );
    expect(within(row).queryByRole('link')).toBeNull();
  });

  it('offers no accept on a moving alias, whose line says why', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    const row = await findItem('fake-a/swift-latest');
    expect(within(row).getByText('It is a moving alias: its target changes without notice, so it cannot be mapped. Reject it.')).toBeTruthy();
    expect(within(row).getAllByRole('button').map((b) => b.textContent)).toEqual(['Reject']);
  });

  it('names each accept button by what accepting does', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    const first = (subject: string) => within(itemOf(subject)).getAllByRole('button')[0].textContent;
    expect(first('fake-a/Swift-2')).toBe('Map this id');
    expect(first('fake-b/mid-1-b')).toBe('Map this id');
    expect(first('demo:offer:fake-a/swift-3 price.input')).toBe('Run without guards');
    expect(first('demo:size')).toBe('Run without guards');
    for (const s of ['family:swift:acme/swift-4', 'family:swift:acme/swift-4b', 'offer:fake-a/swift-3', 'family:cirrus:nimbus/cirrus-1']) {
      expect(first(s)).toBe('Keep as is');
    }
  });

  it('draws Reject as a quiet text button, last in the row', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    const buttons = within(itemOf('family:swift:acme/swift-4')).getAllByRole('button');
    expect(buttons.map((b) => b.textContent)).toEqual(['Keep as is', 'Reject']);
    expect(buttons[1].classList.contains('gh')).toBe(true);
    expect(buttons[0].classList.contains('gh')).toBe(false);
  });

  it('accepts an unmatched id with a suggestion', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ writes }) });
    const row = await findItem('fake-a/Swift-2');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect((within(row).getByRole('radio', { name: 'acme/swift-2' }) as HTMLInputElement).checked).toBe(true);
    expect((within(row).getByRole('radio', { name: 'Another identity' }) as HTMLInputElement).checked).toBe(false);
    await user.type(within(row).getByLabelText('Note (optional)'), 'same model, other case');
    const before = lists(calls);
    await user.click(within(row).getByRole('button', { name: ACCEPT }));

    await waitFor(() => expect(lists(calls)).toBe(before + 1));
    expect(writes).toHaveLength(1);
    expect(writes[0].method).toBe('POST');
    expect(writes[0].path).toBe('/admin/v1/catalog/review/12/accept');
    expect(JSON.parse(writes[0].body!)).toEqual({ identity: 'acme/swift-2' });
    expect(writes[0].headers['X-Bobr-Reason']).toBe('same model, other case');
    expect(within(row).queryByLabelText('Note (optional)')).toBeNull();
  });

  it('accepts with a typed identity', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ writes }) });
    const row = await findItem('fake-a/swift-2-0611');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect(within(row).getAllByRole('radio').map((r) => r.getAttribute('aria-label') ?? r.parentElement?.textContent)).toEqual([
      'acme/swift-2', 'acme/swift-1', 'Another identity',
    ]);
    await user.click(within(row).getByRole('radio', { name: 'Another identity' }));
    await user.type(within(row).getByLabelText('Note (optional)'), 'the June release');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect(within(row).getByText('Pick or type the identity this id is.')).toBeTruthy();
    expect(writes).toHaveLength(0);

    await user.type(within(row).getByPlaceholderText('lab/model'), 'acme/swift-1');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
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
    await user.click(within(row).getByRole('button', { name: 'Reject' }));
    expect(within(row).getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.type(within(row).getByLabelText('On behalf of'), 'TICKET-7');
    const before = lists(calls);
    await user.click(within(row).getByRole('button', { name: 'Reject' }));
    await waitFor(() => expect(lists(calls)).toBe(before + 1));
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
    await user.click(within(row).getByRole('button', { name: 'Reject' }));
    const refused = 'A request header cannot carry "\u0007". Remove line breaks, tabs and other control characters.';
    fireEvent.change(within(row).getByLabelText('Note (optional)'), { target: { value: 'an alias\u0007' } });
    await user.click(within(row).getByRole('button', { name: 'Reject' }));
    expect(within(row).getByText(refused).previousElementSibling).toBe(within(row).getByLabelText('Note (optional)'));

    fireEvent.change(within(row).getByLabelText('Note (optional)'), { target: { value: 'an alias' } });
    fireEvent.change(within(row).getByLabelText('On behalf of'), { target: { value: 'TICKET\u0007' } });
    await user.click(within(row).getByRole('button', { name: 'Reject' }));
    expect(within(row).getByText(refused).previousElementSibling).toBe(within(row).getByLabelText('On behalf of'));
    expect(writes).toHaveLength(0);
  });

  it('disables the button while the request runs', async () => {
    let release!: () => void;
    const held = new Promise<void>((r) => {
      release = r;
    });
    const slow: FixtureRoute = {
      method: 'POST', path: '/admin/v1/catalog/review/11/reject', reply: async () => {
        await held;
        return { body: { item: null, change: null, run: null } };
      },
    };
    const { user } = renderWithApp({ hash: '#/review', routes: [slow, ...reviewRoutes()] });
    const row = await findItem('fake-a/swift-latest');
    await user.click(within(row).getByRole('button', { name: 'Reject' }));
    await user.type(within(row).getByLabelText('Note (optional)'), 'an alias');
    const button = within(row).getByRole('button', { name: 'Reject' }) as HTMLButtonElement;
    await user.click(button);
    await waitFor(() => expect(button.disabled).toBe(true));
    release();
    await waitFor(() => expect(within(row).queryByLabelText('Note (optional)')).toBeNull());
  });

  it('keeps the picked suggestion when tabbing past the typed identity', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ writes }) });
    const row = await findItem('fake-a/Swift-2');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    const picked = within(row).getByRole('radio', { name: 'acme/swift-2' }) as HTMLInputElement;
    picked.focus();
    await user.tab();
    expect(document.activeElement).toBe(within(row).getByPlaceholderText('lab/model'));
    await user.tab();
    expect(document.activeElement).toBe(within(row).getByLabelText('Note (optional)'));
    expect(picked.checked).toBe(true);
    await user.keyboard('same model, other case');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(JSON.parse(writes[0].body!)).toEqual({ identity: 'acme/swift-2' });
  });

  it('says what accepting a guard does when it names no source', async () => {
    const guard = { id: 33, project: 'demo', kind: 'guard', subject: 'demo:churn', details: { guard: 'churn', text: 'too many changes' }, status: 'open', opened_at: '2026-11-24T09:00:00Z' };
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ items: [guard as unknown as ReviewItem] }) });
    const row = await findItem('demo:churn');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect(row.querySelector('.rv-form p')?.textContent).toBe(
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
    expect(row.querySelector('.rv-form p')?.textContent).toBe(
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
    expect(row.querySelector('.rv-form p')?.textContent).toBe(
      'Accepting runs source demo again with its guards skipped. Every other open guard item of this source is accepted with it. ' +
        'If the run does not finish, the item stays open.',
    );
    await user.type(within(row).getByLabelText('Note (optional)'), 'the price is right');
    await user.click(within(row).getByRole('button', { name: ACCEPT }));
    expect(await within(row).findByText('accepting a guard needs the admin role in project demo')).toBeTruthy();
    expect(within(row).getByLabelText('Note (optional)')).toBeTruthy();
    expect((within(row).getByRole('button', { name: ACCEPT }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('shows no buttons to a read user', async () => {
    renderWithApp({ hash: '#/review', routes: [signedInAs('read'), ...reviewRoutes()] });
    await findItem('fake-a/swift-latest');
    expect(subjects()).toHaveLength(10);
    expect(screen.queryAllByRole('button', { name: ACCEPT })).toHaveLength(0);
    expect(screen.queryAllByRole('button', { name: 'Reject' })).toHaveLength(0);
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

  it('says when nothing is open', async () => {
    renderWithApp({ hash: '#/review', routes: reviewRoutes({ items: [] }) });
    expect(await screen.findByText('Nothing to review.')).toBeTruthy();
    expect(screen.getByText('bobr opens an item when it will not decide alone: an id it cannot match, a guard, a hold.')).toBeTruthy();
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
    expect(within(swift).getByText('20')).toBeTruthy();
    expect(within(swift).getByText('2026-12-14')).toBeTruthy();
    expect(linkIn(swift, 'support.classify')).toBe('#/operations/support.classify');
    expect(within(swift).getByText('5')).toBeTruthy();
    expect(within(swift).getByText('$0.0012')).toBeTruthy();
    expect(linkIn(swift, 'acme/swift-3')).toBe('#/catalog/acme/swift-3');
    expect(within(swift).getByText('+$0.0042 a month')).toBeTruthy();
    // The days and the successor carry their labels, for a phone, where the table has no header.
    expect(swift.querySelector('.rv-days .st')?.textContent).toBe('20 days left');
    expect(swift.querySelector('.rv-succ')?.textContent).toBe('Successor: acme/swift-3, +$0.0042 a month');

    const tiny = rowOf('tiny-1');
    expect(within(tiny).getByText('3').className).toContain('fail');
    expect(tiny.querySelector('.rv-days')?.textContent).toBe(`3 days left${new Date(Date.now() + 3 * 86400e3).toISOString().slice(0, 10)}`);
    expect(linkIn(tiny, 'support.reply/low-thinking')).toBe('#/operations/support.reply');
  });

  it('keeps the window in the address', async () => {
    // The fixture's swift-2 retires in 20 days, inside 30; here it is 45, so the 30-day window drops it.
    const rows = retiringRows().map((r) => (r.model === 'swift-2' ? { ...r, days_left: 45 } : r));
    const { calls, user } = renderWithApp({ hash: '#/review?view=retiring', routes: reviewRoutes({ rows }) });
    await screen.findByRole('link', { name: 'swift-2' });
    await user.click(screen.getByRole('button', { name: '30 days' }));
    expect(location.hash).toContain('view=retiring');
    expect(location.hash).toContain('within=30');
    await waitFor(() => expect(retiringAsks(calls)).toContain('30'));
    await waitFor(() => expect(screen.queryByRole('link', { name: 'swift-2' })).toBeNull());
    expect(models()).toEqual(['tiny-1']);
  });

  it('says unknown for a successor with no monthly change, and - with no successor', async () => {
    const rows = retiringRows().map((r) => (r.model === 'swift-2' ? { ...r, successor: { identity: 'acme/swift-3', delta_monthly_usd: null } } : r));
    renderWithApp({ hash: '#/review?view=retiring', routes: reviewRoutes({ rows }) });
    await screen.findByRole('link', { name: 'swift-2' });
    expect(within(rowOf('swift-2')).getByText('unknown')).toBeTruthy();
    expect(linkIn(rowOf('swift-2'), 'acme/swift-3')).toBe('#/catalog/acme/swift-3');
    expect(rowOf('tiny-1').lastElementChild?.textContent).toBe('-');
  });

  it('says when nothing retires in the window', async () => {
    renderWithApp({ hash: '#/review?view=retiring&within=30', routes: reviewRoutes({ rows: [] }) });
    expect(await screen.findByText('Nothing this project uses retires within 30 days.')).toBeTruthy();
  });
});
