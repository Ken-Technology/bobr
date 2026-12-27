// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { type ReactElement, useState } from 'react';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../../api/client';
import type { ApiObject, ModelSpec, Tier } from '../../api/types';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { asReview, describeChange } from '../../lib/describeChange';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { ADAPTERS } from './fixtures';
import { RouteEditor, routeProblems, tierTitle, withoutServerFields } from './RouteEditor';

const vendor = (name: string, spec: Record<string, unknown> = {}): ApiObject => ({
  project: 'demo', kind: 'vendor', name, version: 1,
  spec: { adapter: 'openai', base_url: `https://${name}.example.com/v1`, ...spec } as unknown as ApiObject['spec'],
  updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

// fake-a and fake-b are OpenAI vendors, fake-b with a batch API; fake-c speaks Anthropic, which serves chat only.
function serve() {
  setTransport(fixtureTransport([
    { method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ body: [vendor('fake-a'), vendor('fake-b', { batch: {} }), vendor('fake-c', { adapter: 'anthropic' })] }) },
    { method: 'GET', path: '/admin/v1/adapters', reply: () => ({ body: ADAPTERS }) },
    { method: 'GET', path: '/admin/v1/objects/rate_limit', reply: () => ({ body: [] }) },
    ...baseFixtures(),
  ]));
}

// Harness holds the route and records every route the editor writes.
function Harness({ start, seen, types }: { start: Tier[]; seen: Tier[][]; types?: string[] }): ReactElement {
  const [route, setRoute] = useState(start);
  return <RouteEditor value={route} types={types} onChange={(next) => { seen.push(next); setRoute(next); }} />;
}

function draw(start: Tier[], types?: string[]): { seen: Tier[][]; user: UserEvent; last(): Tier[] } {
  serve();
  const seen: Tier[][] = [];
  const user = userEvent.setup();
  render(<Harness start={start} seen={seen} types={types} />);
  return { seen, user, last: () => seen.at(-1)! };
}

const group = (name: string, in_: HTMLElement = document.body) => within(in_).getByRole('group', { name });
const tiers = () => group('Tiers');
// own finds a button of the list itself, not one of a list drawn inside its rows.
const own = (list: HTMLElement, name: string) =>
  within(list).getAllByRole('button', { name }).find((b) => b.closest('.rowlist') === list) as HTMLButtonElement;
// entry is vendor n of tier tier: tiers count from 0, a tier's vendors from 1.
const entry = (tier: number, n: number, in_: HTMLElement = document.body) => group(`Tier ${tier}, vendor ${n}`, in_);
const spin = (in_: HTMLElement, name: string) => within(in_).getByRole('spinbutton', { name }) as HTMLInputElement;
const select = (in_: HTMLElement, name: string) => within(in_).getByRole('combobox', { name }) as HTMLSelectElement;
const optionsOf = (s: HTMLSelectElement) => [...s.options].filter((o) => !o.hidden).map((o) => o.textContent);

const TWO: Tier[] = [
  { vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', weight: 3 }, { vendor: 'fake-b', vendor_model: 'b-large' }] },
  { vendors: [{ vendor: 'fake-b', vendor_model: 'b-large', lane: 'flex' }] },
];

describe('route editor', () => {
  it('names each tier by its place and adds a tier with one empty vendor', async () => {
    const { user, last } = draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }]);
    expect(screen.getByText(tierTitle(0))).toBeTruthy();
    // The only tier cannot be removed.
    expect(own(tiers(), 'Remove row 1').disabled).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Add tier' }));
    expect(last()).toEqual([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }, { vendors: [{ vendor: '', vendor_model: '' }] }]);
    expect(screen.getByText(tierTitle(1))).toBeTruthy();
    // The focus goes to the new tier's first field: its pool switch, drawn under its title.
    expect(document.activeElement).toBe(within(group(tierTitle(1))).getByRole('switch', { name: 'Share load as a pool' }));
    expect(own(tiers(), 'Remove row 1').disabled).toBe(false);
  });

  it('adds a vendor to a tier and fills it in', async () => {
    const { user, last } = draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }]);
    await user.click(screen.getByRole('button', { name: 'Add vendor' }));
    const second = entry(0, 2);
    await user.type(within(second).getByRole('combobox', { name: 'Vendor' }), 'fake-b');
    await user.keyboard('{Enter}');
    await user.type(within(second).getByRole('textbox', { name: "Vendor's model id" }), 'b-large');
    expect(last()).toEqual([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }, { vendor: 'fake-b', vendor_model: 'b-large' }] }]);
    // Removing it leaves the first; the last vendor of a tier cannot be removed.
    const vendors = group('Vendors of tier 0');
    await user.click(own(vendors, 'Remove row 2'));
    expect(last()).toEqual([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }]);
    expect(own(vendors, 'Remove row 1').disabled).toBe(true);
  });

  it('reorders tiers and vendors by Up and Down, by mouse and by keyboard, and writes them in the new order', async () => {
    const { user, last } = draw(TWO);
    await user.click(own(tiers(), 'Move row 2 up'));
    expect(last().map((t) => t.vendors.map((v) => v.vendor_model))).toEqual([['b-large'], ['a-large', 'b-large']]);
    expect((within(entry(0, 1)).getByRole('textbox', { name: "Vendor's model id" }) as HTMLInputElement).value).toBe('b-large');
    expect(select(entry(0, 1), 'Lane').value).toBe('flex');
    // The focus stays on the moved tier's own buttons: row 1 cannot go up, so it is on its Down.
    const down = own(tiers(), 'Move row 1 down');
    expect(document.activeElement).toBe(down);
    await user.keyboard('{Enter}');
    expect(last().map((t) => t.vendors.length)).toEqual([2, 1]);
    // Space on a vendor's Up moves it inside its tier.
    own(group('Vendors of tier 0'), 'Move row 2 up').focus();
    await user.keyboard(' ');
    expect(last()[0].vendors.map((v) => v.vendor)).toEqual(['fake-b', 'fake-a']);
    expect(last()[0].vendors[1]).toEqual({ vendor: 'fake-a', vendor_model: 'a-large', weight: 3 });
  });

  it('writes no lane for Live and the lane for Flex and Batch', async () => {
    const { user, last } = draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }]);
    const lane = select(entry(0, 1), 'Lane');
    expect(lane.value).toBe('sync');
    expect(optionsOf(lane)).toEqual(['Live', 'Flex', 'Batch']);
    await user.selectOptions(lane, 'flex');
    expect(last()[0].vendors[0]).toEqual({ vendor: 'fake-a', vendor_model: 'a-large', lane: 'flex' });
    await user.selectOptions(lane, 'sync');
    expect(last()[0].vendors[0]).toEqual({ vendor: 'fake-a', vendor_model: 'a-large' });
  });

  it("shows each vendor's share of the tier: weight 3 and an empty weight are 75% and 25%", async () => {
    const { user, last } = draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', weight: 3 }, { vendor: 'fake-b', vendor_model: 'b-large' }] }]);
    const share = (n: number) => entry(0, n).querySelector('.numf-u')!.textContent;
    expect(spin(entry(0, 1), 'Weight').value).toBe('3');
    expect(spin(entry(0, 2), 'Weight').value).toBe('');
    expect(share(1)).toBe('75% of the calls');
    expect(share(2)).toBe('25% of the calls');
    await user.type(spin(entry(0, 2), 'Weight'), '1');
    expect(last()[0].vendors[1].weight).toBe(1);
    await user.clear(spin(entry(0, 1), 'Weight'));
    expect(last()[0].vendors[0]).toEqual({ vendor: 'fake-a', vendor_model: 'a-large' });
    expect(share(1)).toBe('50% of the calls');
  });

  it('counts a weight below 0 as 1 in the shares while it marks it, so no share reads below 0 or past 100%', async () => {
    const { user, last } = draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', weight: 3 }, { vendor: 'fake-b', vendor_model: 'b-large' }] }]);
    const share = (n: number) => entry(0, n).querySelector('.numf-u')!.textContent;
    await user.type(spin(entry(0, 2), 'Weight'), '-1');
    expect(last()[0].vendors[1].weight).toBe(-1);
    expect(spin(entry(0, 2), 'Weight').getAttribute('aria-invalid')).toBe('true');
    expect(share(1)).toBe('75% of the calls');
    expect(share(2)).toBe('25% of the calls');
  });

  it('removes an all-empty limits block and stores the timeout in milliseconds', async () => {
    const { user, last } = draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', limits: { concurrency: 10, rpm: 600 } }] }]);
    const row = entry(0, 1);
    expect(spin(row, 'At once').value).toBe('10');
    await user.type(spin(row, 'Tokens a minute'), '90000');
    expect(last()[0].vendors[0].limits).toEqual({ concurrency: 10, rpm: 600, tpm: 90000 });
    for (const name of ['At once', 'Requests a minute', 'Tokens a minute']) await user.clear(spin(row, name));
    expect(last()[0].vendors[0]).toEqual({ vendor: 'fake-a', vendor_model: 'a-large' });
    await user.type(spin(row, 'Timeout per attempt'), '30');
    expect(last()[0].vendors[0]).toEqual({ vendor: 'fake-a', vendor_model: 'a-large', timeout_ms: 30000 });
    await user.clear(spin(row, 'Timeout per attempt'));
    expect(last()[0].vendors[0]).toEqual({ vendor: 'fake-a', vendor_model: 'a-large' });
  });

  it('shows a stored timeout in seconds and marks one over an hour', async () => {
    draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', timeout_ms: 1500 }, { vendor: 'fake-b', vendor_model: 'b', timeout_ms: 4_000_000 }] }]);
    expect(spin(entry(0, 1), 'Timeout per attempt').value).toBe('1.5');
    expect(spin(entry(0, 2), 'Timeout per attempt').getAttribute('aria-invalid')).toBe('true');
  });

  it('sets what happens on a kind of failure, offers each kind once, and removes the rules with the last one', async () => {
    const { user, last } = draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }]);
    const row = entry(0, 1);
    const more = within(row).getByRole('button', { name: 'More' });
    expect(more.getAttribute('aria-expanded')).toBe('false');
    await user.click(more);
    expect(within(row).getByText('By default: refused, bad request and canceled stop; every other failure tries the next vendor.')).toBeTruthy();
    const rules = group('When an attempt fails', row);
    await user.click(within(rules).getByRole('button', { name: 'Add a rule' }));
    const kind1 = select(rules, 'Failure 1');
    expect(optionsOf(kind1)).toContain('Too many requests');
    expect(optionsOf(kind1)).toContain('Does not meet the privacy need');
    await user.selectOptions(kind1, 'rate_limit');
    await user.selectOptions(select(rules, 'Then 1'), 'retry');
    expect(optionsOf(select(rules, 'Then 1'))).toEqual(['Retry the same vendor', 'Try the next vendor in the tier', 'Go to the next tier', 'Stop and return the error']);
    expect(last()[0].vendors[0]).toEqual({ vendor: 'fake-a', vendor_model: 'a-large', on: { rate_limit: 'retry' } });
    await user.click(within(rules).getByRole('button', { name: 'Add a rule' }));
    // A kind already used is not offered on another rule.
    expect(optionsOf(select(rules, 'Failure 2'))).not.toContain('Too many requests');
    expect(optionsOf(select(rules, 'Failure 1'))).not.toContain(select(rules, 'Failure 2').selectedOptions[0].textContent);
    await user.selectOptions(select(rules, 'Failure 2'), 'timeout');
    await user.selectOptions(select(rules, 'Then 2'), 'next_tier');
    expect(last()[0].vendors[0].on).toEqual({ rate_limit: 'retry', timeout: 'next_tier' });
    await user.click(within(rules).getByRole('button', { name: 'Remove row 1' }));
    await user.click(within(rules).getByRole('button', { name: 'Remove row 1' }));
    expect(last()[0].vendors[0]).toEqual({ vendor: 'fake-a', vendor_model: 'a-large' });
  });

  it('opens More for a vendor with a service tier or rules, and keeps it as it is', async () => {
    const { user, last } = draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', service_tier: 'priority', on: { auth: 'stop' } }] }]);
    const row = entry(0, 1);
    expect(within(row).getByRole('button', { name: 'More' }).getAttribute('aria-expanded')).toBe('true');
    expect((within(row).getByRole('textbox', { name: 'Service tier' }) as HTMLInputElement).value).toBe('priority');
    expect(select(row, 'Failure 1').value).toBe('auth');
    await user.clear(within(row).getByRole('textbox', { name: 'Service tier' }));
    expect(last()[0].vendors[0]).toEqual({ vendor: 'fake-a', vendor_model: 'a-large', on: { auth: 'stop' } });
  });

  it('shares a tier per lane: a Live entry takes every live call beside a Batch entry, as the model page says', async () => {
    const { user } = draw([{
      vendors: [
        { vendor: 'fake-a', vendor_model: 'a-large' }, { vendor: 'fake-b', vendor_model: 'b-large', lane: 'batch' },
        { vendor: 'fake-c', vendor_model: 'c-large', weight: 3 },
      ],
    }]);
    const share = (n: number) => entry(0, n).querySelector('.numf-u')!.textContent;
    expect(share(1)).toBe('25% of the calls');
    expect(share(2)).toBe('100% of the Batch calls');
    expect(share(3)).toBe('75% of the calls');
    await user.selectOptions(select(entry(0, 3), 'Lane'), 'flex');
    expect(share(1)).toBe('100% of the calls');
    expect(share(3)).toBe('100% of the Flex calls');
  });

  it('changes the lane of an entry and writes the rest of the entry as it was: limits, price and a key the form does not know', async () => {
    const stored = {
      vendor: 'fake-a', vendor_model: 'a-large', weight: 2, limits: { concurrency: 4, tpm: 9000 }, price: { input: 1, output: 2 },
      timeout_ms: 5000, on: { rate_limit: 'retry' as const }, x_future: { kept: true },
    };
    const { user, last } = draw([{ vendors: [stored as Tier['vendors'][number]] }]);
    await user.selectOptions(select(entry(0, 1), 'Lane'), 'batch');
    expect(last()).toEqual([{ vendors: [{ ...stored, lane: 'batch' }] }]);
    await user.selectOptions(select(entry(0, 1), 'Lane'), 'sync');
    expect(last()).toEqual([{ vendors: [stored] }]);
  });

  it("asks, when an entry's vendor changes, whether to keep the old vendor's privacy claim and price, and removes the claim until then", async () => {
    const own = { vendor: 'fake-a', vendor_model: 'm', price: { input: 1 }, privacy: { zdr: 'account' as const, evidence: 'fake-a contract 4.2' }, dialect: { thinking: 'reasoning' } };
    const { user, last } = draw([{ vendors: [own] }]);
    const row = entry(0, 1);
    expect(within(row).queryByRole('group', { name: 'Privacy claim set for fake-a' })).toBeNull();
    await user.clear(within(row).getByRole('combobox', { name: 'Vendor' }));
    await user.type(within(row).getByRole('combobox', { name: 'Vendor' }), 'fake-b');
    await user.keyboard('{Enter}');
    // The claim is fake-a's: it is off the entry at once. The price stays until the person says.
    expect(last()[0].vendors[0]).toEqual({ vendor: 'fake-b', vendor_model: 'm', price: { input: 1 }, dialect: { thinking: 'reasoning' } });
    const claim = within(row).getByRole('group', { name: 'Privacy claim set for fake-a' });
    const price = within(row).getByRole('group', { name: 'Price set for fake-a' });
    expect(within(claim).getAllByRole('button').map((b) => b.textContent)).toEqual(["Remove it (use fake-b's own)", 'Keep it']);
    expect(within(price).getAllByRole('button').map((b) => b.textContent)).toEqual(["Remove it (use the model's price)", 'Keep it']);
    expect(within(claim).getAllByRole('button').some((b) => b.getAttribute('aria-pressed') === 'true')).toBe(false);
    await user.click(within(claim).getByRole('button', { name: 'Keep it' }));
    expect(last()[0].vendors[0].privacy).toEqual(own.privacy);
    await user.click(within(price).getByRole('button', { name: "Remove it (use the model's price)" }));
    expect(last()[0].vendors[0]).toEqual({ vendor: 'fake-b', vendor_model: 'm', privacy: own.privacy, dialect: { thinking: 'reasoning' } });
    // Back to fake-a: the entry is as it was, with no question.
    await user.clear(within(row).getByRole('combobox', { name: 'Vendor' }));
    await user.type(within(row).getByRole('combobox', { name: 'Vendor' }), 'fake-a');
    await user.keyboard('{Enter}');
    expect(last()[0].vendors[0]).toEqual(own);
    expect(within(row).queryByRole('group', { name: 'Price set for fake-a' })).toBeNull();
  });

  it('warns on a Batch entry whose vendor takes no batch jobs', async () => {
    const { user } = draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a', lane: 'batch' }, { vendor: 'fake-b', vendor_model: 'b', lane: 'batch' }] }]);
    const warning = await within(entry(0, 1)).findByText(/Vendor fake-a takes no batch jobs, so batch jobs skip this entry\./);
    // The warning is the kit's amber note with its icon, not a box of the editor's own.
    expect(warning.closest('p')?.className).toBe('note warn');
    expect(warning.closest('p')?.querySelector('svg')).not.toBeNull();
    expect(within(entry(0, 2)).queryByText(/takes no batch jobs/)).toBeNull();
    await user.selectOptions(select(entry(0, 1), 'Lane'), 'flex');
    expect(within(entry(0, 1)).queryByText(/takes no batch jobs/)).toBeNull();
  });

  it("offers only the vendors whose adapter serves the model's types", async () => {
    const { user } = draw([{ vendors: [{ vendor: '', vendor_model: '' }] }], ['embedding']);
    const picker = within(entry(0, 1)).getByRole('combobox', { name: 'Vendor' });
    await waitFor(async () => {
      await user.click(picker);
      expect(within(screen.getByRole('listbox')).getAllByRole('option').map((o) => o.textContent))
        .toEqual([expect.stringMatching(/^fake-a/), expect.stringMatching(/^fake-b/)]);
    });
  });

  it('titles the tiers from 0, as the ledger and the call filter count them', () => {
    expect([0, 1, 2].map(tierTitle)).toEqual(['Tier 0 · First choice', 'Tier 1 · If the first tier fails', 'Tier 2 · If the second tier fails']);
  });

  it('opens More on an entry that sets only its own cache rules, and writes the fields its mode does not read as stored', async () => {
    const rules = { mode: 'none' as const, ttl_seconds: 600, max_breakpoints: 2, affinity: 'prompt_cache_key' };
    const start: Tier[] = [{ vendors: [{ vendor: 'fake-c', vendor_model: 'c-large', prompt_cache_rules: rules }] }];
    const { user, last } = draw(start);
    expect(within(entry(0, 1)).getByRole('button', { name: 'More' }).getAttribute('aria-expanded')).toBe('true');
    expect(within(entry(0, 1)).getByRole('switch', { name: 'Own prompt cache rules' }).getAttribute('aria-checked')).toBe('true');
    expect(within(entry(0, 1)).queryByRole('spinbutton', { name: 'Lifetime' })).toBeNull();
    await user.type(spin(entry(0, 1), 'Weight'), '2');
    expect(last()).toEqual([{ vendors: [{ ...start[0].vendors[0], weight: 2 }] }]);
  });

  it("keeps an entry's keys it does not draw, names them, and writes them back with a change", async () => {
    const kept = {
      vendor: 'fake-a', vendor_model: 'a-large', price: { input: 2 }, capabilities: { tools: true }, privacy: { regions: ['eu-west-1'] },
      body: { provider: { order: ['fake-a'] } },
    };
    const { user, last } = draw([{ vendors: [kept] }]);
    expect(within(entry(0, 1)).getByText('Also set on this entry, kept as they are: body fields.')).toBeTruthy();
    // Its own price, capabilities and claim are drawn, so they are not named there.
    for (const name of ['Own price', 'Own capabilities', 'Own privacy claim']) {
      expect(within(entry(0, 1)).getByRole('switch', { name }).getAttribute('aria-checked'), name).toBe('true');
    }
    await user.type(spin(entry(0, 1), 'Weight'), '2');
    expect(last()).toEqual([{ vendors: [{ ...kept, weight: 2 }] }]);
  });

  it('turns a tier into a pool with empty settings, and back, writing nothing else', async () => {
    const { user, last } = draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }]);
    const tier = group(tierTitle(0));
    const pool = within(tier).getByRole('switch', { name: 'Share load as a pool' });
    expect(pool.getAttribute('aria-checked')).toBe('false');
    expect(within(tier).queryByRole('spinbutton', { name: 'Start limit' })).toBeNull();
    await user.click(pool);
    expect(last()).toEqual([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }], pool: {} }]);
    await user.type(spin(tier, 'Wait for a free vendor'), '2.5');
    expect(last()[0].pool).toEqual({ queue_ms: 2500 });
    await user.click(pool);
    expect(last()).toEqual([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }]);
  });

  it("writes a pool's limits as whole calls and empties a setting by removing its key", async () => {
    const { user, last } = draw([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }], pool: { initial: 4, queue_ms: 500 } }]);
    const tier = group(tierTitle(0));
    expect(within(tier).getByRole('switch', { name: 'Share load as a pool' }).getAttribute('aria-checked')).toBe('true');
    expect(spin(tier, 'Wait for a free vendor').value).toBe('0.5');
    await user.type(spin(tier, 'Lowest limit'), '2');
    expect(last()[0].pool).toEqual({ initial: 4, min: 2, queue_ms: 500 });
    await user.clear(spin(tier, 'Start limit'));
    await user.clear(spin(tier, 'Wait for a free vendor'));
    expect(last()[0]).toEqual({ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }], pool: { min: 2 } });
    // Adding a vendor keeps the pool as it is.
    await user.click(screen.getByRole('button', { name: 'Add vendor' }));
    await user.type(within(entry(0, 2)).getByRole('textbox', { name: "Vendor's model id" }), 'b');
    expect(last()[0].pool).toEqual({ min: 2 });
    expect(last()[0].vendors).toHaveLength(2);
  });

  it('says an entry names a vendor that does not exist, once the vendor list is read', async () => {
    const { user } = draw([{ vendors: [{ vendor: 'fake-z', vendor_model: 'z-large' }] }]);
    await user.click(within(entry(0, 1)).getByRole('button', { name: 'More' }));
    expect(await within(entry(0, 1)).findByText('There is no vendor fake-z: pick a vendor that exists, and the claim starts as a copy of its own.')).toBeTruthy();
  });
});

// ---- The drawer, through the app.

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});
type Objects = Record<string, ReturnType<typeof obj>[]>;

// FULL sets every key a route entry can be written with. A save that changes something else must send it back
// byte for byte: these are the fields this editor does not draw, and calls run on them.
const FULL = {
  vendor: 'fake-a', vendor_model: 'a-large', weight: 3, limits: { concurrency: 10, rpm: 600, tpm: 90000 },
  on: { rate_limit: 'retry', timeout: 'next_tier' }, service_tier: 'priority', lane: 'sync',
  price: { input: 2, output: 10 }, speed: 'fast', capabilities: { thinking_levels: ['low', 'high'], tools: true },
  no_temperature: true, max_tokens: 4096, reasoning: 'low', max_input_tokens: 120000, rate_limit: 'per-tenant-entry',
  timeout_ms: 30000, first_token_ms: 3000, first_answer_ms: 6000, idle_ms: 10000, retry_ms: 20000,
  prompt_cache_rules: { mode: 'auto', min_tokens: 1024 }, dialect: { thinking: 'reasoning_effort' }, via: 'chat',
  body: { provider: { order: ['fake-a'] } },
  privacy: { zdr: 'account', evidence: 'fake-a contract 4.2', regions: ['eu-west-1'] },
};
const B_LARGE = { vendor: 'fake-b', vendor_model: 'b-large', x_future: { kept: true } };
const TIER1 = {
  vendors: [{ vendor: 'fake-c', vendor_model: 'c-large' }, { vendor: 'fake-b', vendor_model: 'b-large-flex', lane: 'flex' }],
  pool: { initial: 6, min: 2, queue_ms: 1500 },
};
const MODEL = {
  catalog: 'acme/swift-3', types: ['chat'], aliases: ['large-latest'], reserve_ms: 2000,
  capabilities: { thinking_levels: ['low', 'medium', 'high'], thinking_budgets: { low: 1024 } }, price: { input: 3, output: 15 },
  x_note: 'kept as it is',
};
const STORED = { family: 'large', ...MODEL, route: [{ vendors: [FULL, B_LARGE] }, TIER1] };
// BARE is the model as a family's current model, stored without a family key of its own.
const BARE = { ...MODEL, route: STORED.route };
// heavier is a spec with B_LARGE's weight set to 2: the one change the drawer tests make.
const heavier = <T extends { route: unknown[] }>(spec: T) => ({ ...spec, route: [{ vendors: [FULL, { ...B_LARGE, weight: 2 }] }, TIER1] });

const vendorObj = (name: string, spec: Record<string, unknown> = {}) =>
  obj('vendor', name, { adapter: 'openai', base_url: `https://${name}.example.com/v1`, ...spec });

const seed = (model: unknown = STORED): Objects => ({
  model: [obj('model', 'large-1', model, 4)],
  vendor: [vendorObj('fake-a'), vendorObj('fake-b', { batch: {} }), vendorObj('fake-c', { adapter: 'anthropic' })],
  family: [obj('family', 'large', { catalog_family: 'acme/swift', current: 'large-1' })],
  operation: [
    obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { model: 'large-1' } }),
    obj('operation', 'agents.plan', { group: 'agents', type: 'chat', settings: { model: 'large' } }),
  ],
  group: [], override: [], settings: [], rate_limit: [obj('rate_limit', 'per-tenant-entry', { mode: 'enforce', rpm: 60, at: 'entry' })],
});

// appRoutes answers the object lists, one object, and writes, which it records and stores unless they are a dry run.
function appRoutes(writes: ApiRequest[], objects: Objects): FixtureRoute[] {
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: objects[m![1]] ?? [] }) },
    {
      method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
      reply: (_req, m) => {
        const o = objects[m![1]]?.find((x) => x.name === decodeURIComponent(m![2]));
        return o ? { body: o } : { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };
      },
    },
    {
      method: 'PUT', path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
      reply: (req, m) => {
        writes.push(req);
        const [kind, name] = [m![1], decodeURIComponent(m![2])];
        const body = JSON.parse(req.body!) as { spec: unknown; expected_version: number };
        const current = objects[kind]?.find((o) => o.name === name);
        if (body.expected_version !== (current?.version ?? 0)) return { status: 409, body: { error: { code: 'conflict', message: 'the object changed' } } };
        const saved = obj(kind, name, body.spec, (current?.version ?? 0) + 1);
        const dry = req.query.get('dry_run') === 'true';
        if (!dry) objects[kind] = [...(objects[kind] ?? []).filter((o) => o.name !== name), saved];
        return {
          body: {
            object: saved,
            change: {
              id: dry ? 0 : 99, project: 'demo', kind, name, version: saved.version, before: current?.spec ?? null, after: body.spec,
              reason: req.headers['X-Bobr-Reason'], actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
    { method: 'GET', path: '/admin/v1/adapters', reply: () => ({ body: ADAPTERS }) },
  ];
}

const reader: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
};
const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: ModelSpec; expected_version: number };
const button = (in_: HTMLElement, name: string) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const alertOf = (drawer: HTMLElement) => within(drawer.querySelector('.oe-foot') as HTMLElement).getByRole('alert');
// plain is a line of describeChange as ChangeLine draws it: a name in backticks is drawn in mono, without them.
const plain = (s: string) => s.replaceAll('`', '');
const reviewLines = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent);

async function setNumber(user: UserEvent, input: HTMLElement, text: string) {
  await user.clear(input);
  await user.type(input, text);
}
async function openRoute(user: UserEvent, opener = 'Edit route'): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: opener }));
  return screen.findByRole('dialog', { name: 'Route of large-1' });
}
// review runs the dry run and waits for its answer, the review's Save button, as ObjectEditor's own tests do.
// "Checking with a dry run" in the footer is not the answer.
async function review(user: UserEvent, drawer: HTMLElement) {
  await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
  await within(drawer).findByRole('button', { name: 'Save model' });
  expect(within(drawer).getByText(/bobr checked this with a dry run/)).toBeTruthy();
}
async function save(user: UserEvent, drawer: HTMLElement) {
  await user.click(button(drawer, 'Save model'));
}

describe('route editor drawer', () => {
  it('writes back every key it does not draw, every pool and the model\'s own fields exactly as stored, with no note', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: appRoutes(writes, seed()), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    expectFormFirst(drawer);
    // No JSON on screen: the one text box is the own privacy claim's evidence, and its request body field is not drawn.
    expect(drawer.querySelector('[data-code-field]')).toBeNull();
    expect([...drawer.querySelectorAll('textarea')]).toEqual([within(entry(0, 1, drawer)).getByRole('textbox', { name: 'Evidence' })]);
    expect(within(entry(0, 1, drawer)).getByText('Also set on this entry, kept as they are: body fields.')).toBeTruthy();
    await user.type(spin(entry(0, 2, drawer), 'Weight'), '2');
    await review(user, drawer);
    const after = heavier(STORED);
    expect(bodyOf(puts(writes)[0]).spec).toEqual(after);
    expect(reviewLines(drawer)).toEqual(asReview(describeChange('model', STORED, after)).map(plain));
    await save(user, drawer);
    await waitFor(() => expect(puts(writes)).toHaveLength(2));
    const real = puts(writes)[1];
    expect(real.query.get('dry_run')).toBeNull();
    expect(bodyOf(real)).toEqual({ spec: after, expected_version: 4 });
    expect(real.headers['X-Bobr-Reason']).toBeUndefined();
    // Saved: the drawer closes.
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Route of large-1' })).toBeNull());
  });

  it('never sends credential or send, even when the model it opens holds them', async () => {
    const writes: ApiRequest[] = [];
    const resolved = { ...STORED, route: [{ vendors: [{ ...FULL, credential: 'tenant-7-key', send: { headers: { 'X-Zdr': 'on' } } }, B_LARGE] }, TIER1] };
    const { user } = renderWithApp({ routes: appRoutes(writes, seed(resolved)), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    await user.type(spin(entry(0, 2, drawer), 'Weight'), '2');
    await review(user, drawer);
    await save(user, drawer);
    await waitFor(() => expect(puts(writes)).toHaveLength(2));
    for (const w of puts(writes)) {
      expect(w.body).not.toMatch(/"credential"|"send"/);
      expect(bodyOf(w).spec).toEqual(heavier(STORED));
    }
  });

  it('takes credential and send off a spec without changing it, and leaves a spec without them as the same object', () => {
    const spec = STORED as unknown as ModelSpec;
    expect(withoutServerFields(spec)).toBe(spec);
    const held = { ...STORED, route: [{ vendors: [{ ...FULL, credential: 'k', send: { body: { zdr: true } } }] }] } as unknown as ModelSpec;
    expect(withoutServerFields(held)).toEqual({ ...STORED, route: [{ vendors: [FULL] }] });
    expect(held.route[0].vendors[0].credential).toBe('k');
  });

  it('moves a tier whole: every key of every entry and its pool go with it', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: appRoutes(writes, seed()), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    await user.click(own(within(drawer).getByRole('group', { name: 'Tiers' }), 'Move row 2 up'));
    await review(user, drawer);
    expect(bodyOf(puts(writes)[0]).spec).toEqual({ ...STORED, route: [TIER1, STORED.route[0]] });
  });

  it("edits a tier's pool in seconds and refuses a lowest limit above the start and a wait over 600 seconds", async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: appRoutes(writes, seed()), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    const t1 = within(drawer).getByRole('group', { name: tierTitle(1) });
    const pool = within(t1).getByRole('switch', { name: 'Share load as a pool' });
    expect(pool.getAttribute('aria-checked')).toBe('true');
    expect(spin(t1, 'Start limit').value).toBe('6');
    expect(spin(t1, 'Wait for a free vendor').value).toBe('1.5');
    await setNumber(user, spin(t1, 'Lowest limit'), '7');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe('Tier 1: the lowest limit cannot be above the start limit.');
    expect(puts(writes)).toHaveLength(0);
    await setNumber(user, spin(t1, 'Lowest limit'), '2');
    await setNumber(user, spin(t1, 'Wait for a free vendor'), '601');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe('Tier 1: a call can wait at most 600 seconds.');
    await setNumber(user, spin(t1, 'Wait for a free vendor'), '2.5');
    await review(user, drawer);
    expect(bodyOf(puts(writes)[0]).spec.route[1]).toEqual({ ...TIER1, pool: { initial: 6, min: 2, queue_ms: 2500 } });
    // Back to the form, and the pool off: the key leaves the tier.
    await user.click(within(drawer).getByRole('button', { name: 'Back' }));
    await user.click(pool);
    await review(user, drawer);
    expect(bodyOf(puts(writes).at(-1)!).spec.route[1]).toEqual({ vendors: TIER1.vendors });
  });

  it('checks the route, its aliases and the time kept for the last tier before the dry run, in plain words', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: appRoutes(writes, seed()), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    await user.click(within(drawer).getAllByRole('button', { name: 'Add vendor' })[1]);
    const added = entry(1, 3, drawer);
    await user.type(within(added).getByRole('combobox', { name: 'Vendor' }), 'fake-c');
    await user.keyboard('{Enter}');
    await user.type(within(added).getByRole('textbox', { name: "Vendor's model id" }), 'c-large-2');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe(
      'Tier 1, vendor 3: vendor fake-c already serves the Live lane in tier 1, vendor 1, and a route uses a vendor once per lane. ' +
        'Pick another lane here, or another vendor.',
    );
    await user.selectOptions(within(added).getByRole('combobox', { name: 'Lane' }), 'batch');
    await user.type(spin(added, 'Timeout per attempt'), '3601');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe('Tier 1, vendor 3: the timeout per attempt is at most 3,600 seconds.');
    await setNumber(user, spin(added, 'Timeout per attempt'), '60');
    const aliases = within(drawer).getByRole('combobox', { name: 'Aliases' });
    await user.type(aliases, 'Large-Latest{Enter}');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe('Alias "Large-Latest" is listed twice: aliases match in any case.');
    await user.click(button(drawer, 'Remove Large-Latest'));
    await user.type(aliases, 'large@low{Enter}');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe('Alias "large@low" is 1 to 248 characters of printable ASCII, with no space, @ or comma.');
    await user.click(button(drawer, 'Remove large@low'));
    await user.click(own(within(drawer).getByRole('group', { name: 'Tiers' }), 'Remove row 2'));
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe('Keeping time for the last tier needs at least two tiers with Live entries. Add a tier, or clear this.');
    expect(puts(writes)).toHaveLength(0);
    await user.clear(spin(drawer, 'Time kept for the last tier'));
    await review(user, drawer);
    expect(bodyOf(puts(writes)[0]).spec).toEqual({ ...STORED, reserve_ms: undefined, route: [STORED.route[0]] });
    expect('reserve_ms' in bodyOf(puts(writes)[0]).spec).toBe(false);
  });

  it("holds the review after a vendor change until the person says what happens to the old vendor's claim and price", async () => {
    const writes: ApiRequest[] = [];
    const own = { vendor: 'fake-a', vendor_model: 'a-large', price: { input: 2 }, privacy: { zdr: 'account' as const, evidence: 'fake-a contract 4.2' } };
    const { user } = renderWithApp({ routes: appRoutes(writes, seed({ ...MODEL, route: [{ vendors: [own] }], reserve_ms: undefined })), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    const row = entry(0, 1, drawer);
    await user.clear(within(row).getByRole('combobox', { name: 'Vendor' }));
    await user.type(within(row).getByRole('combobox', { name: 'Vendor' }), 'fake-b');
    await user.keyboard('{Enter}');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe(
      "Tier 0, vendor 1: this entry claims zero data retention for fake-a. Keep that claim for fake-b, or remove it to use fake-b's own. " +
        '1 more problem to fix.',
    );
    await user.click(within(within(row).getByRole('group', { name: 'Privacy claim set for fake-a' })).getByRole('button', { name: 'Keep it' }));
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe(
      "Tier 0, vendor 1: this entry has its own price, set for fake-a. Keep it for fake-b, or remove it to use the model's price.",
    );
    expect(puts(writes)).toHaveLength(0);
    await user.click(within(within(row).getByRole('group', { name: 'Price set for fake-a' })).getByRole('button', { name: "Remove it (use the model's price)" }));
    await review(user, drawer);
    expect(bodyOf(puts(writes)[0]).spec.route).toEqual([{ vendors: [{ vendor: 'fake-b', vendor_model: 'a-large', privacy: own.privacy }] }]);
  });

  it('sends the stored model as it is but for the one field edited: an empty pool, a Live lane and empty blocks stay', async () => {
    const writes: ApiRequest[] = [];
    const stored = {
      ...MODEL, aliases: [], route: [
        { vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', lane: 'sync', limits: {}, on: {} }], pool: {} },
        { vendors: [{ vendor: 'fake-c', vendor_model: 'c-large', weight: 0 }] },
      ],
    };
    const { user } = renderWithApp({ routes: appRoutes(writes, seed(stored)), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    expect(within(drawer).getByRole('group', { name: tierTitle(0) }).querySelector('[role="switch"]')!.getAttribute('aria-checked')).toBe('true');
    // An unchanged route has nothing to review, so one field changes: the rest goes back as stored.
    expect((within(drawer).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    await user.type(within(drawer).getByRole('combobox', { name: 'Aliases' }), 'large-latest{Enter}');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await waitFor(() => expect(puts(writes)).toHaveLength(1));
    expect(bodyOf(puts(writes)[0]).spec).toEqual({ ...stored, aliases: ['large-latest'] });
  });

  it('says how to add an alias when its list is opened empty', async () => {
    const { user } = renderWithApp({ routes: appRoutes([], seed()), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    await user.click(within(drawer).getByRole('combobox', { name: 'Aliases' }));
    expect(await screen.findByText('Type a name and press Enter.')).toBeTruthy();
    expect(screen.queryByText('No matches.')).toBeNull();
  });

  it("opens on the stored model an operation's family runs, and saves it with no family key added", async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: appRoutes(writes, seed(BARE)), hash: '#/operations/agents.plan/route' });
    const drawer = await openRoute(user);
    expect(within(drawer).getByText(/Every operation that runs/)).toBeTruthy();
    // An operation's vendor order makes its Route tab draw those vendors one per tier: the drawer says why the
    // model's route it opens can read otherwise.
    expect(within(drawer).getByText(/An operation with its own vendor order calls only those vendors, one tier each in that order, with no pool\./))
      .toBeTruthy();
    await user.type(spin(entry(0, 2, drawer), 'Weight'), '2');
    await review(user, drawer);
    expect(bodyOf(puts(writes)[0]).spec).toEqual(heavier(BARE));
    expect('family' in bodyOf(puts(writes)[0]).spec).toBe(false);
  });

  it("draws a full entry's waits, retry time and call options as stored, and writes one change back with every other key", async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: appRoutes(writes, seed()), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    const full = entry(0, 1, drawer);
    expect(within(full).getByRole('button', { name: 'More' }).getAttribute('aria-expanded')).toBe('true');
    expect(['First token wait', 'First answer wait', 'Idle wait', 'Retry time'].map((n) => spin(full, n).value)).toEqual(['3', '6', '10', '20']);
    expect(['Max output tokens', 'Max input tokens'].map((n) => spin(group('Call options', full), n).value)).toEqual(['4096', '120000']);
    expect((within(full).getByRole('combobox', { name: 'Thinking level' }) as HTMLSelectElement).value).toBe('low');
    expect((within(full).getByRole('combobox', { name: 'Temperature' }) as HTMLSelectElement).value).toBe('never');
    expect(within(full).getByRole('switch', { name: 'Fast mode' }).getAttribute('aria-checked')).toBe('true');
    expect(within(full).getByRole('switch', { name: 'Serve through chat' }).getAttribute('aria-checked')).toBe('true');
    await waitFor(() => expect((within(full).getByRole('combobox', { name: 'Rate limit' }) as HTMLInputElement).value).toBe('per-tenant-entry'));
    for (const name of ['Own price', 'Own capabilities', 'Own privacy claim', 'Own prompt cache rules']) {
      expect(within(full).getByRole('switch', { name }).getAttribute('aria-checked'), name).toBe('true');
    }
    expect((within(full).getByRole('combobox', { name: 'Thinking field' }) as HTMLSelectElement).value).toBe('reasoning_effort');
    expect(within(full).getByText('Also set on this entry, kept as they are: body fields.')).toBeTruthy();
    await setNumber(user, spin(full, 'First answer wait'), '7');
    await review(user, drawer);
    expect(bodyOf(puts(writes)[0]).spec).toEqual({ ...STORED, route: [{ vendors: [{ ...FULL, first_answer_ms: 7000 }, B_LARGE] }, TIER1] });
  });

  it('lets a stored retry time below the bound through while it is unchanged, and refuses a new one', async () => {
    const writes: ApiRequest[] = [];
    const odd = { ...FULL, retry_ms: 3000 };
    const { user } = renderWithApp({ routes: appRoutes(writes, seed({ ...STORED, route: [{ vendors: [odd, B_LARGE] }, TIER1] })), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    await user.type(spin(entry(0, 2, drawer), 'Weight'), '2');
    await review(user, drawer);
    expect(bodyOf(puts(writes)[0]).spec.route[0].vendors[0]).toEqual(odd);
    await user.click(within(drawer).getByRole('button', { name: 'Back' }));
    await setNumber(user, spin(entry(0, 1, drawer), 'Retry time'), '4');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe('Tier 0, vendor 1: the retry time is more than 5 seconds, or empty: no retry starts with 5 seconds or less of it left.');
    expect(puts(writes)).toHaveLength(1);
  });

  it('lets a stored pair of waits out of order through while it is unchanged, and refuses a changed one', async () => {
    const writes: ApiRequest[] = [];
    const odd = { ...FULL, first_token_ms: 8000 };
    const { user } = renderWithApp({ routes: appRoutes(writes, seed({ ...STORED, route: [{ vendors: [odd, B_LARGE] }, TIER1] })), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    await user.type(spin(entry(0, 2, drawer), 'Weight'), '2');
    await review(user, drawer);
    expect(bodyOf(puts(writes)[0]).spec.route[0].vendors[0]).toEqual(odd);
    await user.click(within(drawer).getByRole('button', { name: 'Back' }));
    await setNumber(user, spin(entry(0, 1, drawer), 'First token wait'), '7');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe(
      'Tier 0, vendor 1: the first token wait must be shorter than the first answer wait: the first answer wait would end the wait first.',
    );
    expect(puts(writes)).toHaveLength(1);
  });

  it('opens More for an entry that sets only a call option, and leaves an entry with nothing under it closed and as stored', async () => {
    const writes: ApiRequest[] = [];
    const waits = { ...B_LARGE, idle_ms: 9000 };
    const stored = { ...STORED, route: [{ vendors: [FULL, waits] }, TIER1] };
    const { user } = renderWithApp({ routes: appRoutes(writes, seed(stored)), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    expect(within(entry(0, 2, drawer)).getByRole('button', { name: 'More' }).getAttribute('aria-expanded')).toBe('true');
    expect(spin(entry(0, 2, drawer), 'Idle wait').value).toBe('9');
    const bare = entry(1, 1, drawer);
    const more = within(bare).getByRole('button', { name: 'More' });
    expect(more.getAttribute('aria-expanded')).toBe('false');
    // Opening More draws every field over an entry that sets none of them: none of them writes a key.
    await user.click(more);
    expect(within(bare).getByRole('switch', { name: 'Fast mode' }).getAttribute('aria-checked')).toBe('false');
    await user.type(spin(bare, 'Weight'), '2');
    await review(user, drawer);
    expect(bodyOf(puts(writes)[0]).spec).toEqual({ ...stored, route: [stored.route[0], { ...TIER1, vendors: [{ ...TIER1.vendors[0], weight: 2 }, TIER1.vendors[1]] }] });
  });

  it('opens a closed More again on a problem inside it, and marks the field', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: appRoutes(writes, seed()), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    const more = within(entry(0, 1, drawer)).getByRole('button', { name: 'More' });
    await user.click(more);
    expect(more.getAttribute('aria-expanded')).toBe('false');
    // Tier 0 holds FULL, whose rate limit a pool tier cannot take.
    await user.click(within(within(drawer).getByRole('group', { name: tierTitle(0) })).getByRole('switch', { name: 'Share load as a pool' }));
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const message = 'Tier 0, vendor 1: a rate limit does not work on a pool tier: the pool has its own queue and slot accounting. Clear it, or turn the pool off.';
    expect(alertOf(drawer).textContent).toBe(message);
    expect(within(entry(0, 1, drawer)).getByRole('button', { name: 'More' }).getAttribute('aria-expanded')).toBe('true');
    expect(within(entry(0, 1, drawer)).getByText(message)).toBeTruthy();
    expect(puts(writes)).toHaveLength(0);
    // Fixing it inside keeps More open: the fold does not close under the person's hands.
    await user.click(within(entry(0, 1, drawer)).getByRole('button', { name: 'Clear' }));
    expect(within(entry(0, 1, drawer)).getByRole('button', { name: 'More' }).getAttribute('aria-expanded')).toBe('true');
    await review(user, drawer);
    const { rate_limit: _, ...cleared } = FULL;
    expect(bodyOf(puts(writes)[0]).spec.route[0]).toEqual({ vendors: [cleared, B_LARGE], pool: {} });
  });

  it('holds the review on a dialect the adapter does not read and on a problem in an own price, with More folded too', async () => {
    const writes: ApiRequest[] = [];
    const held = { vendor: 'fake-c', vendor_model: 'c-large', dialect: { thinking: 'none' }, price: { input: 2 } };
    const { user } = renderWithApp({ routes: appRoutes(writes, seed({ ...MODEL, reserve_ms: undefined, route: [{ vendors: [held] }] })), hash: '#/models/large-1' });
    const drawer = await openRoute(user);
    const more = () => within(entry(0, 1, drawer)).getByRole('button', { name: 'More' });
    const dialect = 'Tier 0, vendor 1: the anthropic adapter reads no dialect. Set each dialect field to Same as the vendor.';
    expect(more().getAttribute('aria-expanded')).toBe('true');
    expect(await within(entry(0, 1, drawer)).findByText(dialect)).toBeTruthy();
    await user.click(more());
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe(dialect);
    expect(more().getAttribute('aria-expanded')).toBe('true');
    const thinking = select(group('Dialect', entry(0, 1, drawer)), 'Thinking field');
    await user.selectOptions(thinking, thinking.options[0].value);
    expect(within(drawer).queryByText(dialect)).toBeNull();
    // A price below 0 inside the own price: the fold opens on it and marks the field.
    await setNumber(user, spin(group('Own price', entry(0, 1, drawer)), 'Input'), '-1');
    await user.click(more());
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe('Tier 0, vendor 1: A price cannot be below 0.');
    expect(more().getAttribute('aria-expanded')).toBe('true');
    expect(spin(group('Own price', entry(0, 1, drawer)), 'Input').getAttribute('aria-invalid')).toBe('true');
    expect(puts(writes)).toHaveLength(0);
    await setNumber(user, spin(group('Own price', entry(0, 1, drawer)), 'Input'), '3');
    await review(user, drawer);
    expect(bodyOf(puts(writes)[0]).spec.route).toEqual([{ vendors: [{ vendor: 'fake-c', vendor_model: 'c-large', price: { input: 3 } }] }]);
  });

  it('shows a reader neither Edit route nor Edit the route on the model', async () => {
    renderWithApp({ routes: [reader, ...appRoutes([], seed())], hash: '#/models/large-1' });
    expect(await screen.findByText('Used by')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit route' })).toBeNull();
    cleanup();
    renderWithApp({ routes: [reader, ...appRoutes([], seed())], hash: '#/operations/support.reply/route' });
    expect(await screen.findByText(/^Set on/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit route' })).toBeNull();
  });

  it('draws Edit route as the outline button the other cards use, and says on the Route tab which model sets the route', async () => {
    renderWithApp({ routes: appRoutes([], seed()), hash: '#/models/large-1' });
    expect((await screen.findByRole('button', { name: 'Edit route' })).className).toBe('btn out xs');
    cleanup();
    renderWithApp({ routes: appRoutes([], seed()), hash: '#/operations/support.reply/route' });
    expect((await screen.findByRole('button', { name: 'Edit route' })).className).toBe('btn out xs');
    expect(screen.getByRole('heading', { name: 'Route' })).toBeTruthy();
    const set = screen.getByText(/^Set on/);
    expect(set.textContent).toBe('Set on large-1');
    expect(within(set).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    cleanup();
    renderWithApp({ routes: appRoutes([], seed()), hash: '#/operations/agents.plan/route' });
    expect((await screen.findByText(/^Set on/)).textContent).toBe('Set on large-1, the current model of family large');
  });
});

// ---- The drawer's own check, on its own: the rows of the check the drawer tests above do not reach.

describe('routeProblems', () => {
  const v = (more: Record<string, unknown> = {}) => ({ vendor: 'fake-a', vendor_model: 'a-large', ...more });
  const spec = (s: Record<string, unknown>) => ({ types: ['chat'], ...s }) as unknown as ModelSpec;

  it('finds no problem in a valid stored model, so an untouched route goes to the dry run', () => {
    expect(routeProblems(STORED as unknown as ModelSpec)).toBeUndefined();
    expect(routeProblems(BARE as unknown as ModelSpec)).toBeUndefined();
  });

  it('wants a tier, a vendor in each tier, and a vendor and its model id on each entry', () => {
    expect(routeProblems(spec({ route: [] }))).toEqual([{ field: 'route', message: 'The route needs at least one tier. Add one.' }]);
    expect(routeProblems(spec({ route: [{ vendors: [v()] }, { vendors: [] }] }))).toEqual([
      { field: 'route.1.vendors', message: 'Tier 1 needs at least one vendor. Add one, or remove the tier.' },
    ]);
    expect(routeProblems(spec({ route: [{ vendors: [v(), v({ vendor: '', vendor_model: '  ' })] }] }))).toEqual([
      { field: 'route.0.vendors.1.vendor', message: 'Tier 0, vendor 2: the vendor is required. Pick the vendor that serves this model.' },
      {
        field: 'route.0.vendors.1.vendor_model',
        message: "Tier 0, vendor 2: the vendor's model id is required. Enter the id this vendor gives the model.",
      },
    ]);
  });

  it('refuses a number below 0 on an entry, each on its own field', () => {
    expect(routeProblems(spec({ route: [{ vendors: [v({ weight: -1, limits: { rpm: -1 }, timeout_ms: -5 })] }] }))).toEqual([
      { field: 'route.0.vendors.0.weight', message: 'Tier 0, vendor 1: the weight is 0 or more.' },
      { field: 'route.0.vendors.0.limits', message: 'Tier 0, vendor 1: a limit is 0 or more, or empty for no limit.' },
      { field: 'route.0.vendors.0.timeout_ms', message: 'Tier 0, vendor 1: the timeout per attempt is 0 or more, or empty.' },
    ]);
  });

  it('names a tier of one vendor by the tier alone when a vendor is in a lane twice, and lets another lane through', () => {
    const route = [{ vendors: [v()] }, { vendors: [v({ vendor_model: 'a-2' }), v({ vendor_model: 'a-3', lane: 'flex' })] }];
    expect(routeProblems(spec({ route }))).toEqual([{
      field: 'route.1.vendors.0.lane',
      message: 'Tier 1, vendor 1: vendor fake-a already serves the Live lane in tier 0, and a route uses a vendor once per lane. ' +
        'Pick another lane here, or another vendor.',
    }]);
  });

  it('caps the time kept for the last tier at 600 seconds and the aliases at 64', () => {
    const route = [{ vendors: [v()] }, { vendors: [v({ vendor: 'fake-b' })] }];
    expect(routeProblems(spec({ route, reserve_ms: 600_001 }))).toEqual([
      { field: 'reserve_ms', message: 'The time kept for the last tier is at most 600 seconds.' },
    ]);
    expect(routeProblems(spec({ route, reserve_ms: 600_000 }))).toBeUndefined();
    const aliases = Array.from({ length: 65 }, (_, i) => `large-${i}`);
    expect(routeProblems(spec({ route, aliases }))).toEqual([{ field: 'aliases', message: 'A model has at most 64 aliases.' }]);
    expect(routeProblems(spec({ route, aliases: aliases.slice(0, 64) }))).toBeUndefined();
  });

  it('counts only tiers with a Live entry toward keeping time for the last tier', () => {
    const route = [{ vendors: [v()] }, { vendors: [v({ vendor: 'fake-b', lane: 'flex' })] }];
    expect(routeProblems(spec({ route, reserve_ms: 1000 }))).toEqual([{
      field: 'reserve_ms', message: 'Keeping time for the last tier needs at least two tiers with Live entries. Add a tier, or clear this.',
    }]);
  });
});
