// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, cleanup, render, screen, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { actSentence } from './ActAction';
import { ItemActions } from './actions';
import { inboxItems, inboxRoutes } from './fixtures';
import type { InboxItem } from './types';
import { byTitle, findTitle, queryTitle } from './testTitle';

const PRICE = 'fake-a lowered the price of large-1: input $3.00 -> $2.40, output $15.00 -> $12.00 per 1M tokens. You set this price by hand.';
const NIMBUS = 'fake-a lists fake-a/nimbus-2, a model this project does not use yet.';
const VERSION = 'fake-b lists small-1-1214, which looks like a newer version of small-1 (a guess from its name).';
const rowOf = (title: string) => byTitle(title).closest('tr') as HTMLElement;
const acts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/act');
const byId = (id: string) => inboxItems(new Date()).find((i) => i.id === id)!;
const one = (over: Partial<InboxItem>) => ({ ...byId('price_change:large-1:fake-a:3f9a0c1b2d4e'), ...over }) as InboxItem;
// changeKey answers GET /admin/v1/me as a change key: the server asks it on whose behalf it writes.
const changeKey: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci-bot', kind: 'key', role: 'change' } }),
};
const behalfOf = (r: ApiRequest) => r.headers['X-Bobr-On-Behalf-Of'];
const signedInAs = (role: 'read' | 'change'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

describe('inbox actions', () => {
  it('words each action as one sentence', () => {
    const price = byId('price_change:large-1:fake-a:3f9a0c1b2d4e');
    expect(actSentence(price, 'apply_price')).toBe(
      'Calls to large-1 at fake-a bill $2.40 in, $12.00 out per 1M tokens from now on, in place of $3.00 in, $15.00 out per 1M tokens. The price stays yours: the catalog does not change it later.');
    expect(actSentence({ ...price, set_by_hand: false }, 'apply_price')).toMatch(/per 1M tokens\. Later changes follow your rule for price changes\.$/);
    expect(actSentence(price, 'follow_price')).toBe(
      'Calls to large-1 at fake-a bill $2.40 in, $12.00 out per 1M tokens from now on, in place of $3.00 in, $15.00 out per 1M tokens, and the catalog keeps the price current from then on, as your rule for price changes says.');
    const version = byId('new_version:fake-b/small-1-1214:small-1');
    expect(actSentence(version, 'add_model')).toBe(
      'bobr adds small-1-1214 as a model, a copy of small-1 that sends small-1-1214 to fake-b. Nothing switches to it. Its price is copied until a catalog lists one: price not confirmed.');
    // The item names the id fake-a lists, fake-a/nimbus-2, as the vendor's list shows it.
    expect(actSentence(byId('new_model:fake-a/nimbus-2'), 'add_model')).toBe('bobr adds fake-a/nimbus-2 as a model, routed to fake-a. Nothing uses it yet.');
    expect(actSentence({ ...byId('new_model:fake-a/nimbus-2'), price_confirmed: false }, 'add_model')).toBe(
      'bobr adds fake-a/nimbus-2 as a model, routed to fake-a. Nothing uses it yet. No catalog lists a price for it yet, so its calls are recorded at no cost until one does.');
    const limits = byId('limits_change:large-1:9b1c2d3e4f5a');
    expect(actSentence(limits, 'apply_limits')).toBe('large-1 gets max output 32,000 -> 64,000 tokens.');
    expect(actSentence(one({ changes: [
      { field: 'context_window', before: '128000', after: '200000' }, { field: 'tools', before: 'false', after: 'true' },
      { field: 'json_schema', before: 'true', after: 'false' }, { field: 'vision', before: 'no', after: 'yes' },
    ] }), 'apply_limits')).toBe('large-1 gets context window 128,000 -> 200,000 tokens, tools off -> on, JSON schema on -> off and vision no -> yes.');
    expect(actSentence(one({ model: undefined, price_before: undefined }), 'apply_price')).toMatch(/^Calls to large-1 at fake-a bill .* in place of no price\./);
    expect(actSentence(price, 'undo')).toBe('bobr puts back what this change replaced, as one change in history. This item will not open again. If something changed the same object since, bobr changes nothing and says what changed.');
  });

  it("draws an item's first action filled, and as the kit's outline in a box that asks for outlines", () => {
    const price = byId('price_change:large-1:fake-a:3f9a0c1b2d4e');
    const props = { item: price, canChange: true, notify: () => undefined, done: () => undefined };
    const classes = () => screen.getAllByRole('button').map((b) => [b.textContent, b.className]);
    render(<ItemActions {...props} />);
    expect(classes()).toEqual([['Use this price', 'btn pri sm'], ['Always follow', 'btn out sm'], ['Dismiss', 'btn gh sm']]);
    cleanup();
    // The box says outline to each action, which draws the outline button itself: no stylesheet repaints a filled one.
    render(<ItemActions {...props} outline />);
    expect(classes()).toEqual([['Use this price', 'btn out sm'], ['Always follow', 'btn out sm'], ['Dismiss', 'btn gh sm']]);
  });

  it('applies a price after asking, then undoes it from the toast', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await findTitle(PRICE);
    const apply = within(rowOf(PRICE)).getByRole('button', { name: 'Use this price' });
    // The Inbox has no filled button: a row's first action is an outline like the one beside it.
    expect(apply.classList.contains('out')).toBe(true);
    expect(within(rowOf(PRICE)).getByRole('button', { name: 'Always follow' }).classList.contains('out')).toBe(true);
    await user.click(apply);
    const dialog = screen.getByRole('dialog', { name: 'Use this price for large-1' });
    // The names in its sentence, a model's and a vendor's, are in the text face.
    expect(dialog.querySelector('.dlg-text')?.textContent).toMatch(/^Calls to large-1 at fake-a bill /);
    expect(dialog.querySelector('.dlg-text .mono')).toBeNull();
    await user.type(within(dialog).getByRole('textbox', { name: 'Note (optional)' }), 'cheaper now');
    await user.click(within(dialog).getByRole('button', { name: 'Use this price' }));
    expect(await screen.findByText('Applied the new price to large-1.')).toBeTruthy();
    expect(within(screen.getByText('Applied the new price to large-1.').closest('.toast') as HTMLElement).queryByRole('link')).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(JSON.parse(acts(calls)[0].body!)).toEqual({ id: 'price_change:large-1:fake-a:3f9a0c1b2d4e', action: 'apply_price' });
    expect(acts(calls)[0].headers['X-Bobr-Reason']).toBe('cheaper now');
    expect(queryTitle(PRICE)).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Undid the change. bobr put back what it replaced.')).toBeTruthy();
    expect(JSON.parse(acts(calls)[1].body!)).toEqual({ id: 'price_change:large-1:fake-a:3f9a0c1b2d4e', action: 'undo' });
    expect(acts(calls)[1].headers['X-Bobr-Reason']).toBeUndefined();
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
  });

  it('asks a change key on whose behalf it applies a price, and undoes for the same', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: [changeKey, ...inboxRoutes()] });
    await findTitle(PRICE);
    await user.click(within(rowOf(PRICE)).getByRole('button', { name: 'Use this price' }));
    const dialog = screen.getByRole('dialog', { name: 'Use this price for large-1' });
    const field = within(dialog).getByLabelText('On behalf of');
    await user.click(within(dialog).getByRole('button', { name: 'Use this price' }));
    expect(acts(calls)).toHaveLength(0);
    expect(document.activeElement).toBe(field);
    await user.type(field, 'OPS-142');
    await user.click(within(dialog).getByRole('button', { name: 'Use this price' }));
    expect(await screen.findByText('Applied the new price to large-1.')).toBeTruthy();
    expect(behalfOf(acts(calls)[0])).toBe('OPS-142');
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Undid the change. bobr put back what it replaced.')).toBeTruthy();
    expect(JSON.parse(acts(calls)[1].body!)).toEqual({ id: 'price_change:large-1:fake-a:3f9a0c1b2d4e', action: 'undo' });
    expect(behalfOf(acts(calls)[1])).toBe('OPS-142');
  });

  it('sends no note header when none is typed, and says Add model only beside Review switch', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await findTitle(VERSION);
    expect(within(rowOf(VERSION)).queryByRole('button', { name: 'Add model' })).toBeNull();
    await user.click(within(rowOf(VERSION)).getByRole('button', { name: 'Add model only' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Add small-1-1214' })).getByRole('button', { name: 'Add model only' }));
    expect(await screen.findByText('Added small-1-1214. Nothing uses it yet.')).toBeTruthy();
    const line = screen.getByText('Added small-1-1214. Nothing uses it yet.').closest('.toast') as HTMLElement;
    // Replace switches to the model just added, and keeps the vendor's id should that model be gone by then.
    expect(within(line).getByRole('link', { name: 'Review switch' }).getAttribute('href'))
      .toBe('#/replace?from=small-1&to=small-1-1214&vendor=fake-b&vendor_model=small-1-1214');
    // Beside Undo the link is in the toast's sentence: a toast has one button.
    expect(within(line).getByRole('link', { name: 'Review switch' }).className).toBe('ib-next');
    expect(acts(calls)[0].headers['X-Bobr-Reason']).toBeUndefined();
    // The model went into the demo's registry, which the next test shares: its undo takes it out again.
    await user.click(within(line).getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Undid the change. bobr put back what it replaced.')).toBeTruthy();
  });

  it('drops Review switch from the line once the add is undone, and never offers it after a plain Add model', async () => {
    const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await findTitle(VERSION);
    await user.click(within(rowOf(VERSION)).getByRole('button', { name: 'Add model only' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Add small-1-1214' })).getByRole('button', { name: 'Add model only' }));
    await screen.findByText('Added small-1-1214. Nothing uses it yet.');
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    const undone = (await screen.findByText('Undid the change. bobr put back what it replaced.')).closest('.toast') as HTMLElement;
    expect(within(undone).queryByRole('link')).toBeNull();
    await user.click(within(rowOf(NIMBUS)).getByRole('button', { name: 'Add model' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Add fake-a/nimbus-2' })).getByRole('button', { name: 'Add model' }));
    // The server names the model from the id: fake-a-nimbus-2.
    const added = (await screen.findByText(/^Added fake-a-nimbus-2\./)).closest('.toast') as HTMLElement;
    expect(within(added).getByRole('button', { name: 'Undo' })).toBeTruthy();
    expect(within(added).queryByRole('link')).toBeNull();
  });

  it('follows a price and applies limits, each with its own words', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await findTitle(PRICE);
    await user.click(within(rowOf(PRICE)).getByRole('button', { name: 'Always follow' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Always follow the price of large-1' })).getByRole('button', { name: 'Always follow' }));
    expect(await screen.findByText('Set large-1 to follow the price at fake-a.')).toBeTruthy();
    const limits = "The catalog raised large-1's max output from 32,000 to 64,000 tokens.";
    await user.click(within(rowOf(limits)).getByRole('button', { name: 'Apply limits' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Apply limits to large-1' })).getByRole('button', { name: 'Apply limits' }));
    expect(await screen.findByText('Applied the new limits to large-1.')).toBeTruthy();
    expect(acts(calls).map((c) => JSON.parse(c.body!).action)).toEqual(['follow_price', 'apply_limits']);
  });

  it('undoes what bobr applied by itself', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox?state=auto_applied', routes: inboxRoutes() });
    const title = 'fake-b lowered the price of small-2: output $1.60 -> $1.20 per 1M tokens.';
    await findTitle(title);
    const undo = within(rowOf(title)).getByRole('button', { name: 'Undo' });
    expect(undo.classList.contains('gh')).toBe(true);
    await user.click(undo);
    const dialog = screen.getByRole('dialog', { name: 'Undo: fake-b lowered the price of small-2: output $1.60 -> $1.20 per 1M tokens' });
    expect(within(dialog).getByText('bobr puts back what this change replaced, as one change in history. This item will not open again. If something changed the same object since, bobr changes nothing and says what changed.')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Undid the change. bobr put back what it replaced.')).toBeTruthy();
    expect(JSON.parse(acts(calls)[0].body!)).toEqual({ id: 'price_change:small-2:fake-b:7c1d2e3f4a5b', action: 'undo' });
    expect(queryTitle(title)).toBeNull();
    // An undo has nothing to undo in turn.
    expect(within(screen.getByText('Undid the change. bobr put back what it replaced.').closest('.toast') as HTMLElement).queryByRole('button', { name: 'Undo' })).toBeNull();
  });

  it('keeps the dialog open with the server message on a refusal', async () => {
    const refuse: FixtureRoute = { method: 'POST', path: '/admin/v1/inbox/act',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'inbox item "x" is applied, not open' } } }) };
    const { user } = renderWithApp({ hash: '#/inbox', routes: [refuse, ...inboxRoutes()] });
    await findTitle(PRICE);
    await user.click(within(rowOf(PRICE)).getByRole('button', { name: 'Use this price' }));
    const dialog = screen.getByRole('dialog', { name: 'Use this price for large-1' });
    await user.click(within(dialog).getByRole('button', { name: 'Use this price' }));
    expect(await within(dialog).findByText('inbox item "x" is applied, not open')).toBeTruthy();
    expect(screen.getByRole('dialog', { name: 'Use this price for large-1' })).toBe(dialog);
    expect(byTitle(PRICE)).toBeTruthy();
  });

  it('opens again with no error from a request it was closed during', async () => {
    let release = () => {};
    const refuse: FixtureRoute = { method: 'POST', path: '/admin/v1/inbox/act', reply: () => new Promise((ok) => {
      release = () => ok({ status: 409, body: { error: { code: 'conflict', message: 'inbox item "x" is applied, not open' } } });
    }) };
    const { user } = renderWithApp({ hash: '#/inbox', routes: [refuse, ...inboxRoutes()] });
    await findTitle(PRICE);
    await user.click(within(rowOf(PRICE)).getByRole('button', { name: 'Use this price' }));
    const dialog = screen.getByRole('dialog', { name: 'Use this price for large-1' });
    await user.click(within(dialog).getByRole('button', { name: 'Use this price' }));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    await act(async () => release());
    await user.click(within(rowOf(PRICE)).getByRole('button', { name: 'Use this price' }));
    const again = screen.getByRole('dialog', { name: 'Use this price for large-1' });
    expect(within(again).queryByRole('alert')).toBeNull();
  });

  it('refuses a note a header cannot carry, in the dialog, and sends nothing', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await findTitle(PRICE);
    await user.click(within(rowOf(PRICE)).getByRole('button', { name: 'Use this price' }));
    const dialog = screen.getByRole('dialog', { name: 'Use this price for large-1' });
    await user.click(within(dialog).getByRole('textbox', { name: 'Note (optional)' }));
    await user.paste('x'.repeat(1001));
    await user.click(within(dialog).getByRole('button', { name: 'Use this price' }));
    expect(within(dialog).getByRole('alert').textContent).toMatch(/^Too long: a request header holds at most 1,000 bytes/);
    expect(acts(calls)).toHaveLength(0);
  });

  it('offers no Undo when the answer lists none', async () => {
    const applied: FixtureRoute = { method: 'POST', path: '/admin/v1/inbox/act', reply: (req: ApiRequest) => {
      const it = inboxItems(new Date()).find((i) => i.id === JSON.parse(req.body!).id)!;
      return { body: { item: { ...it, state: 'applied', actions: [] }, changes: [], warnings: [] } };
    } };
    const { user } = renderWithApp({ hash: '#/inbox', routes: [applied, ...inboxRoutes()] });
    await findTitle(PRICE);
    await user.click(within(rowOf(PRICE)).getByRole('button', { name: 'Use this price' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Use this price for large-1' })).getByRole('button', { name: 'Use this price' }));
    expect(await screen.findByText('Applied the new price to large-1.')).toBeTruthy();
    expect(within(screen.getByText('Applied the new price to large-1.').closest('.toast') as HTMLElement).queryByRole('button', { name: 'Undo' })).toBeNull();
  });

  it('still dismisses a row that has the new buttons, with its own undo', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await findTitle(PRICE);
    await user.click(within(rowOf(PRICE)).getByRole('button', { name: 'Dismiss' }));
    expect(await screen.findByText('Dismissed 1 item. It is under Dismissed.')).toBeTruthy();
    expect(acts(calls)).toHaveLength(0);
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await findTitle(PRICE)).toBeTruthy();
    expect(acts(calls)).toHaveLength(0);
  });

  it('shows a read person no action buttons', async () => {
    renderWithApp({ hash: '#/inbox', routes: [signedInAs('read'), ...inboxRoutes()] });
    await findTitle(PRICE);
    expect(within(rowOf(PRICE)).queryByRole('button', { name: 'Use this price' })).toBeNull();
    expect(within(rowOf(PRICE)).queryByRole('button', { name: 'Always follow' })).toBeNull();
    expect(within(rowOf(VERSION)).queryByRole('button', { name: 'Add model only' })).toBeNull();
  });

  it('still leads a read person to what an item is about', async () => {
    renderWithApp({ hash: '#/inbox', routes: [signedInAs('read'), ...inboxRoutes()] });
    await findTitle(PRICE);
    expect(within(rowOf(PRICE)).getByRole('link', { name: 'Open model' }).getAttribute('href')).toBe('#/models/large-1');
    expect(within(rowOf(NIMBUS)).getByRole('link', { name: 'Open vendor' })
      .getAttribute('href')).toBe('#/vendors/fake-a');
    // Review switch opens Replace, which needs the change role: a read person gets the model's page instead.
    expect(within(rowOf(VERSION)).queryByRole('link', { name: 'Review switch' })).toBeNull();
    expect(within(rowOf(VERSION)).getByRole('link', { name: 'Open model' }).getAttribute('href')).toBe('#/models/small-1');
    const retiring = byTitle(/^mid-1 retires on /).closest('tr') as HTMLElement;
    expect(within(retiring).queryByRole('link', { name: 'Review switch' })).toBeNull();
    expect(within(retiring).getByRole('link', { name: 'Open model' }).getAttribute('href')).toBe('#/models/mid-1');
  });

  it('gives a change person Review switch to Replace', async () => {
    renderWithApp({ hash: '#/inbox', routes: [signedInAs('change'), ...inboxRoutes()] });
    await findTitle(VERSION);
    expect(within(rowOf(VERSION)).getByRole('link', { name: 'Review switch' }).getAttribute('href'))
      .toBe('#/replace?from=small-1&vendor=fake-b&vendor_model=small-1-1214');
    expect(within(rowOf(VERSION)).queryByRole('link', { name: 'Open model' })).toBeNull();
  });

  it('still leads a read person from what bobr applied by itself', async () => {
    renderWithApp({ hash: '#/inbox?state=auto_applied', routes: [signedInAs('read'), ...inboxRoutes()] });
    const title = 'fake-b lowered the price of small-2: output $1.60 -> $1.20 per 1M tokens.';
    await findTitle(title);
    expect(within(rowOf(title)).queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(within(rowOf(title)).getByRole('link', { name: 'Open model' }).getAttribute('href')).toBe('#/models/small-2');
  });
});
