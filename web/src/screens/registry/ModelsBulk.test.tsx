// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { ModelSpec } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { priceKeeping, UNCONFIRMED_TEXT, withPriceSource } from './ModelsBulk';

const model = (name: string, version: number, spec: ModelSpec) => ({
  project: 'demo', kind: 'model', name, version, spec, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com',
});

// large-1: its own price, set by hand, linked to the catalog. mid-1: no price of its own; one entry's price comes
// from the vendor's list, the other's was typed in. embed-1: no price at all.
const LARGE: ModelSpec = {
  types: ['chat'], catalog: 'acme/swift-3', price: { input: 3, output: 15 },
  route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }, { vendor: 'fake-b', vendor_model: 'b-large' }] }],
};
const MID: ModelSpec = {
  types: ['chat'],
  route: [
    { vendors: [{ vendor: 'fake-a', vendor_model: 'a-mid', price: { input: 0.1, output: 0.4, source: 'listing' } }] },
    { vendors: [{ vendor: 'fake-c', vendor_model: 'c-mid', price: { input: 0.2, output: 0.8 } }] },
  ],
};
const EMBED: ModelSpec = { types: ['embedding'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-embed' }] }] };
// small-1-1214: added as a copy of small-1, so its price was carried and no catalog has confirmed it.
const COPIED: ModelSpec = {
  types: ['chat'], price: { input: 0.2, output: 0.8, source: 'carried' },
  route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'small-1-1214' }] }],
};
const MODELS = [model('embed-1', 7, EMBED), model('large-1', 4, LARGE), model('mid-1', 2, MID)];

interface Refusal { status: number; code: string; message: string }

// routes answers the registry's lists, and POST /admin/v1/change-sets as the server does: one change per write,
// ids 0 on a dry run, a set when two or more change. posts records each change-set request.
function routes(posts: ApiRequest[], refuse?: Refusal): FixtureRoute[] {
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: m![1] === 'model' ? MODELS : [] }) },
    {
      method: 'POST',
      path: '/admin/v1/change-sets',
      reply: (req) => {
        posts.push(req);
        if (refuse) return { status: refuse.status, body: { error: { code: refuse.code, message: refuse.message } } };
        const dry = req.query.get('dry_run') === 'true';
        const body = JSON.parse(req.body!) as { title?: string; writes: { kind: string; name: string; spec?: unknown; delete?: boolean }[] };
        const changes = body.writes.map((w, i) => {
          const was = MODELS.find((o) => o.name === w.name)!;
          return {
            id: dry ? 0 : 40 + i, project: 'demo', kind: w.kind, name: w.name, version: was.version + 1, before: was.spec,
            after: w.delete ? null : w.spec, reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com',
            actor_kind: 'user', created_at: '2026-12-15T10:00:00Z',
          };
        });
        const set = changes.length > 1
          ? { id: dry ? 0 : 12, project: 'demo', title: body.title ?? '', note: '', actor: 'ana@example.com', actor_kind: 'user', size: changes.length, created_at: '2026-12-15T10:00:00Z' }
          : null;
        return { body: { change_set: set, changes, unchanged: [], warnings: [] } };
      },
    },
  ];
}

const reader: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
};
const bar = () => screen.getByRole('group', { name: 'Selected models' });
async function tick(user: UserEvent, ...names: string[]) {
  for (const n of names) await user.click(await screen.findByRole('checkbox', { name: `Select ${n}` }));
}

describe('priceKeeping and withPriceSource', () => {
  it('reads how each model keeps its prices', () => {
    expect(priceKeeping(LARGE)).toBe('hand');
    expect(priceKeeping(MID)).toBe('mixed');
    expect(priceKeeping(EMBED)).toBe('none');
    expect(priceKeeping(withPriceSource(MID, 'catalog'))).toBe('follow');
    expect(priceKeeping(COPIED)).toBe('unconfirmed');
    expect(priceKeeping({ ...MID, route: [...MID.route!, { vendors: [{ vendor: 'fake-b', vendor_model: 'b-mid', price: { input: 1, output: 2, source: 'carried' } }] }] })).toBe('unconfirmed');
  });

  it('to the catalog: a price set by hand turns to the catalog, one that follows stays, and no price is added', () => {
    expect(withPriceSource(MID, 'catalog')).toEqual({
      types: ['chat'],
      route: [
        { vendors: [{ vendor: 'fake-a', vendor_model: 'a-mid', price: { input: 0.1, output: 0.4, source: 'listing' } }] },
        { vendors: [{ vendor: 'fake-c', vendor_model: 'c-mid', price: { input: 0.2, output: 0.8, source: 'catalog' } }] },
      ],
    });
    expect(withPriceSource(LARGE, 'catalog').price).toEqual({ input: 3, output: 15, source: 'catalog' });
    expect(withPriceSource(LARGE, 'catalog').route).toEqual(LARGE.route);
    expect(withPriceSource(EMBED, 'catalog')).toEqual(EMBED);
    // A copied price is one the price pass keeps current already: Follow vendor prices leaves it as it is.
    expect(withPriceSource(COPIED, 'catalog')).toEqual(COPIED);
  });

  it("by hand: each price that follows turns manual, and one with no source is a person's already", () => {
    const tracked: ModelSpec = {
      types: ['chat'], price: { input: 3, source: 'carried' },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a', lane: 'batch', price: { input: 1, source: 'catalog' } }] }],
    };
    expect(withPriceSource(tracked, 'manual')).toEqual({
      types: ['chat'], price: { input: 3, source: 'manual' },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a', lane: 'batch', price: { input: 1, source: 'manual' } }] }],
    });
    expect(withPriceSource(LARGE, 'manual')).toEqual(LARGE);
  });
});

describe('models list', () => {
  it('is a table with a filter: the type chips and the filter field narrow it', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models?type=embedding' });
    const table = await screen.findByRole('table', { name: 'Models' });
    expect([...table.querySelectorAll('.dtbl-title a')].map((a) => a.textContent)).toEqual(['embed-1']);
    const chips = screen.getByRole('group', { name: 'Types' });
    expect(chips.classList.contains('seg')).toBe(true);
    expect(within(chips).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')])).toEqual([
      ['All 3', 'false'], ['Chat 2', 'false'], ['Embedding 1', 'true'],
    ]);
    // The type is the switch's: the search field holds only words, and no chip repeats the type.
    expect((screen.getByRole('textbox', { name: 'Search models' }) as HTMLInputElement).value).toBe('');
    expect(document.querySelector('.fchip')).toBeNull();
    await user.click(within(chips).getByRole('button', { name: 'Chat 2' }));
    await waitFor(() => expect(location.hash).toBe('#/models?type=chat'));
  });

  it('on a phone the Filters button counts the type the switch holds, which has no chip, and Clear filters takes it away', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes: routes([]), hash: '#/models?type=embedding' });
      await user.click(await screen.findByRole('button', { name: 'Filters, 1 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      expect(within(within(sheet).getByRole('group', { name: 'Types' })).getByRole('button', { name: 'Embedding 1' }).getAttribute('aria-pressed')).toBe('true');
      expect(sheet.querySelectorAll('.fchip')).toHaveLength(0);
      await user.click(within(sheet).getByRole('button', { name: 'Clear filters' }));
      await waitFor(() => expect(location.hash).toBe('#/models'));
      expect(screen.getByRole('button', { name: 'Filters', hidden: true }).textContent).toBe('Filters');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("says how each price is kept in the price's tooltip and to a screen reader, never on a second line", async () => {
    renderWithApp({ routes: routes([]), hash: '#/models' });
    await screen.findByRole('table', { name: 'Models' });
    const price = (name: string) => screen.getByRole('link', { name }).closest('tr')!.querySelector('.mb-price') as HTMLElement;
    const keep = (name: string) => price(name).querySelector('small')?.textContent;
    expect(keep('large-1')).toBe('set by hand');
    expect(keep('mid-1')).toBe('partly set by hand');
    expect(keep('embed-1')).toBeUndefined();
    expect(price('large-1').querySelector('small')?.className).toBe('sr');
    expect(price('large-1').getAttribute('title')).toBe('Set by hand');
    expect(price('mid-1').getAttribute('title')).toMatch(/\. Partly set by hand$/);
    expect(price('embed-1').getAttribute('title')).toBeNull();
  });

  it('says a type of the address no model has as a chip, which the Filters count holds once, as the switch has no option for it', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models?type=video' });
    await screen.findByText('No models match');
    expect(within(screen.getByRole('group', { name: 'Types' })).queryByRole('button', { pressed: true })).toBeNull();
    await user.click(screen.getByRole('button', { name: /^Remove filter: Type is video/i }));
    await waitFor(() => expect(window.location.hash).toBe('#/models'));
    expect(await screen.findByRole('link', { name: 'large-1' })).toBeTruthy();
  });

  it('marks a copied price as not confirmed, on the list and in the bulk price drawer', async () => {
    const withCopied: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: [...MODELS, model('small-1-1214', 1, COPIED)] }) };
    const { user } = renderWithApp({ routes: [withCopied, ...routes([])], hash: '#/models' });
    await screen.findByRole('table', { name: 'Models' });
    // The warning is a pill after the model's name, on its line; the price cell holds the price alone.
    const copied = screen.getByRole('link', { name: 'small-1-1214' }).closest('tr') as HTMLElement;
    const pill = within(copied.querySelector('th.dtbl-title') as HTMLElement).getByText('Price not confirmed');
    expect([pill.getAttribute('title'), pill.closest('.dtbl-after') !== null]).toEqual([UNCONFIRMED_TEXT, true]);
    expect(copied.querySelector('.mb-price small')).toBeNull();
    await tick(user, 'large-1', 'small-1-1214');
    await user.click(within(bar()).getByRole('button', { name: 'Follow vendor prices' }));
    const dialog = screen.getByRole('dialog', { name: 'Follow vendor prices · 2 models' });
    expect(within(dialog).getByText('Now 1 is set by hand and 1 has a copied price not yet confirmed.')).toBeTruthy();
  });

  it("ticks rows, and the bar offers the list's actions", async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await tick(user, 'large-1', 'mid-1');
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    expect(within(bar()).getAllByRole('button').map((b) => b.textContent)).toEqual(['Replace with...', 'Change vendors', 'Set limits', 'Follow vendor prices', 'Rename', 'Delete', 'Clear']);
    const rename = within(bar()).getByRole('button', { name: 'Rename' }) as HTMLButtonElement;
    expect(rename.disabled).toBe(false);
    expect(rename.title).toBe('');
    await user.click(within(bar()).getByRole('button', { name: 'Clear' }));
    expect(screen.queryByRole('group', { name: 'Selected models' })).toBeNull();
  });

  it('shows no checkboxes to a person who may only read', async () => {
    renderWithApp({ routes: [reader, ...routes([])], hash: '#/models' });
    await screen.findByRole('table', { name: 'Models' });
    await screen.findByRole('link', { name: 'large-1' });
    expect(screen.queryAllByRole('checkbox')).toEqual([]);
  });

  it('follows vendor prices: the review is the dry run, a model with no price says so, one apply writes them all', async () => {
    const posts: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(posts), hash: '#/models' });
    await tick(user, 'embed-1', 'large-1', 'mid-1');
    await user.click(within(bar()).getByRole('button', { name: 'Follow vendor prices' }));
    const dialog = screen.getByRole('dialog', { name: 'Follow vendor prices · 3 models' });
    expect((within(dialog).getByRole('radio', { name: 'Follow vendor prices' }) as HTMLInputElement).checked).toBe(true);
    expect(within(dialog).getByText('Now 1 is set by hand, 1 is partly set by hand and 1 has no price.')).toBeTruthy();
    expect(dialog.textContent).toContain('mid-1 is not linked to the catalog, so no vendor price reaches it yet.');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    expect(posts[0].query.get('dry_run')).toBe('true');
    expect(JSON.parse(posts[0].body!)).toEqual({
      title: 'Follow vendor prices on 2 models',
      writes: [
        { kind: 'model', name: 'large-1', expected_version: 4, spec: { ...LARGE, price: { input: 3, output: 15, source: 'catalog' } } },
        { kind: 'model', name: 'mid-1', expected_version: 2, spec: withPriceSource(MID, 'catalog') },
      ],
    });
    expect(within(dialog).getByRole('heading', { name: 'bobr warns' })).toBeTruthy();
    expect(dialog.textContent).toContain('model embed-1 has no price, so nothing changes for it.');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(posts[1].query.get('dry_run')).toBeNull();
    const done = await screen.findByText(/Set 2 models to follow vendor prices\./);
    expect(done.closest('[role="status"]')).toBeTruthy();
  });

  it('sets prices by hand: only the prices that follow change', async () => {
    const posts: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(posts), hash: '#/models' });
    await tick(user, 'mid-1');
    await user.click(within(bar()).getByRole('button', { name: 'Follow vendor prices' }));
    const dialog = screen.getByRole('dialog', { name: 'Follow vendor prices · mid-1' });
    await user.click(within(dialog).getByRole('radio', { name: 'Set by hand' }));
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    expect(JSON.parse(posts[0].body!)).toEqual({
      title: 'Set the prices of 1 model by hand',
      writes: [{ kind: 'model', name: 'mid-1', expected_version: 2, spec: withPriceSource(MID, 'manual') }],
    });
    expect(withPriceSource(MID, 'manual').route[0].vendors[0].price?.source).toBe('manual');
  });

  it('holds the review when no picked model has a price', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await tick(user, 'embed-1');
    await user.click(within(bar()).getByRole('button', { name: 'Follow vendor prices' }));
    const dialog = screen.getByRole('dialog', { name: 'Follow vendor prices · embed-1' });
    expect(within(dialog).getByText("None of these models has a price. Set one on the model's page first.")).toBeTruthy();
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("refuses to delete a model still used, in the server's words, and says what to do", async () => {
    const posts: ApiRequest[] = [];
    const used = { status: 409, code: 'conflict', message: 'model large-1 is still used by operation support.reply' };
    const { user } = renderWithApp({ routes: routes(posts, used), hash: '#/models' });
    await tick(user, 'large-1');
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete large-1' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('model large-1 is still used by operation support.reply. Replace it everywhere first.');
    expect(JSON.parse(posts[0].body!)).toEqual({ title: 'Delete 1 model', writes: [{ kind: 'model', name: 'large-1', delete: true, expected_version: 4 }] });
  });

  it('says to replace each one when the server names more than one model', async () => {
    const used = { status: 409, code: 'conflict', message: 'model embed-1 is still used by operation search.embed; model large-1 is still used by operation support.reply' };
    const { user } = renderWithApp({ routes: routes([], used), hash: '#/models' });
    await tick(user, 'embed-1', 'large-1');
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 2 models' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('alert')).textContent).toMatch(/support\.reply\. Replace each one everywhere first\.$/);
  });

  it('deletes models nothing uses, as one change set', async () => {
    const posts: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(posts), hash: '#/models' });
    await tick(user, 'embed-1', 'mid-1');
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 2 models' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const apply = await within(dialog).findByRole('button', { name: 'Delete 2 models' });
    expect(apply.className).toContain('danger');
    await user.click(apply);
    expect(await screen.findByText(/Deleted 2 models\./)).toBeTruthy();
    expect(JSON.parse(posts[1].body!).writes).toEqual([
      { kind: 'model', name: 'embed-1', delete: true, expected_version: 7 },
      { kind: 'model', name: 'mid-1', delete: true, expected_version: 2 },
    ]);
  });
});

describe('models list: what the filter shows and ticks', () => {
  // ALIASED answers one more model, found only by its alias.
  const ALIASED: FixtureRoute = {
    method: 'GET', path: '/admin/v1/objects/model',
    reply: () => ({ body: [...MODELS, model('small-9', 1, { types: ['chat'], aliases: ['acme-fast'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-small' }] }] })] }),
  };
  const shown = () => [...screen.getByRole('table', { name: 'Models' }).querySelectorAll('.dtbl-title a')].map((a) => a.textContent);

  it('matches free text against the name, the catalog id and the aliases, and the vendor facet against the route', async () => {
    renderWithApp({ routes: [ALIASED, ...routes([])], hash: '#/models?q=swift' });
    await screen.findByRole('table', { name: 'Models' });
    expect(shown()).toEqual(['large-1']);
    cleanup();
    renderWithApp({ routes: [ALIASED, ...routes([])], hash: '#/models?q=acme-fast' });
    await screen.findByRole('table', { name: 'Models' });
    expect(shown()).toEqual(['small-9']);
    cleanup();
    renderWithApp({ routes: [ALIASED, ...routes([])], hash: '#/models?vendor=fake-c' });
    await screen.findByRole('table', { name: 'Models' });
    expect(shown()).toEqual(['mid-1']);
  });

  it('forgets the ticks when the filter changes, and the header box ticks only the rows shown', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await tick(user, 'embed-1');
    expect(within(bar()).getByText('1 selected')).toBeTruthy();
    await user.click(within(screen.getByRole('group', { name: 'Types' })).getByRole('button', { name: 'Chat 2' }));
    await waitFor(() => expect(shown()).toEqual(['large-1', 'mid-1']));
    expect(screen.queryByRole('group', { name: 'Selected models' })).toBeNull();
    await user.click(screen.getByRole('checkbox', { name: 'Select all shown rows' }));
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
  });

  it('renames one model from the bar', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await tick(user, 'mid-1');
    const rename = within(bar()).getByRole('button', { name: 'Rename' }) as HTMLButtonElement;
    expect(rename.disabled).toBe(false);
    await user.click(rename);
    expect(screen.getByRole('dialog', { name: 'Rename · model mid-1' })).toBeTruthy();
  });

  it('keeps a single edit a single entry: one model, one write, no change set', async () => {
    const posts: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(posts), hash: '#/models' });
    await tick(user, 'large-1');
    await user.click(within(bar()).getByRole('button', { name: 'Follow vendor prices' }));
    const dialog = screen.getByRole('dialog', { name: 'Follow vendor prices · large-1' });
    expect(dialog.textContent).not.toContain('not linked to the catalog');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 1 change' }));
    const done = await screen.findByText(/Set 1 model to follow vendor prices\./);
    expect(done.closest('[role="status"]')!.textContent).not.toContain('One entry in history.');
    expect(JSON.parse(posts[1].body!).writes).toHaveLength(1);
  });
});

describe('models list: built as every list is', () => {
  const toolbar = () => screen.getByRole('toolbar', { name: 'Models' });
  const table = () => screen.getByRole('table', { name: 'Models' });
  const shown = () => [...table().querySelectorAll('.dtbl-title a')].map((a) => a.textContent);
  const search = () => screen.getByRole('textbox', { name: 'Search models' }) as HTMLInputElement;
  const foot = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;

  it('puts the toolbar under the header and the table edge to edge in the list body, with the count under it', async () => {
    renderWithApp({ routes: routes([]), hash: '#/models' });
    await screen.findByRole('table', { name: 'Models' });
    const tb = toolbar();
    expect(tb.parentElement?.className).toBe('rg');
    const body = tb.nextElementSibling as HTMLElement;
    expect(body.classList.contains('lbody')).toBe(true);
    expect(body.contains(table())).toBe(true);
    expect(table().closest('.card, .content')).toBeNull();
    expect(table().classList.contains('sticky')).toBe(true);
    expect(tb.firstElementChild?.firstElementChild).toBe(screen.getByRole('group', { name: 'Types' }));
    expect(within(tb).getByRole('textbox', { name: 'Search models' })).toBeTruthy();
    expect(within(tb).getByRole('button', { name: 'Add filter' })).toBeTruthy();
    expect(within(tb).getByRole('button', { name: 'Columns' })).toBeTruthy();
    expect(within(tb).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: 'Filter models' })).toBeNull();
    expect(foot()).toBe('3 models');
  });

  it('draws a name as a plain link to its page and each vendor of the route as a tag', async () => {
    renderWithApp({ routes: routes([]), hash: '#/models' });
    const name = await screen.findByRole('link', { name: 'mid-1' });
    expect([name.getAttribute('href'), name.className, name.closest('th')?.className]).toEqual(['#/models/mid-1', 'dtbl-link', 'dtbl-title dtbl-cut']);
    const row = name.closest('tr') as HTMLElement;
    expect(row.querySelector('.mono')).toBeNull();
    expect([...row.querySelectorAll('.rv-tier')].map((t) => [...t.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href'), a.className])))
      .toEqual([[['fake-a', '#/vendors/fake-a', 'chip ol']], [['fake-c', '#/vendors/fake-c', 'chip ol']]]);
  });

  // A phone row: the mark, the name and the upstream state, then the types and the prices in one sentence, then what
  // the list is read for, each on a line under its label (the kit's dtbl-named): who uses the model, its calls and
  // their cost. The route's tags and the Out column would take more, so a phone leaves them to the page.
  it('draws a phone row with the state at the end of its first line, the types and one price sentence on the second, then Used by, the calls and the cost under their labels', async () => {
    renderWithApp({ routes: routes([]), hash: '#/models' });
    const row = (await screen.findByRole('link', { name: 'large-1' })).closest('tr') as HTMLElement;
    const cells = [...row.querySelectorAll('td:not(.dtbl-ck):not(.dtbl-ic)')];
    expect(cells.map((c) => [c.querySelector('.dtbl-lbl')?.textContent, c.classList.contains('dtbl-aside'), c.classList.contains('dtbl-named'), c.classList.contains('hide-phone')])).toEqual([
      ['Types', false, false, false], ['In, per 1M', false, false, false], ['Out, per 1M', false, false, true], ['Route', false, false, true],
      ['Used by', false, true, false], ['Calls, 24 hours', false, true, false], ['Cost, 24 hours', false, true, false],
      ['Upstream', true, false, false],
    ]);
    // The In cell holds the wide screen's figure and, for a phone alone, both prices in words.
    const price = cells[1];
    expect(price.querySelector('.mb-price')?.classList.contains('hide-phone')).toBe(true);
    expect(price.querySelector('.only-phone')?.textContent).toBe('$3.00 in, $15.00 out');
  });

  it('keeps the sort in the address, as Traces does: a header press writes order, and a reload reads it back', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await screen.findByRole('table', { name: 'Models' });
    expect(shown()).toEqual(['embed-1', 'large-1', 'mid-1']);
    await user.click(within(table()).getByRole('button', { name: /^Model/ }));
    expect(window.location.hash).toBe('#/models?order=-name');
    expect(shown()).toEqual(['mid-1', 'large-1', 'embed-1']);
    // The prices sort too, by the lowest rate a model bills; a model with no rate bills nothing, so it is the cheapest.
    await user.click(within(table()).getByRole('button', { name: /^In, per 1M/ }));
    expect(window.location.hash).toBe('#/models?order=in');
    expect(shown()).toEqual(['embed-1', 'mid-1', 'large-1']);
    await user.click(within(table()).getByRole('button', { name: /^Out, per 1M/ }));
    await user.click(within(table()).getByRole('button', { name: /^Out, per 1M/ }));
    expect(window.location.hash).toBe('#/models?order=-out');
    expect(shown()).toEqual(['large-1', 'mid-1', 'embed-1']);
    // The order stays through a change of the filter, and the default order is no parameter.
    await user.click(within(screen.getByRole('group', { name: 'Types' })).getByRole('button', { name: /^Chat/ }));
    expect(window.location.hash).toBe('#/models?order=-out&type=chat');
    await user.click(within(table()).getByRole('button', { name: /^Model/ }));
    expect(window.location.hash).toBe('#/models?type=chat');
  });

  it('opens on the order the address names', async () => {
    renderWithApp({ routes: routes([]), hash: '#/models?order=-name' });
    await screen.findByRole('table', { name: 'Models' });
    expect(shown()).toEqual(['mid-1', 'large-1', 'embed-1']);
    expect(screen.getByRole('columnheader', { name: /^Model/ }).getAttribute('aria-sort')).toBe('descending');
  });

  it('adds a vendor with Add filter, beside the type of the switch, and takes it away with its chip', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models?type=chat' });
    await screen.findByRole('table', { name: 'Models' });
    expect(shown()).toEqual(['large-1', 'mid-1']);
    expect(foot()).toBe('2 of 3 models');
    await user.click(within(toolbar()).getByRole('button', { name: 'Add filter' }));
    const dialog = screen.getByRole('dialog', { name: 'Add filter' });
    // The builder offers the vendor only: the type is the switch's.
    expect([...within(dialog).getByRole('combobox', { name: 'Field' }).querySelectorAll('option')].map((o) => o.textContent)).toEqual(['Vendor']);
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Value' }), 'fake-c');
    await user.click(within(dialog).getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(location.hash).toBe('#/models?type=chat&vendor=fake-c'));
    await waitFor(() => expect(shown()).toEqual(['mid-1']));
    // One chip, the vendor's: the type is the switch's.
    expect([...document.querySelectorAll('.fchip')].map((c) => c.textContent)).toEqual(['Vendor is fake-c']);
    await user.click(screen.getByRole('button', { name: 'Remove filter: Vendor is fake-c' }));
    await waitFor(() => expect(location.hash).toBe('#/models?type=chat'));
    await waitFor(() => expect(shown()).toEqual(['large-1', 'mid-1']));
  });

  it('takes a typed type:embedding on Enter, as the old filter box did: the switch moves and the field empties', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await screen.findByRole('table', { name: 'Models' });
    await user.type(search(), 'type:embedding{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/models?type=embedding'));
    await waitFor(() => expect(shown()).toEqual(['embed-1']));
    expect(within(screen.getByRole('group', { name: 'Types' })).getByRole('button', { name: 'Embedding 1' }).getAttribute('aria-pressed')).toBe('true');
    expect(search().value).toBe('');
    expect(document.querySelector('.fchip')).toBeNull();
  });

  it('keeps the vendor when the switch changes the type, and writes the type first in the address', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models?vendor=fake-a' });
    await screen.findByRole('table', { name: 'Models' });
    await user.click(within(screen.getByRole('group', { name: 'Types' })).getByRole('button', { name: 'Chat 2' }));
    await waitFor(() => expect(location.hash).toBe('#/models?type=chat&vendor=fake-a'));
    await waitFor(() => expect(shown()).toEqual(['large-1', 'mid-1']));
    await user.click(within(screen.getByRole('group', { name: 'Types' })).getByRole('button', { name: 'All 3' }));
    await waitFor(() => expect(location.hash).toBe('#/models?vendor=fake-a'));
  });

  it('searches by plain words as they are typed', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await screen.findByRole('table', { name: 'Models' });
    await user.type(search(), 'swift');
    await waitFor(() => expect(location.hash).toBe('#/models?q=swift'));
    await waitFor(() => expect(shown()).toEqual(['large-1']));
  });

  it('hides a column from the columns menu and keeps the choice; the status and the name cannot be hidden', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await screen.findByRole('table', { name: 'Models' });
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    expect(((await screen.findByRole('checkbox', { name: 'Status' })) as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByRole('checkbox', { name: 'Model' }) as HTMLInputElement).disabled).toBe(true);
    await user.click(screen.getByRole('checkbox', { name: 'Route' }));
    await waitFor(() => expect(within(table()).queryByRole('columnheader', { name: 'Route' })).toBeNull());
    expect(localStorage.getItem('bobr-cols:models')).toContain('route');
    expect(screen.getByRole('button', { name: 'Columns, 1 hidden' })).toBeTruthy();
  });

  it('draws compact rows when the row height says so', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await screen.findByRole('table', { name: 'Models' });
    await user.click(screen.getByRole('button', { name: 'Row height: Comfortable' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Compact' }));
    await waitFor(() => expect(table().classList.contains('compact')).toBe(true));
  });

  it('says when nothing matches, under the toolbar, with the way back to the whole list', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models?type=chat&q=zzz' });
    const empty = (await screen.findByText('No models match')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('Nothing matches these filters.');
    expect(search().value).toBe('zzz');
    await user.click(within(empty).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(location.hash).toBe('#/models'));
    await waitFor(() => expect(shown()).toEqual(['embed-1', 'large-1', 'mid-1']));
  });

  it('docks the bar of ticked rows under the list', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await tick(user, 'large-1');
    // The kit's docked bar (dock "foot"), drawn right after the list body.
    expect(bar().className).toBe('bulk-bar foot');
    expect(bar().previousElementSibling?.classList.contains('lbody')).toBe(true);
    expect(bar().parentElement?.className).toBe('rg');
  });

  it("takes the last apply's toast away when the next action starts: the list is on useBulk", async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await tick(user, 'large-1', 'mid-1');
    await user.click(within(bar()).getByRole('button', { name: 'Follow vendor prices' }));
    const dialog = screen.getByRole('dialog', { name: 'Follow vendor prices · 2 models' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 2 changes' }));
    const said = await screen.findByText(/Set 2 models to follow vendor prices\./);
    expect(within(said.closest('.toast') as HTMLElement).getByRole('button', { name: 'Undo all 2' })).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    // An apply clears the ticks; the toast stays until the next action's drawer opens.
    await tick(user, 'embed-1');
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    expect(screen.getByRole('dialog', { name: 'Delete embed-1' })).toBeTruthy();
    expect(screen.queryByText(/Set 2 models to follow vendor prices\./)).toBeNull();
  });
});
