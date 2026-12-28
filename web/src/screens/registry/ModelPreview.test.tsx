// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The card a model's tag opens on the registry's lists: what the model is, its price, and its calls, cost and p95 of
// the last 24 hours as measure chips, the range every list of stored things says.
import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import { type ApiRequest, setTransport } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { ModelCard, modelDaySpec } from './ModelPreview';

const obj = (name: string, spec: unknown, former?: string[]): ApiObject => ({
  project: 'demo', kind: 'model', name, version: 1, spec: spec as ApiObject['spec'], updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
  ...(former ? { former_names: former } : {}),
});
// show draws the card of a model in place, its one request answered by route.
function show(route: FixtureRoute, name: string): void {
  setTransport(fixtureTransport([route]));
  render(<ModelCard r={{ models }} name={name} />);
}
// rows is the card's facts, label to value.
const rows = () => Object.fromEntries([...document.querySelectorAll('.hc-row')].map((r) => [r.children[0].textContent, r.children[1].textContent]));
const models = [
  obj('large-1', {
    types: ['chat'], price: { input: 3, output: 15 },
    route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a' }, { vendor: 'fake-b', vendor_model: 'b' }] }, { vendors: [{ vendor: 'fake-c', vendor_model: 'c' }] }],
  }),
  obj('small-1', { types: ['chat', 'embedding'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-small' }] }] }),
  // A route with lanes: a live call runs on fake-a alone. fake-b takes the batch jobs, and the second tier is flex only.
  obj('large-2', {
    types: ['chat'],
    route: [
      { vendors: [{ vendor: 'fake-a', vendor_model: 'a' }, { vendor: 'fake-b', vendor_model: 'b', lane: 'batch' }] },
      { vendors: [{ vendor: 'fake-c', vendor_model: 'c', lane: 'flex' }] },
    ],
  }),
  // Renamed in the last 24 hours: some of its calls are under the name it had.
  obj('large-3', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a' }] }] }, ['large-old']),
];
const day = (calls: ApiRequest[]): FixtureRoute => ({
  method: 'POST', path: '/admin/v1/query',
  reply: (req) => {
    calls.push(req);
    const rows = [
      { keys: ['large-1'], values: [4690, 4100, 862.94] }, { keys: ['large-old'], values: [300, 6200, 40.5] }, { keys: ['large-3'], values: [100, 900, 9.5] },
    ];
    return { body: { columns: [], filters: [], source: 'rollup', approximate: false, rows, totals: { keys: [], values: [5090, 4300, 912.94] } } };
  },
});

describe('the model card of the registry lists', () => {
  it('asks for the last 24 hours by model, from the top of an hour', () => {
    const spec = modelDaySpec(Date.parse('2026-11-24T10:20:00Z'));
    expect(spec).toEqual({ grain: 'calls', measures: ['calls', 'call_latency_p95_ms', 'cost_usd'], by: ['model'], since: '2026-11-23T10:00:00.000Z', limit: 50, order: '-calls' });
  });

  it("says a model's type, vendors, fallback tiers and price, and its last 24 hours as chips: calls, cost and the p95 with the clock", async () => {
    const sent: ApiRequest[] = [];
    show(day(sent), 'large-1');
    const chips = await screen.findByText('4,690 calls');
    expect(chips.className).toBe('chip');
    const line = chips.parentElement!;
    // Three short chips, so the line holds them and none wraps alone: the range they are of is said once, beside
    // the model's name, and in each chip's tooltip.
    expect([...line.querySelectorAll('.chip')].map((c) => c.textContent)).toEqual(['4,690 calls', '$862.94', '4.1\u00a0s p95']);
    expect(document.querySelector('.hc .hc-as')?.textContent).toBe('Last 24 hours');
    expect([...line.querySelectorAll('.chip')].map((c) => c.getAttribute('title'))).toEqual([
      'Calls in the last 24 hours', 'What they cost in the last 24 hours', "The p95 of a call's time in the last 24 hours",
    ]);
    expect(line.querySelectorAll('.chip')[2].querySelector('svg')).toBeTruthy();
    expect(line.querySelector('.chip.fail, .chip.warn')).toBeNull();
    expect(rows()).toEqual({ Type: 'Chat', Vendors: 'fake-a, fake-b', 'Fallback tiers': '1', 'Per 1M tokens': '$3.00 in, $15.00 out' });
    expect(screen.getByRole('link', { name: 'Open model' }).getAttribute('href')).toBe('#/models/large-1');
    const calls = new URLSearchParams(screen.getByRole('link', { name: 'Calls, last 24 hours' }).getAttribute('href')!.split('?')[1]);
    expect(calls.get('model')).toBe('large-1');
    expect(calls.get('since')).toBe((JSON.parse(sent[0].body!) as { since: string }).since);
    expect(document.body.textContent).not.toContain('7 days');
  });

  it('says a model with no call in the 24 hours has none, and leaves the price row out of a model with no price', async () => {
    show(day([]), 'small-1');
    expect((await screen.findByText('No calls')).className).toBe('chip');
    expect(document.querySelector('.hc .hc-as')?.textContent).toBe('Last 24 hours');
    expect(rows()).toEqual({ Types: 'Chat, Embedding', Vendor: 'fake-b' });
    expect(within(document.querySelector('.hc') as HTMLElement).getAllByRole('link').map((a) => a.textContent)).toEqual(['fake-b', 'Open model', 'Calls, last 24 hours']);
  });

  it('names the vendors and counts the fallback tiers of the route a live call runs on, as the row beside it does', async () => {
    show(day([]), 'large-2');
    await screen.findByText('No calls');
    // Not fake-b, which takes batch jobs only, and no fallback tier: the second tier is flex only.
    expect(rows()).toEqual({ Type: 'Chat', Vendor: 'fake-a' });
  });

  it('counts the calls made under a name the model had: the rows of its names are one', async () => {
    show(day([]), 'large-3');
    // 100 calls under its name and 300 under the former one; the p95 is the highest of the two rows.
    const chips = await screen.findByText('400 calls');
    expect([...chips.parentElement!.querySelectorAll('.chip')].map((c) => c.textContent)).toEqual(['400 calls', '$50.00', '6.2\u00a0s p95']);
  });

  it('writes what the calls of the 24 hours cost as a total, in cents under a dollar too', async () => {
    show({
      method: 'POST', path: '/admin/v1/query',
      reply: () => ({ body: { columns: [], filters: [], source: 'rollup', approximate: false, rows: [{ keys: ['large-1'], values: [12, 900, 0.5] }], totals: { keys: [], values: [12, 900, 0.5] } } }),
    }, 'large-1');
    const chips = await screen.findByText('12 calls');
    expect(chips.parentElement!.querySelectorAll('.chip')[1].textContent).toBe('$0.50');
  });

  it('says the last 24 hours could not be read, and keeps the facts and the links', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    show(broken, 'large-1');
    await screen.findByText('Could not be read');
    expect(rows()['Last 24 hours']).toBe('Could not be read');
    // The row says the range: the name's line does not say it a second time.
    expect(document.querySelector('.hc .hc-as')).toBeNull();
    expect(screen.getByRole('link', { name: 'Open model' })).toBeTruthy();
  });
});
