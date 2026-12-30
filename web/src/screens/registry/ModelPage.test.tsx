// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { ModelThinking } from '../../api/types';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { thinkingFixtures } from '../../fixtures/thinking';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog, identityAnswer } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry } from './fixtures';
import { releaseDay } from './Models';

// The tests run in Node; the app's types leave Node's out, so name the one global they set.
declare const process: { env: Record<string, string | undefined> };

// dayOf answers the model's calls and cost of the last 24 hours, which the header asks the analytics query for, with
// these rows; asked holds each question.
const dayAsked: { grain?: string; by?: string[]; where?: string }[] = [];
const dayOf = (rows: { keys: string[]; values: number[] }[]): FixtureRoute => ({
  method: 'POST', path: '/admin/v1/query',
  reply: (req) => {
    dayAsked.push(JSON.parse(req.body ?? '{}') as (typeof dayAsked)[number]);
    return { body: { columns: [], filters: [], source: 'rollup', approximate: false, rows, totals: { keys: [], values: [] } } };
  },
});
const all = [dayOf([{ keys: ['large-1'], values: [1204, 3.1] }]), ...registry, ...capacity, ...catalog, ...spend];
const card = (title: string) => screen.getByRole('heading', { name: title }).closest('.card') as HTMLElement;
// facts is the header's line of facts, the kit's PageHeader facts; the Catalog facts card has a Released of its own.
const facts = () => document.querySelector('header.hdr > .hdr-facts') as HTMLElement;
// fact is the chip that starts with label, without the label: "Context" gives "200,000". Undefined when none does.
const factChip = (label: string) => [...facts().querySelectorAll('.chip')].find((c) => c.firstElementChild?.textContent === label);
const fact = (label: string) => {
  const chip = factChip(label);
  return chip ? chip.textContent!.slice(label.length) : undefined;
};
const levels = () => within(card('Thinking')).getAllByRole('listitem').map((li) => li.textContent);
// operations serves these operations in place of the fixtures' own.
const operations = (list: [string, Record<string, unknown>][]) => ({
  method: 'GET',
  path: '/admin/v1/objects/operation',
  reply: () => ({
    body: list.map(([name, spec]) => ({ project: 'demo', kind: 'operation', name, version: 1, spec, updated_at: '2026-12-01T00:00:00Z', updated_by: 'ana@example.com' })),
  }),
});

// thinkingOf answers GET /admin/v1/thinking/levels with m alone.
const thinkingOf = (m: ModelThinking) => ({ method: 'GET', path: '/admin/v1/thinking/levels', reply: () => ({ body: { models: [m] } }) });
// sends is a route entry's six rows: none and minimal round up to low, low, medium and high go as they are, and max
// goes under the vendor's own word for it.
const sends = (max: string): ModelThinking['vendors'][number]['sends'] => [
  ...(['none', 'minimal', 'low'] as const).map((level) => ({ level, sent: 'low', word: 'Low', wire: '' })),
  { level: 'medium', sent: 'medium', word: 'Medium', wire: '' },
  { level: 'high', sent: 'high', word: 'High', wire: '' },
  { level: 'max', sent: 'max', word: max, wire: '' },
];
// LARGE is large-1 on a route that takes max: fake-a first, sent OpenAI's words (Xhigh), then fake-b, sent
// Anthropic's (Max).
const LARGE: ModelThinking = {
  name: 'large-1', model: 'large-1', levels: ['low', 'medium', 'high', 'max'],
  vendors: [
    { vendor: 'fake-a', vendor_model: 'fake-a/large-1', tier: 0, lane: 'sync', sends: sends('Xhigh') },
    { vendor: 'fake-b', vendor_model: 'large-1-b', tier: 0, lane: 'sync', sends: sends('Max') },
  ],
};

describe('model page', () => {
  it('writes a release day short, with its year when that is not this one', () => {
    expect(releaseDay('2026-11-20', new Date('2026-12-27T10:00:00Z'))).toBe('Nov 20');
    expect(releaseDay('2025-11-20', new Date('2026-12-27T10:00:00Z'))).toBe('Nov 20, 2025');
    expect(releaseDay('2026-11-20', new Date('2027-06-01T10:00:00Z'))).toBe('Nov 20, 2026');
  });

  // Twelve and fourteen hours east of UTC, where noon UTC is the next day, and eleven west.
  it.each(['Pacific/Auckland', 'Pacific/Kiritimati', 'Pacific/Pago_Pago'])('writes the stored release day, and its year, wherever the browser is: %s', (zone) => {
    const tz = process.env.TZ;
    process.env.TZ = zone;
    try {
      const now = new Date('2026-12-27T10:00:00Z');
      expect(releaseDay('2026-11-20', now)).toBe('Nov 20');
      // The last day of a year stays in its year: it is no Jan 1 of the next.
      expect(releaseDay('2025-12-31', now)).toBe('Dec 31, 2025');
      expect(releaseDay('2026-01-01', now)).toBe('Jan 1');
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
  });

  it('shows the catalog facts and its last 24 hours of use as chips in its header, with no strip of its own under it', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    expect(fact('Context')).toBe('200,000');
    // A date is the app's short date, as "Retiring Jan 27" is; the day as the catalog wrote it is its tooltip.
    expect(fact('Released')).toBe(releaseDay('2026-11-20'));
    expect(factChip('Released')?.getAttribute('title')).toBe('2026-11-20');
    // Its calls and spend are of the last 24 hours, the range its card and the lists' numbers are of, and of this model alone.
    expect(fact('Last 24 hours')).toBe('1,204 calls, $3.10');
    expect(facts().textContent).not.toContain('7 days');
    const asked = dayAsked[dayAsked.length - 1];
    expect([asked.grain, asked.by, asked.where]).toEqual(['calls', ['model'], 'model:large-1']);
    expect(fact('Types')).toBe('Chat');
    expect(fact('Updated')).toMatch(/^\S+, /);
    // The family is a link to its page, the kit's tag.
    const family = within(facts()).getByRole('link', { name: 'large' });
    expect([family.getAttribute('href'), family.className]).toEqual(['#/families/large', 'chip ol']);
    expect(document.querySelector('.props')).toBeNull();
    // The catalog identity is the header's id: a chip beside the name that copies it.
    expect(within(document.querySelector('header.hdr .hdr-bar') as HTMLElement).getByRole('button', { name: 'Copy the id acme/swift-3' })).toBeTruthy();
  });

  it('counts the calls of the last 24 hours made under a name the model had: one question names them all', async () => {
    // large-1 was large-0 until today: the calls before the rename are under that name.
    const renamed: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/model',
      reply: async (req) => {
        const list = JSON.parse((await fixtureTransport(registry)(req)).body) as { name: string }[];
        return { body: list.map((o) => (o.name === 'large-1' ? { ...o, former_names: ['large-0'] } : o)) };
      },
    };
    const before = dayAsked.length;
    await renderSettled({ routes: [renamed, dayOf([{ keys: ['large-1'], values: [4, 0.1] }, { keys: ['large-0'], values: [1200, 3] }]), ...all], hash: '#/models/large-1' });
    expect(fact('Formerly')).toBe('large-0');
    expect(fact('Last 24 hours')).toBe('1,204 calls, $3.10');
    expect(dayAsked.slice(before).map((q) => q.where)).toEqual(['model:large-1,large-0']);
  });

  it('says a model with no call in the last 24 hours in numbers, not with a dash', async () => {
    // The question names the model, so an answer with no row is no call: there are no others to fold it into.
    await renderSettled({ routes: [dayOf([]), ...all], hash: '#/models/large-1' });
    expect(fact('Last 24 hours')).toBe('0 calls, $0.00');
  });

  it('says once that the last 24 hours cannot be read when the query fails', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'down' } } }) };
    await renderSettled({ routes: [broken, ...all], hash: '#/models/large-1' });
    expect(fact('Calls and spend, 24 hours')).toBe('Could not be read');
    expect(factChip('Last 24 hours')).toBeUndefined();
  });

  it('lists each thinking level with the operations that use it', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    const rows = levels();
    // support.reply asks for medium, and for low in its low-thinking A/B arm; agents.plan asks for max, which
    // large-1 lacks: it is sent high. No operation that runs large-1 leaves it unset.
    // Each level names its operations, each the operation's tag as a list draws it, under a line that labels the two
    // sides: the card says no "1 operation", and no name stands alone with nothing to say what it is.
    expect(rows.map((t) => t?.replace(/fake-.*High(?=[a-z])/, ''))).toEqual(['Lowsupport.reply', 'Mediumsupport.reply', 'Highagents.plan']);
    const thinking = within(card('Thinking'));
    expect(thinking.getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([
      ['support.reply', '#/operations/support.reply', 'chip ol'], ['support.reply', '#/operations/support.reply', 'chip ol'],
      ['agents.plan', '#/operations/agents.plan', 'chip ol'],
    ]);
    expect([...card('Thinking').querySelectorAll('.rg-levels-h span')].map((x) => x.textContent)).toEqual(['Level', 'Operations']);
    expect(card('Thinking').textContent).not.toMatch(/\d operations?/);
  });

  it('names the first three operations of a level and counts the rest in a link to the Operations list', async () => {
    const asks = operations(['a', 'b', 'c', 'd', 'e'].map((n): [string, Record<string, unknown>] =>
      [`ops.${n}`, { type: 'chat', settings: { model: 'large-1', thinking: 'low' } }]));
    await renderSettled({ routes: [asks, ...all], hash: '#/models/large-1' });
    expect(levels()[0]).toBe('Lowops.aops.bops.cand 2 more');
    const more = within(card('Thinking')).getByRole('link', { name: 'and 2 more' });
    expect(more.getAttribute('href')).toBe('#/operations?model=large-1');
  });

  it("lists the model's thinking levels in its vendors' words", async () => {
    await renderSettled({ routes: [thinkingOf(LARGE), ...all], hash: '#/models/large-1' });
    const thinking = card('Thinking');
    // The route takes max, which large-1's own capabilities lack; its first vendor, fake-a, is sent Xhigh for it.
    // Only max reaches the two vendors under different words, so only its row says what each gets. agents.plan asks
    // for max, so it is on that row, and no operation asks for high.
    expect(levels()).toEqual(['Lowsupport.reply', 'Mediumsupport.reply', 'HighNone', 'Xhighfake-a gets Xhigh, fake-b gets Maxagents.plan']);
    expect(within(thinking).getByText('fake-a gets Xhigh, fake-b gets Max').className).toContain('muted');
    const hint = thinking.querySelector('.card-h .rg-hint') as HTMLElement;
    expect(hint.textContent).toBe("in fake-a's words");
    // A vendor's name is a name, in the text face, and the kit's link to the vendor's page.
    const vendor = within(hint).getByRole('link', { name: 'fake-a' });
    expect(vendor.className).toBe('ent');
    expect(vendor.getAttribute('href')).toBe('#/vendors/fake-a');
  });

  it("adds no hint when the vendors' words are bobr's, and says what each vendor gets where they differ", async () => {
    // The demo's rows: fake-a and fake-b are sent Low, Medium and High as they are; fake-c is sent High for medium.
    await renderSettled({ routes: [...thinkingFixtures(), ...all], hash: '#/models/large-1' });
    expect(levels()).toEqual(['Lowsupport.reply', 'Mediumfake-a gets Medium, fake-b gets Medium, fake-c gets Highsupport.reply', 'Highagents.plan']);
    expect(card('Thinking').querySelector('.card-h .rg-hint')).toBeNull();
  });

  it('counts an operation under a level the route adds to the model, not under the level below it', async () => {
    // agents.plan asks for max, which large-1's own capabilities lack but fake-a and fake-b take, so it is sent max.
    const asks = operations([
      ['support.reply', { group: 'agents', type: 'chat', settings: { model: 'large-1', thinking: 'medium' } }],
      ['agents.plan', { group: 'agents', type: 'chat', settings: { model: 'large-1', thinking: 'max' } }],
    ]);
    await renderSettled({ routes: [thinkingOf(LARGE), asks, ...all], hash: '#/models/large-1' });
    expect(levels()).toEqual(['LowNone', 'Mediumsupport.reply', 'HighNone', 'Xhighfake-a gets Xhigh, fake-b gets Maxagents.plan']);
  });

  it('counts an operation under the level its route rounds to when no entry takes the level it asks for', async () => {
    // fake-c's own capabilities, the route's only entry, have low and high: medium is sent high.
    const narrow: ModelThinking = {
      name: 'large-1', model: 'large-1', levels: ['low', 'high'],
      vendors: [{
        vendor: 'fake-c', vendor_model: 'c-large-1', tier: 0, lane: 'sync',
        sends: (['none', 'minimal', 'low', 'medium', 'high', 'max'] as const).map((level, i) => (
          i < 3 ? { level, sent: 'low', word: 'Low', wire: '' } : { level, sent: 'high', word: 'High', wire: '' })),
      }],
    };
    const asks = operations([['support.reply', { group: 'agents', type: 'chat', settings: { model: 'large-1', thinking: 'medium' } }]]);
    await renderSettled({ routes: [thinkingOf(narrow), asks, ...all], hash: '#/models/large-1' });
    expect(levels()).toEqual(['LowNone', 'Highsupport.reply']);
  });

  it("names a level its first vendor sends as another level by bobr's word", async () => {
    // fake-a is sent Low for both minimal and low.
    const shared: ModelThinking = {
      name: 'large-1', model: 'large-1', levels: ['minimal', 'low', 'high'],
      vendors: [LARGE.vendors[0]],
    };
    await renderSettled({ routes: [thinkingOf(shared), ...all], hash: '#/models/large-1' });
    expect([...card('Thinking').querySelectorAll('.rg-levels li > div')].map((d) => d.textContent)).toEqual(['Minimal', 'Low', 'High']);
    expect(card('Thinking').querySelector('.card-h .rg-hint')).toBeNull();
  });

  it("lists the model's own levels in bobr's words while its route's levels load", async () => {
    const pending = { method: 'GET', path: '/admin/v1/thinking/levels', reply: () => new Promise<never>(() => {}) };
    await renderSettled({ routes: [pending, ...all], hash: '#/models/large-1' });
    expect(levels()).toEqual(['Lowsupport.reply', 'Mediumsupport.reply', 'Highagents.plan']);
    expect(card('Thinking').querySelector('.card-h .rg-hint')).toBeNull();
  });

  it("lists the model's own levels in bobr's words when its route's levels cannot be read", async () => {
    const down = { method: 'GET', path: '/admin/v1/thinking/levels', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'down' } } }) };
    await renderSettled({ routes: [down, ...all], hash: '#/models/large-1' });
    expect(levels()).toEqual(['Lowsupport.reply', 'Mediumsupport.reply', 'Highagents.plan']);
    expect(card('Thinking').querySelector('.card-h .rg-hint')).toBeNull();
  });

  it('counts an A/B arm that runs the model at the level that arm asks for', async () => {
    // agents.plan runs small-1 at low; one of its arms runs large-1 at high.
    const plan = operations([['agents.plan', {
      group: 'agents', type: 'chat', settings: { model: 'small-1', thinking: 'low' },
      variants: [{ name: 'a', weight: 50 }, { name: 'b', weight: 50, settings: { model: 'large-1', thinking: 'high' } }],
    }]]);
    await renderSettled({ routes: [plan, ...all], hash: '#/models/large-1' });
    expect(levels()).toEqual(['LowNone', 'MediumNone', 'Highagents.plan']);
    expect(within(card('Thinking')).queryByRole('link', { name: 'None' })).toBeNull();
  });

  it('counts a level the model lacks under the level the server sends for it', async () => {
    // large-1 declares low, medium and high. Minimal and none round up to low, as none is not declared; max,
    // with nothing above it, rounds down to high.
    const asks = operations([
      ['support.reply', { group: 'agents', type: 'chat', settings: { model: 'large-1', thinking: 'minimal' } }],
      ['support.classify', { group: 'agents', type: 'chat', settings: { model: 'large-1', thinking: 'none' } }],
      ['agents.plan', { group: 'agents', type: 'chat', settings: { model: 'large-1', thinking: 'max' } }],
    ]);
    await renderSettled({ routes: [asks, ...all], hash: '#/models/large-1' });
    expect(levels()).toEqual(['Lowsupport.classifysupport.reply', 'MediumNone', 'Highagents.plan']);
  });

  it('names the operations that leave the level unset when no level above them sets one', async () => {
    // With no project settings, search.rerank and support.classify's variant small ask for no level at all.
    const bare = { method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ body: [] }) };
    await renderSettled({ routes: [bare, ...all], hash: '#/models/small-2' });
    const rows = within(card('Thinking')).getAllByRole('listitem').map((li) => li.textContent);
    expect(rows).toEqual(['NoneNone', 'LowNone', 'Not setsearch.reranksupport.classify']);
  });

  it('says in Capabilities that the model has no thinking control, and in its facts that it has no catalog link, with no card for either', async () => {
    await renderSettled({ routes: all, hash: '#/models/small-1' });
    // No thinking control is a capability: it is said in the Capabilities card, which keeps the facts on one line.
    expect(factChip('Thinking')).toBeUndefined();
    expect(within(card('Capabilities')).getByText('Thinking', { selector: 'dt' }).nextElementSibling?.textContent).toBe('No control');
    expect(factChip('Version')).toBeUndefined();
    expect(fact('Catalog')).toBe('Not linked');
    // No identity, so the header has no id chip.
    expect(document.querySelector('header.hdr .idchip')).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Thinking' })).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Catalog facts' })).toBeNull();
    // Capabilities takes the Thinking card's place beside Price.
    expect(card('Capabilities').parentElement?.classList.contains('rg-top')).toBe(true);
    expect(factChip('Context')).toBeUndefined();
    expect(factChip('Released')).toBeUndefined();
  });

  it('has Edit as a button at every width, and Rename, Duplicate and Replace everywhere in one More menu', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/models/large-1' });
    const header = document.querySelector('header.hdr') as HTMLElement;
    const more = within(header).getByRole('button', { name: 'More for model large-1' });
    const actions = [...more.closest('.more')!.parentElement!.children];
    expect(actions.map((el) => (el.classList.contains('more') ? 'More' : el.textContent))).toEqual(['More', 'Edit']);
    // The kit's header hides its own icon and crumbs on a phone; the actions hide nothing.
    expect(header.querySelector('.acts')!.querySelector('.hide-phone, .only-phone')).toBeNull();
    await user.click(more);
    expect(within(header).getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Rename', 'Duplicate', 'Replace everywhere', 'Delete']);
    await user.click(within(header).getByRole('menuitem', { name: 'Duplicate' }));
    expect(await screen.findByRole('dialog', { name: /^Duplicate/ })).toBeTruthy();
  });

  it('opens Replace from the More menu, and from the Used by card, where the places it moves are listed', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/models/large-1' });
    const link = within(card('Used by')).getByRole('link', { name: 'Replace everywhere' });
    expect([link.getAttribute('href'), link.className]).toEqual(['#/replace?from=large-1', 'btn out xs']);
    await user.click(screen.getByRole('button', { name: 'More for model large-1' }));
    await user.click(screen.getByRole('menuitem', { name: 'Replace everywhere' }));
    expect(window.location.hash).toBe('#/replace?from=large-1');
  });

  it('keeps the Thinking and Catalog facts cards for a model that has them, and no fact for either', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    expect(card('Thinking')).toBeTruthy();
    expect(card('Catalog facts')).toBeTruthy();
    expect(factChip('Thinking')).toBeUndefined();
    expect(factChip('Catalog')).toBeUndefined();
  });

  it('counts the operations that inherit their level under the level they run at', async () => {
    // search.rerank and support.classify's variant small run small-2 with no thinking of their own: the project's
    // default, low, is what they run.
    await renderSettled({ routes: all, hash: '#/models/small-2' });
    const rows = within(card('Thinking')).getAllByRole('listitem').map((li) => li.textContent);
    expect(rows[0]).toMatch(/^None.*None$/);
    expect(rows[1]).toBe('Lowsearch.reranksupport.classify');
  });

  it('shows the catalog facts with a link to the catalog page', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    const facts = card('Catalog facts');
    expect(within(facts).getByText('Knowledge cutoff')).toBeTruthy();
    expect(within(facts).getByRole('link', { name: 'Open in the catalog' }).getAttribute('href')).toBe('#/catalog/acme/swift-3');
    const fact = (label: string) => within(facts).getByText(label, { selector: 'dt' }).nextElementSibling?.textContent;
    expect(fact('Status')).toBe('Available');
    expect(fact('Source')).toBe('A catalog file');
  });

  it('says when the catalog lacks the identity', async () => {
    const gone = { method: 'GET', path: /^\/admin\/v1\/catalog\/models\/acme\/swift-3$/, reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'no such model' } } }) };
    await renderSettled({ routes: [gone, ...all], hash: '#/models/large-1' });
    // The identity is in mono, so the sentence spans two elements: read the paragraph's whole text.
    expect(within(card('Catalog facts')).getByText((_, el) => el?.tagName === 'P' && el.textContent === 'The catalog has no acme/swift-3.')).toBeTruthy();
    expect(factChip('Context')).toBeUndefined();
  });

  it('offers to try again when the catalog cannot be read', async () => {
    let fail = true;
    const flaky = {
      method: 'GET', path: /^\/admin\/v1\/catalog\/models\/acme\/swift-3$/,
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'down' } } } : { body: identityAnswer('acme/swift-3') }),
    };
    const { user } = await renderSettled({ routes: [flaky, ...all], hash: '#/models/large-1' });
    const facts = card('Catalog facts');
    expect(within(facts).getByRole('alert').textContent).toContain('Could not read the catalog.');
    fail = false;
    await user.click(within(facts).getByRole('button', { name: 'Try again' }));
    expect(await within(card('Catalog facts')).findByRole('link', { name: 'Open in the catalog' })).toBeTruthy();
  });

  it("says under its route when bobr stops sending to a vendor, with the server's numbers", async () => {
    const { calls } = await renderSettled({ routes: all, hash: '#/models/large-1' });
    const rules = await within(card('Route')).findByText('When a vendor keeps failing');
    expect(rules.nextElementSibling?.textContent).toMatch(/^After 5 failures in a row, .* for 30\u00a0s, .* never longer than 1 hour\. .* for 5 minutes\. .* has run 5\.0\u00a0s,/);
    expect(calls.filter((c) => c.path === '/admin/v1/status')).toHaveLength(1);
  });

  it('keeps Used by and calls the changes History', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    expect(within(card('Used by')).getByRole('link', { name: 'support.reply' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'History' })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Changes' })).toBeNull();
    expect(within(card('Capabilities')).queryByText('Thinking levels')).toBeNull();
  });
});

describe("a model's header", () => {
  const header = () => document.querySelector('header.hdr') as HTMLElement;

  it('draws the crumb line from the project down and the name as a plain title', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    const crumbs = within(header()).getByRole('navigation', { name: 'Breadcrumb' });
    const links = [...crumbs.querySelectorAll('a')];
    // The project first, then the section, which is the page's own crumb: three levels, "demo / Models / large-1".
    expect(links).toHaveLength(2);
    expect(links[0].classList.contains('crumb-root')).toBe(true);
    expect([links[1].textContent, links[1].getAttribute('href')]).toEqual(['Models', '#/models']);
    expect(crumbs.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('large-1');
    const h1 = within(header()).getByRole('heading', { level: 1 });
    expect(h1.textContent).toBe('large-1');
    expect(h1.querySelector('.mono')).toBeNull();
  });

  it('has Edit as the one filled button, last, as the operation page has', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    const acts = [...header().querySelector('.acts')!.children];
    expect(acts.at(-1)?.textContent).toBe('Edit');
    expect([...document.querySelectorAll('.rg .btn.pri')].map((el) => el.textContent)).toEqual(['Edit']);
  });

  it('says a name no model has as every missing object is said: an icon, a title, one sentence and the way back', async () => {
    await renderSettled({ routes: all, hash: '#/models/never-was' });
    const empty = (await screen.findByText('No model named never-was')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('It may have been renamed or deleted, or the address is mistyped.');
    const back = within(empty).getByRole('link', { name: 'All models' });
    expect([back.getAttribute('href'), back.className]).toEqual(['#/models', 'btn out']);
    // No model, so no state, no facts and no actions in the header.
    expect(header().querySelector('.acts')).toBeNull();
    expect(header().querySelector('.hdr-facts')).toBeNull();
    expect(header().querySelector('[data-tone]')).toBeNull();
  });

  it('says a model that sets no output limit in the one wording for an unset value', async () => {
    // small-2 of the fixtures sets no max_output_tokens; large-1 sets one.
    await renderSettled({ routes: all, hash: '#/models/small-2' });
    expect(within(card('Capabilities')).getByText('Max output tokens').nextElementSibling?.textContent).toBe('Not set');
  });
});

// The server's answer to a delete, without taking the model out of the demo the other tests read.
const deleted = (kind: string, name: string): FixtureRoute => ({
  method: 'DELETE', path: `/admin/v1/objects/${kind}/${name}`,
  reply: () => ({ body: { object: null, change: { id: 700, project: 'demo', kind, name, version: 5, before: {}, after: null } } }),
});
const signedInAs = (role: 'read' | 'change'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

describe("Delete in the model page's More menu", () => {
  it('asks in a red confirm with an optional note, deletes the version shown, says so in a toast and opens the list', async () => {
    const { user, calls } = await renderSettled({ routes: [deleted('model', 'embed-1'), ...all], hash: '#/models/embed-1' });
    await user.click(screen.getByRole('button', { name: 'More for model embed-1' }));
    const item = screen.getByRole('menuitem', { name: 'Delete' });
    // Last in the menu, and in red.
    expect(screen.getAllByRole('menuitem').at(-1)).toBe(item);
    expect(item.classList.contains('danger')).toBe(true);
    await user.click(item);
    const confirm = await screen.findByRole('dialog', { name: 'Delete model embed-1?' });
    expect(confirm.querySelector('.dlg-text')?.textContent).toMatch(/^bobr keeps the deleted version in the change history, so it can be reverted/);
    expect(confirm.querySelector('.dlg-text')?.textContent).toMatch(/An object that others still use is\s+not deleted\.$/);
    const go = within(confirm).getByRole('button', { name: 'Delete model' });
    expect(go.className).toBe('btn pri danger');
    await user.type(within(confirm).getByLabelText('Note (optional)'), 'No longer served');
    await user.click(go);
    await waitFor(() => expect(window.location.hash).toBe('#/models'));
    const sent = calls.filter((c) => c.method === 'DELETE');
    expect(sent.map((c) => [c.path, c.headers['X-Bobr-Reason']])).toEqual([['/admin/v1/objects/model/embed-1', 'No longer served']]);
    // It names the version the page shows, so a change made meanwhile is refused, not deleted with it.
    expect(sent[0].query.get('expected_version')).toMatch(/^[1-9]\d*$/);
    expect([...document.querySelectorAll('.toasts .toast-m')].map((m) => m.textContent)).toEqual(['Deleted the model embed-1.']);
    expect(screen.queryByRole('dialog', { name: 'Delete model embed-1?' })).toBeNull();
  });

  it('keeps the dialog open with what the server says when the model is still used, and Cancel deletes nothing', async () => {
    const refused: FixtureRoute = {
      method: 'DELETE', path: '/admin/v1/objects/model/large-1',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'model large-1 is still used by operation support.reply' } } }),
    };
    const { user, calls } = await renderSettled({ routes: [refused, ...all], hash: '#/models/large-1' });
    await user.click(screen.getByRole('button', { name: 'More for model large-1' }));
    await user.click(screen.getByRole('menuitem', { name: 'Delete' }));
    const confirm = await screen.findByRole('dialog', { name: 'Delete model large-1?' });
    await user.click(within(confirm).getByRole('button', { name: 'Delete model' }));
    expect((await within(confirm).findByRole('alert')).textContent).toBe('model large-1 is still used by operation support.reply');
    // A refusal is a 409 as a changed version is: the dialog read the model again, and it is the version the page shows.
    expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/model/large-1')).toHaveLength(1);
    expect(window.location.hash).toBe('#/models/large-1');
    expect(document.querySelector('.toasts .toast-m')).toBeNull();
    await user.click(within(confirm).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'Delete model large-1?' })).toBeNull();
    expect(calls.filter((c) => c.method === 'DELETE')).toHaveLength(1);
    expect(screen.getByRole('heading', { level: 1, name: 'large-1' })).toBeTruthy();
  });

  it('reads the model again when it was changed since the page read it, says so, and deletes the version now stored on the next press', async () => {
    // The model was saved somewhere else after this page read its lists: the server holds version 9, and refuses a
    // delete that names another, in the words internal/store writes.
    const NOW = 9;
    const stored = {
      project: 'demo', kind: 'model', name: 'embed-1', version: NOW, spec: { types: ['embedding'] }, updated_at: '2026-12-01T00:00:00Z', updated_by: 'bo@example.com',
    };
    const one: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/model/embed-1', reply: () => ({ body: stored }) };
    const versioned: FixtureRoute = {
      method: 'DELETE', path: '/admin/v1/objects/model/embed-1',
      reply: (req, m) => (req.query.get('expected_version') === String(NOW)
        ? deleted('model', 'embed-1').reply(req, m)
        : { status: 409, body: { error: { code: 'conflict', message: `model embed-1 is at version ${NOW}; the write expected version ${req.query.get('expected_version')}` } } }),
    };
    const { user, calls } = await renderSettled({ routes: [one, versioned, ...all], hash: '#/models/embed-1' });
    const lists = () => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/model').length;
    const before = lists();
    await user.click(screen.getByRole('button', { name: 'More for model embed-1' }));
    await user.click(screen.getByRole('menuitem', { name: 'Delete' }));
    const confirm = await screen.findByRole('dialog', { name: 'Delete model embed-1?' });
    const go = within(confirm).getByRole('button', { name: 'Delete model' }) as HTMLButtonElement;
    await user.click(go);
    // The dialog read the model again, and says what it found in place of the server's sentence about versions.
    expect((await within(confirm).findByRole('alert')).textContent)
      .toBe('This model changed since the page read it, and is at version 9 now. Delete model deletes that version.');
    expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/model/embed-1')).toHaveLength(1);
    // The page under it reads its lists again too, and nothing was deleted yet.
    await waitFor(() => expect(lists()).toBe(before + 1));
    expect(window.location.hash).toBe('#/models/embed-1');
    expect(document.querySelector('.toasts .toast-m')).toBeNull();
    // The button is ready: the next press names the version now stored.
    expect([go.disabled, go.getAttribute('aria-disabled')]).toEqual([false, null]);
    await user.click(go);
    await waitFor(() => expect(window.location.hash).toBe('#/models'));
    const sent = calls.filter((c) => c.method === 'DELETE').map((c) => c.query.get('expected_version'));
    expect(sent).toHaveLength(2);
    expect(sent[0]).not.toBe(String(NOW));
    expect(sent[1]).toBe(String(NOW));
    expect([...document.querySelectorAll('.toasts .toast-m')].map((t) => t.textContent)).toEqual(['Deleted the model embed-1.']);
  });

  it('refuses a note that cannot travel in a header before it sends anything', async () => {
    const { user, calls } = await renderSettled({ routes: [deleted('model', 'embed-1'), ...all], hash: '#/models/embed-1' });
    await user.click(screen.getByRole('button', { name: 'More for model embed-1' }));
    await user.click(screen.getByRole('menuitem', { name: 'Delete' }));
    const confirm = await screen.findByRole('dialog', { name: 'Delete model embed-1?' });
    // A note travels in a request header, which holds 1,000 bytes.
    fireEvent.change(within(confirm).getByLabelText('Note (optional)'), { target: { value: 'x'.repeat(1001) } });
    await user.click(within(confirm).getByRole('button', { name: 'Delete model' }));
    expect((await within(confirm).findByRole('alert')).textContent).toMatch(/^Too long: a request header holds at most 1,000 bytes/);
    expect(calls.filter((c) => c.method === 'DELETE')).toHaveLength(0);
  });

  it('offers a person who may only read no menu, so no Delete', async () => {
    await renderSettled({ routes: [signedInAs('read'), ...all], hash: '#/models/embed-1' });
    expect(screen.getByRole('heading', { level: 1, name: 'embed-1' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^More for model/ })).toBeNull();
  });
});
