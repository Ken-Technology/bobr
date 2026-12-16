// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { diffAnswer, fixtures, identityAnswer, modelsAnswer } from './fixtures';

const MODELS = '/admin/v1/catalog/models';
const DIFF = '/admin/v1/catalog/diff';
const WEEK = 7 * 86400 * 1000;

const asked = (calls: ApiRequest[], path: string) => calls.filter((c) => c.path === path).map((c) => c.query);
const diffReply = (reply: FixtureRoute['reply']): FixtureRoute => ({ method: 'GET', path: DIFF, reply });
const notFound = (message: string) => ({ status: 404, body: { error: { code: 'not_found', message } } });
// listed is the identities of the list's rows, in order.
const listed = () => screen.getAllByRole('link', { name: /^[a-z]+\/[a-z]+-\d$/ }).map((a) => a.textContent);
const cells = (row: HTMLElement) => within(row).getAllByRole('cell').map((c) => c.textContent);

describe('catalog list', () => {
  it('opens as Models > Catalog > Identities', async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Models' }).getAttribute('aria-current')).toBe('page');
    expect(within(screen.getByRole('navigation', { name: 'Models' })).getByRole('link', { name: 'Catalog' }).getAttribute('aria-current')).toBe('page');
    expect(within(screen.getByRole('navigation', { name: 'Catalog' })).getByRole('link', { name: 'Identities' }).getAttribute('aria-current')).toBe('page');
    await screen.findByRole('link', { name: 'acme/swift-4' });
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2', 'acme/swift-3', 'acme/swift-4', 'nimbus/cirrus-1']);
    expect(screen.getByRole('link', { name: 'acme/swift-3' }).getAttribute('href')).toBe('#/catalog/acme/swift-3');
    const row = screen.getByRole('link', { name: 'nimbus/cirrus-1' }).parentElement!;
    expect(row.textContent).toBe('nimbus/cirrus-1nimbus/cirrus2026-10-02Preview128k');
  });

  it('sends the search and the filters from the address', async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/catalog?q=swift&lab=acme&status=ga' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    expect(Object.fromEntries(asked(calls, MODELS)[0])).toEqual({ q: 'swift', lab: 'acme', status: 'ga', limit: '50' });
    expect(screen.queryByRole('link', { name: 'nimbus/cirrus-1' })).toBeNull();
    expect((screen.getByLabelText('Search the catalog') as HTMLInputElement).value).toBe('lab:acme status:ga swift');
  });

  it('writes a new search into the address', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    await screen.findByRole('link', { name: 'nimbus/cirrus-1' });
    await user.type(screen.getByLabelText('Search the catalog'), 'provider:fake-a swift{Enter}');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'nimbus/cirrus-1' })).toBeNull());
    expect(window.location.hash).toContain('provider=fake-a');
    expect(window.location.hash).toContain('q=swift');
    const last = asked(calls, MODELS).at(-1)!;
    expect(last.get('provider')).toBe('fake-a');
    expect(last.get('q')).toBe('swift');
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2', 'acme/swift-3', 'acme/swift-4']);
  });

  it('loads more with the cursor', async () => {
    const paged: FixtureRoute = { method: 'GET', path: MODELS, reply: (req) => ({ body: modelsAnswer(req.query, 2) }) };
    const { calls, user } = renderWithApp({ routes: [paged, ...fixtures], hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-2' });
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2']);
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByRole('link', { name: 'acme/swift-4' });
    const [first, more] = asked(calls, MODELS);
    expect(first.get('cursor')).toBeNull();
    expect(more.get('cursor')).toBe(modelsAnswer(first, 2).next_cursor);
    expect(more.get('limit')).toBe('50');
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2', 'acme/swift-3', 'acme/swift-4']);
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByRole('link', { name: 'nimbus/cirrus-1' });
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('offers Try again only when asking again can help', async () => {
    const refused: FixtureRoute = {
      method: 'GET', path: MODELS,
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'status is ga, preview, deprecated or retired' } } }),
    };
    renderWithApp({ routes: [refused, ...fixtures], hash: '#/catalog?status=beta' });
    expect(await screen.findByText('status is ga, preview, deprecated or retired')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    cleanup();

    const down: FixtureRoute = { method: 'GET', path: MODELS, reply: () => ({ status: 503, body: { error: { code: 'unavailable', message: 'the catalog store is down' } } }) };
    renderWithApp({ routes: [down, ...fixtures], hash: '#/catalog' });
    expect(await screen.findByText('the catalog store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('says when the catalog is empty and when nothing matches', async () => {
    const empty: FixtureRoute = { method: 'GET', path: MODELS, reply: (req) => ({ body: modelsAnswer(req.query, 50, []) }) };
    renderWithApp({ routes: [empty, ...fixtures], hash: '#/catalog' });
    expect(await screen.findByText('The catalog is empty.')).toBeTruthy();
    const box = screen.getByText('The catalog is empty.').closest('.empty') as HTMLElement;
    expect(box.textContent).toContain(
      'The catalog fills when bobr checks its sources. Someone with the change role checks them now with Check everything now under Settings > Upstream changes.',
    );
    expect(within(box).getByRole('link', { name: 'Settings > Upstream changes' }).getAttribute('href')).toBe('#/upstream');
    expect(box.textContent).not.toContain('bobr catalog');
    cleanup();
    renderWithApp({ routes: fixtures, hash: '#/catalog?q=nothing-like-it' });
    expect(await screen.findByText('Nothing in the catalog matches.')).toBeTruthy();
    expect(screen.queryByText('The catalog is empty.')).toBeNull();
    // Clear search empties the query and lists the whole catalog again.
    const clear = screen.getByRole('link', { name: 'Clear search' });
    expect(clear.getAttribute('href')).toBe('#/catalog');
  });
});

describe("the week's changes", () => {
  it('shows what changed this week', async () => {
    const now = Date.now();
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    const strip = await screen.findByRole('region', { name: 'Changed since last week' });
    const [ask] = asked(calls, DIFF);
    const since = Date.parse(ask.get('since')!);
    expect(since).toBeGreaterThanOrEqual(now - WEEK);
    expect(since).toBeLessThanOrEqual(now - WEEK + 60_000);
    expect(ask.get('limit')).toBe('500');
    expect(within(strip).getByRole('link', { name: 'acme/swift-4 added' }).getAttribute('href')).toBe('#/catalog/acme/swift-4');
    expect(within(strip).getByText('fake-a/swift-3 input price: $3.00 to $2.40')).toBeTruthy();
    expect(within(strip).getByText('fake-a/swift-3 output price: $15.00 to $12.00')).toBeTruthy();
    expect(within(strip).queryByRole('link', { name: /fake-a\/swift-3/ })).toBeNull(); // an offer has no page
    expect(within(strip).getAllByRole('listitem')).toHaveLength(5);
    expect(within(strip).queryByText(/more$/)).toBeNull();
    expect(asked(calls, DIFF)).toHaveLength(1); // the same since on every render

    cleanup();
    renderWithApp({ routes: [diffReply(() => ({ body: diffAnswer(6) })), ...fixtures], hash: '#/catalog' });
    const eleven = await screen.findByRole('region', { name: 'Changed since last week' });
    expect(within(eleven).getAllByRole('listitem')).toHaveLength(6);
    expect(within(eleven).getByText('and 5 more')).toBeTruthy();
  });

  it('says when nothing changed', async () => {
    renderWithApp({ routes: [diffReply(() => ({ body: { changes: [] } })), ...fixtures], hash: '#/catalog' });
    expect(await screen.findByText('Nothing changed in the catalog this week.')).toBeTruthy();
  });

  it('hides the strip while the diff is not built', async () => {
    let answered = false;
    const diff = diffReply(() => {
      answered = true;
      return notFound('GET /admin/v1/catalog/diff is not built yet');
    });
    renderWithApp({ routes: [diff, ...fixtures], hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    await waitFor(() => expect(answered).toBe(true));
    await new Promise((r) => setTimeout(r, 0));
    expect(screen.queryByText('Changed since last week')).toBeNull();
    expect(screen.queryByText(/not built yet/)).toBeNull();
    expect(listed()).toHaveLength(5);
  });

  it('shows another diff error inside the strip, and the list still works', async () => {
    const diff = diffReply(() => ({ status: 500, body: { error: { code: 'internal', message: 'the catalog store is down' } } }));
    renderWithApp({ routes: [diff, ...fixtures], hash: '#/catalog' });
    const strip = await screen.findByRole('region', { name: 'Changed since last week' });
    expect(await within(strip).findByText('the catalog store is down')).toBeTruthy();
    expect(await screen.findByRole('link', { name: 'acme/swift-1' })).toBeTruthy();
  });
});

describe('one identity', () => {
  it("shows an identity's offers side by side", async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-3' });
    const table = await screen.findByRole('table', { name: 'Offers' });
    const [head, ...rows] = within(table).getAllByRole('row');
    expect(within(head).getAllByRole('columnheader').map((c) => c.textContent)).toEqual(
      ['Provider', 'Id', 'Input', 'Output', 'Cache', 'Context', 'Thinking', 'Status', 'Retires', 'Linked by'],
    );
    expect(rows).toHaveLength(3);
    expect(cells(rows[0])).toEqual(['fake-a', 'swift-3', '$2.40', '$12.00', '$0.3000', '200k', 'low, medium, high', 'Available', '-', 'A catalog file']);
    expect(cells(rows[1])).toEqual(['fake-b', 'swift-3', '$3.00', '$15.00', '-', '200k', '-', 'Available', '-', 'A catalog file']);
    expect(cells(rows[2])).toEqual(['fake-c', 'swift-3', '$3.00', '$15.00', '-', '200k', '-', 'Available', '-', 'A catalog file']);
    // The status as stored is on the hover.
    expect(within(rows[0]).getByText('Available').getAttribute('title')).toBe('ga');
    expect(calls.some((c) => c.path === '/admin/v1/catalog/models/acme/swift-3')).toBe(true);

    // A source URL on the web links the provider in a new tab; anything else is plain text.
    const link = within(rows[0]).getByRole('link', { name: 'fake-a' });
    expect(link.getAttribute('href')).toBe('https://fake-a.example.com/pricing');
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.getAttribute('rel')).toBe('noreferrer');
    expect(within(rows[1]).queryByRole('link')).toBeNull();
  });

  it('shows when an offer retires and never links a script', async () => {
    const answer = identityAnswer('acme/swift-2')!;
    const route: FixtureRoute = {
      method: 'GET',
      path: `${MODELS}/acme/swift-2`,
      reply: () => ({ body: { ...answer, offers: answer.offers.map((o, i) => (i ? o : { ...o, source_url: 'javascript:alert(1)' })) } }),
    };
    renderWithApp({ routes: [route, ...fixtures], hash: '#/catalog/acme/swift-2' });
    const table = await screen.findByRole('table', { name: 'Offers' });
    const [, a, b] = within(table).getAllByRole('row');
    expect(cells(a)[8]).toBe('2026-12-14, successor acme/swift-3');
    expect(within(a).queryByRole('link')).toBeNull();
    expect(within(b).getByRole('link', { name: 'fake-b' }).getAttribute('href')).toBe('https://fake-b.example.com/pricing');
  });

  it("shows the identity's facts, its family a link to the filtered list", async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-3' });
    const family = await screen.findByRole('link', { name: 'acme/swift' });
    expect(family.getAttribute('href')).toBe('#/catalog?family=acme%2Fswift');
    const fact = (label: string) => screen.getByText(label, { selector: 'dt' }).nextElementSibling?.textContent;
    expect(fact('Released')).toBe('2026-11-20');
    expect(fact('Open weights')).toBe('No');
    expect(fact('Input modalities')).toBe('text, image');
    expect(fact('Output modalities')).toBe('text');
    expect(fact('Context window')).toBe('200k');
    expect(fact('Source')).toBe('A catalog file');
    expect(fact('Status')).toBe('Available');
  });

  it("keeps its own Facts card: titled Facts, with no link back to the catalog", async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-3' });
    await screen.findByRole('link', { name: 'acme/swift' });
    expect(screen.getByRole('heading', { name: 'Facts' })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Catalog facts' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open in the catalog' })).toBeNull();
  });

  it('shows the family timeline with this model marked', async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-3' });
    const timeline = await screen.findByRole('list', { name: 'Family timeline' });
    const items = within(timeline).getAllByRole('listitem');
    expect(items.map((li) => within(li).getByRole('link').textContent)).toEqual(['acme/swift-1', 'acme/swift-2', 'acme/swift-3', 'acme/swift-4']);
    expect(items.map((li) => li.getAttribute('aria-current'))).toEqual([null, null, 'true', null]);
    expect(within(items[2]).getByText('this model')).toBeTruthy();
    expect(within(items[0]).getByText('2025-12-01')).toBeTruthy();
    expect(within(timeline).getAllByText('this model')).toHaveLength(1);
  });

  it("links the project's models that are this identity", async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-3' });
    expect((await screen.findByRole('link', { name: 'large-1' })).getAttribute('href')).toBe('#/models/large-1');
    expect(screen.queryByText(/bobr model import/)).toBeNull();

    await user.click(within(screen.getByRole('list', { name: 'Family timeline' })).getByRole('link', { name: 'acme/swift-4' }));
    expect(await screen.findByText("None of this project's models is this identity.")).toBeTruthy();
    expect(screen.queryByText(/bobr model import/)).toBeNull();
    expect(screen.queryByRole('link', { name: 'large-1' })).toBeNull();
  });

  it("shows the server's message for an unknown identity", async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog/acme/nope' });
    expect(await screen.findByText('catalog model acme/nope does not exist')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All of the catalog' }).getAttribute('href')).toBe('#/catalog');
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('offers Try again on an identity only when asking again can help', async () => {
    const answer = (status: number, code: string, message: string): FixtureRoute => ({
      method: 'GET', path: `${MODELS}/acme/swift-3`, reply: () => ({ status, body: { error: { code, message } } }),
    });
    renderWithApp({ routes: [answer(400, 'invalid', 'acme/swift-3 is not a catalog id'), ...fixtures], hash: '#/catalog/acme/swift-3' });
    expect(await screen.findByText('acme/swift-3 is not a catalog id')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    cleanup();

    renderWithApp({ routes: [answer(500, 'internal', 'the catalog store is down'), ...fixtures], hash: '#/catalog/acme/swift-3' });
    expect(await screen.findByText('the catalog store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });
});
