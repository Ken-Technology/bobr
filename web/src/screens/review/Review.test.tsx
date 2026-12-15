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
  'offer fake-a/swift-3 input price would change from $3.00 to $3,000.00: more than 3x, and outside 0.001 to 1000 USD per million tokens';
const GUARD_SHRINK = 'the source shrank from 4 to 2 models, below 80% of its last good run 6';

// itemOf is the queue row whose subject is subject.
const itemOf = (subject: string) => screen.getByText(subject, { selector: '.rv-subject' }).closest('.rv-item') as HTMLElement;
const findItem = async (subject: string) => (await screen.findByText(subject, { selector: '.rv-subject' })).closest('.rv-item') as HTMLElement;
const subjects = () => [...document.querySelectorAll('.rv-subject')].map((e) => e.textContent);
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

  it('lists the open items with their details', async () => {
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes() });
    await findItem('fake-a/swift-latest');
    expect(subjects()).toEqual([
      'demo:size',
      'demo:offer:fake-a/swift-3 price.input',
      'family:cirrus:nimbus/cirrus-1',
      'family:swift:acme/swift-4b',
      'family:swift:acme/swift-4',
      'fake-a/swift-2-0611',
      'fake-a/Swift-2',
      'fake-a/swift-latest',
      'offer:fake-a/swift-3',
    ]);
    expect(within(itemOf('fake-a/swift-latest')).getByText('moving alias')).toBeTruthy();
    expect(within(itemOf('fake-a/swift-latest')).getByText('Vendor: fake-a')).toBeTruthy();
    expect(within(itemOf('family:swift:acme/swift-4')).getByText('acme/swift-4 lacks tools, which large-1 has')).toBeTruthy();
    expect(within(itemOf('demo:offer:fake-a/swift-3 price.input')).getByText(GUARD_PRICE)).toBeTruthy();
    expect(within(itemOf('demo:size')).getByText(GUARD_SHRINK)).toBeTruthy();
    expect(within(itemOf('offer:fake-a/swift-3')).getByText('server').getAttribute('title')).toBe('An item about the shared catalog');
    expect(screen.getAllByText('server')).toHaveLength(1);
    expect(screen.queryByText('fake-b/swift-x')).toBeNull();
    expect(screen.getByRole('group', { name: 'Status' })).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'All' }));
    const resolved = await findItem('fake-b/swift-x');
    expect(subjects()).toHaveLength(10);
    expect(subjects()[9]).toBe('fake-b/swift-x');
    expect(within(resolved).getByText('rejected')).toBeTruthy();
    expect(within(resolved).getByText('not a real model')).toBeTruthy();
    expect(within(resolved).getByText('by ana@example.com')).toBeTruthy();
    expect(resolved.querySelector('.rv-undo')?.textContent).toBe(
      'A sync does not open this id again. To reopen it: bobr catalog review reject 5 --undo',
    );
    expect(within(resolved).queryByRole('button')).toBeNull();
    expect(location.hash).toContain('status=all');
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
      await user.click(within(row).getByRole('button', { name: 'Accept' }));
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
    await user.click(within(row).getByRole('button', { name: 'Accept' }));
    expect(row.querySelector('.rv-form p')?.textContent).toBe(
      'Accepting closes this item and changes nothing else. bobr checks again after each catalog run and opens a new item while the model is still held.',
    );
    expect(within(row).queryByRole('link')).toBeNull();
  });

  it('says a moving alias cannot be accepted', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ writes }) });
    const row = await findItem('fake-a/swift-latest');
    await user.click(within(row).getByRole('button', { name: 'Accept' }));
    expect(row.querySelector('.rv-form p')?.textContent).toBe(
      'fake-a/swift-latest is a moving alias: its target changes without notice, so it cannot be mapped. Reject it instead.',
    );
    expect(within(row).queryAllByRole('radio')).toHaveLength(0);
    expect(within(row).queryByLabelText('Reason')).toBeNull();
    expect(within(row).queryByRole('button', { name: 'Accept' })).toBeNull();
    expect(within(row).getByRole('button', { name: 'Cancel' })).toBeTruthy();
    expect(writes).toHaveLength(0);
  });

  it('accepts an unmatched id with a suggestion', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ writes }) });
    const row = await findItem('fake-a/Swift-2');
    await user.click(within(row).getByRole('button', { name: 'Accept' }));
    expect((within(row).getByRole('radio', { name: 'acme/swift-2' }) as HTMLInputElement).checked).toBe(true);
    expect((within(row).getByRole('radio', { name: 'Another identity' }) as HTMLInputElement).checked).toBe(false);
    await user.type(within(row).getByLabelText('Reason'), 'same model, other case');
    const before = lists(calls);
    await user.click(within(row).getByRole('button', { name: 'Accept' }));

    await waitFor(() => expect(lists(calls)).toBe(before + 1));
    expect(writes).toHaveLength(1);
    expect(writes[0].method).toBe('POST');
    expect(writes[0].path).toBe('/admin/v1/catalog/review/12/accept');
    expect(JSON.parse(writes[0].body!)).toEqual({ identity: 'acme/swift-2' });
    expect(writes[0].headers['X-Bobr-Reason']).toBe('same model, other case');
    expect(within(row).queryByLabelText('Reason')).toBeNull();
  });

  it('accepts with a typed identity', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ writes }) });
    const row = await findItem('fake-a/swift-2-0611');
    await user.click(within(row).getByRole('button', { name: 'Accept' }));
    expect(within(row).getAllByRole('radio').map((r) => r.getAttribute('aria-label') ?? r.parentElement?.textContent)).toEqual([
      'acme/swift-2', 'acme/swift-1', 'Another identity',
    ]);
    await user.click(within(row).getByRole('radio', { name: 'Another identity' }));
    await user.type(within(row).getByLabelText('Reason'), 'the June release');
    await user.click(within(row).getByRole('button', { name: 'Accept' }));
    expect(within(row).getByText('Pick or type the identity this id is.')).toBeTruthy();
    expect(writes).toHaveLength(0);

    await user.type(within(row).getByPlaceholderText('lab/model'), 'acme/swift-1');
    await user.click(within(row).getByRole('button', { name: 'Accept' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].path).toBe('/admin/v1/catalog/review/13/accept');
    expect(JSON.parse(writes[0].body!)).toEqual({ identity: 'acme/swift-1' });
  });

  it('rejects with a reason', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ hash: '#/review', routes: [signedInAs('change'), ...reviewRoutes({ writes })] });
    const row = await findItem('fake-a/swift-latest');
    expect(within(row).queryByRole('button', { name: 'Accept' })).toBeNull();
    expect(screen.queryAllByRole('button', { name: 'Accept' })).toHaveLength(0);
    await user.click(within(row).getByRole('button', { name: 'Reject' }));
    await user.click(within(row).getByRole('button', { name: 'Reject' }));
    expect(within(row).getByText('Say why.')).toBeTruthy();
    expect(writes).toHaveLength(0);

    await user.type(within(row).getByLabelText('Reason'), 'an alias, not a model');
    await user.type(within(row).getByLabelText('On behalf of'), 'TICKET-7');
    const before = lists(calls);
    await user.click(within(row).getByRole('button', { name: 'Reject' }));
    await waitFor(() => expect(lists(calls)).toBe(before + 1));
    expect(writes).toHaveLength(1);
    expect(writes[0].path).toBe('/admin/v1/catalog/review/11/reject');
    expect(writes[0].body).toBeUndefined();
    expect(writes[0].headers['X-Bobr-Reason']).toBe('an alias, not a model');
    expect(writes[0].headers['X-Bobr-On-Behalf-Of']).toBe('TICKET-7');
  });

  it('refuses a control character in Reason or On behalf of', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/review', routes: [signedInAs('change'), ...reviewRoutes({ writes })] });
    const row = await findItem('fake-a/swift-latest');
    await user.click(within(row).getByRole('button', { name: 'Reject' }));
    const refused = 'A request header cannot carry "\u0007". Remove line breaks, tabs and other control characters.';
    fireEvent.change(within(row).getByLabelText('Reason'), { target: { value: 'an alias\u0007' } });
    await user.click(within(row).getByRole('button', { name: 'Reject' }));
    expect(within(row).getByText(refused).previousElementSibling).toBe(within(row).getByLabelText('Reason'));

    fireEvent.change(within(row).getByLabelText('Reason'), { target: { value: 'an alias' } });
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
    await user.type(within(row).getByLabelText('Reason'), 'an alias');
    const button = within(row).getByRole('button', { name: 'Reject' }) as HTMLButtonElement;
    await user.click(button);
    await waitFor(() => expect(button.disabled).toBe(true));
    release();
    await waitFor(() => expect(within(row).queryByLabelText('Reason')).toBeNull());
  });

  it('keeps the picked suggestion when tabbing past the typed identity', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ writes }) });
    const row = await findItem('fake-a/Swift-2');
    await user.click(within(row).getByRole('button', { name: 'Accept' }));
    const picked = within(row).getByRole('radio', { name: 'acme/swift-2' }) as HTMLInputElement;
    picked.focus();
    await user.tab();
    expect(document.activeElement).toBe(within(row).getByPlaceholderText('lab/model'));
    await user.tab();
    expect(document.activeElement).toBe(within(row).getByLabelText('Reason'));
    expect(picked.checked).toBe(true);
    await user.keyboard('same model, other case');
    await user.click(within(row).getByRole('button', { name: 'Accept' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(JSON.parse(writes[0].body!)).toEqual({ identity: 'acme/swift-2' });
  });

  it('says what accepting a guard does when it names no source', async () => {
    const guard = { id: 33, project: 'demo', kind: 'guard', subject: 'demo:churn', details: { guard: 'churn', text: 'too many changes' }, status: 'open', opened_at: '2026-11-24T09:00:00Z' };
    const { user } = renderWithApp({ hash: '#/review', routes: reviewRoutes({ items: [guard as unknown as ReviewItem] }) });
    const row = await findItem('demo:churn');
    await user.click(within(row).getByRole('button', { name: 'Accept' }));
    expect(row.querySelector('.rv-form p')?.textContent).toBe(
      'Accepting runs its source again with its guards skipped. Every other open guard item of this source is accepted with it. ' +
        'If the run does not finish, the item stays open.',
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
    await user.click(within(row).getByRole('button', { name: 'Accept' }));
    expect(row.querySelector('.rv-form p')?.textContent).toBe(
      'Accepting runs source demo again with its guards skipped. Every other open guard item of this source is accepted with it. ' +
        'If the run does not finish, the item stays open.',
    );
    await user.type(within(row).getByLabelText('Reason'), 'the price is right');
    await user.click(within(row).getByRole('button', { name: 'Accept' }));
    expect(await within(row).findByText('accepting a guard needs the admin role in project demo')).toBeTruthy();
    expect(within(row).getByLabelText('Reason')).toBeTruthy();
    expect((within(row).getByRole('button', { name: 'Accept' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('shows no buttons to a read user', async () => {
    renderWithApp({ hash: '#/review', routes: [signedInAs('read'), ...reviewRoutes()] });
    await findItem('fake-a/swift-latest');
    expect(subjects()).toHaveLength(9);
    expect(screen.queryAllByRole('button', { name: 'Accept' })).toHaveLength(0);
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
