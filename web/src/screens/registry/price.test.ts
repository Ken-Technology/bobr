// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ModelSpec } from '../../api/types';
import {
  billedPrice, billsTokens, included, listPrices, type Price, priced, priceSource, priceText, rateSpan, ratesText, routePrices, sourceText, span,
  unitRates,
} from './price';

// A model priced only on its route vendors: tier 0's two vendors bill one price, the fallback another.
const routeOnly: ModelSpec = {
  types: ['chat'],
  route: [
    { vendors: [
      { vendor: 'fake-a', vendor_model: 'a-mid', price: { input: 0.1113, output: 0.4451, cache_read: 0.0223 } },
      { vendor: 'fake-b', vendor_model: 'b-mid', price: { input: 0.1113, output: 0.4451, cache_read: 0.0223 } },
    ] },
    { vendors: [{ vendor: 'fake-c', vendor_model: 'c-mid', price: { input: 0.2, output: 0.8, cache_write: 0.25 } }] },
  ],
};

describe('priced', () => {
  it('counts a price that bills a token or a unit, as the server does', () => {
    expect(priced({ input: 1 })).toBe(true);
    expect(priced({ cache_read: 0.1 })).toBe(true);
    expect(priced({ audio_output: 4 })).toBe(true);
    expect(priced({ per_unit: 0.006, unit_kind: 'second' })).toBe(true);
    expect(priced({ unit_kind: 'page', unit_rules: [{ when: { quality: 'high' }, per_unit: 0.01 }] })).toBe(true);
  });

  it('does not count a price that bills nothing', () => {
    expect(priced(undefined)).toBe(false);
    expect(priced(null)).toBe(false);
    expect(priced({})).toBe(false);
    expect(priced({ input: 0, output: 0 })).toBe(false);
    expect(priced({ unit_kind: 'second', source_url: 'https://example.com/prices', as_of: '2026-11-01' })).toBe(false);
  });
});

describe('billedPrice', () => {
  const model: ModelSpec = { types: ['chat'], price: { input: 3, output: 15, cache_read: 0.3 }, route: [] };

  it("bills the route vendor's own price whole, never merged with the model's", () => {
    expect(billedPrice(model, { vendor: 'fake-a', vendor_model: 'a', price: { input: 2, output: 10 } })).toEqual({ price: { input: 2, output: 10 }, own: true });
  });

  it("bills the model's price for a vendor with none", () => {
    expect(billedPrice(model, { vendor: 'fake-a', vendor_model: 'a' })).toEqual({ price: model.price, own: false });
  });

  it("lets a vendor's price that bills nothing still replace the model's", () => {
    const b = billedPrice(model, { vendor: 'fake-a', vendor_model: 'a', price: {} });
    expect(b.own).toBe(true);
    expect(priced(b.price)).toBe(false);
  });
});

describe('routePrices', () => {
  it('lists the entries that bill something, in route order, with their tier from 0 as the server counts it', () => {
    expect(routePrices(routeOnly).map((e) => [e.tier, e.vendor, e.price.input])).toEqual([[0, 'fake-a', 0.1113], [0, 'fake-b', 0.1113], [1, 'fake-c', 0.2]]);
  });

  it('reads the sync route only: a flex or batch entry bills only its lane', () => {
    const lanes: ModelSpec = {
      types: ['chat'],
      route: [{ vendors: [
        { vendor: 'fake-a', vendor_model: 'a', price: { input: 1, output: 2 } },
        { vendor: 'fake-a', vendor_model: 'a', lane: 'batch', price: { input: 0.5, output: 1 } },
      ] }],
    };
    expect(routePrices(lanes).map((e) => e.price.input)).toEqual([1]);
  });

  it("skips an entry with no price when the model has none either, and gives the model's to one when it has", () => {
    const partly: ModelSpec = { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a' }] }, { vendors: [{ vendor: 'fake-b', vendor_model: 'b', price: { input: 1 } }] }] };
    expect(routePrices(partly).map((e) => [e.tier, e.vendor])).toEqual([[1, 'fake-b']]);
    expect(routePrices({ ...partly, price: { input: 3 } }).map((e) => [e.vendor, e.price.input])).toEqual([['fake-a', 3], ['fake-b', 1]]);
  });
});

describe('priceSource', () => {
  it("takes the model's own price, and names the sync route's vendors that bill their own", () => {
    const model: ModelSpec = {
      types: ['chat'], price: { input: 3, output: 15 },
      route: [{ vendors: [
        { vendor: 'fake-a', vendor_model: 'a' },
        { vendor: 'fake-b', vendor_model: 'b', price: { input: 2, output: 10 } },
        { vendor: 'fake-c', vendor_model: 'c', lane: 'flex', price: { input: 1, output: 5 } },
      ] }],
    };
    expect(priceSource(model)).toEqual({ from: 'model', price: { input: 3, output: 15 }, overrides: ['fake-b'] });
  });

  it("falls back to the first route entry with a price when the model has none, and says whether the others bill the same", () => {
    expect(priceSource(routeOnly)).toEqual({
      from: 'route', price: { input: 0.1113, output: 0.4451, cache_read: 0.0223 }, vendor: 'fake-a', tier: 0, count: 3, same: false,
    });
    const one: ModelSpec = { ...routeOnly, route: [routeOnly.route![0]] };
    expect(priceSource(one)).toMatchObject({ from: 'route', vendor: 'fake-a', tier: 0, count: 2, same: true });
  });

  it('treats a model price that bills nothing as no price of its own', () => {
    expect(priceSource({ ...routeOnly, price: { unit_kind: 'second' } })).toMatchObject({ from: 'route', vendor: 'fake-a' });
  });

  it('is none only when neither the model nor a sync route entry has a price', () => {
    expect(priceSource({ types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a' }] }] })).toEqual({ from: 'none' });
    expect(priceSource({ types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a', price: {} }] }] })).toEqual({ from: 'none' });
  });
});

describe('sourceText', () => {
  const p = { input: 1 };
  it('says where the price comes from, as the ledger bills a call', () => {
    expect(sourceText({ from: 'model', price: p, overrides: [] })).toBe("The model's own price: every route vendor bills it.");
    expect(sourceText({ from: 'model', price: p, overrides: ['fake-b', 'fake-c'] })).toBe(
      "The model's own price. fake-b and fake-c bill their own prices instead, shown on the Route card.",
    );
    const route = { from: 'route', price: p, vendor: 'fake-a', tier: 0 } as const;
    const lead = 'From fake-a in tier 0. The model has no price of its own, so each call bills at the price of the route vendor that serves it.';
    expect(sourceText({ ...route, count: 1, same: true })).toBe(lead);
    expect(sourceText({ ...route, count: 2, same: true })).toBe(`${lead} Every route vendor with a price bills the same.`);
    expect(sourceText({ ...route, count: 3, same: false })).toBe(`${lead} Other vendors bill other prices, shown on the Route card.`);
    expect(sourceText({ from: 'none' })).toBe('Neither the model nor any route vendor has a price, so its calls are recorded at no cost.');
  });
});

describe('the models list price', () => {
  it("shows the model's own price, else a range over its route's prices", () => {
    // fake-d has no price of its own, so it bills the model's.
    const own = listPrices({ ...routeOnly, price: { input: 3, output: 15 }, route: [...routeOnly.route!, { vendors: [{ vendor: 'fake-d', vendor_model: 'd-mid' }] }] });
    expect(priceText(own.prices)).toBe('$3.00 in, $15.00 out per 1M tokens');
    expect(own.note).toBeUndefined();
    const route = listPrices(routeOnly);
    expect(priceText(route.prices)).toBe('$0.1113 to $0.20 in, $0.4451 to $0.80 out per 1M tokens');
    expect(priceText(route.prices, false)).toBe('$0.1113 to $0.20 in, $0.4451 to $0.80 out');
    expect(route.note).toBe("The model has no price of its own: its route vendors' prices");
  });

  it("shows the route's prices when every route vendor bills its own instead of the model's", () => {
    const vendors = (prices: ({ input: number; output: number } | undefined)[]) =>
      prices.map((price, i) => ({ vendor: `fake-${i}`, vendor_model: `m-${i}`, price }));
    const all: ModelSpec = { types: ['chat'], price: { input: 3, output: 15 }, route: [{ vendors: vendors([{ input: 1, output: 2 }, { input: 1, output: 2 }]) }] };
    expect(priceText(listPrices(all).prices)).toBe('$1.00 in, $2.00 out per 1M tokens');
    expect(listPrices(all).note).toBe("Every route vendor bills its own price, not the model's");
    // One vendor without a price of its own still bills the model's, so the model's is the price to show.
    const some: ModelSpec = { ...all, route: [{ vendors: vendors([{ input: 1, output: 2 }, undefined]) }] };
    expect(listPrices(some)).toEqual({ prices: [{ input: 3, output: 15 }] });
    // A model with a price and no route keeps its own.
    expect(listPrices({ ...all, route: [] })).toEqual({ prices: [{ input: 3, output: 15 }] });
  });

  it("shows tier 0's price when every entry bills the same", () => {
    expect(priceText(listPrices({ ...routeOnly, route: [routeOnly.route![0]] }).prices)).toBe('$0.1113 in, $0.4451 out per 1M tokens');
  });

  it('gives every rate of a price that bills neither input nor output, never No price', () => {
    expect(priceText([{ audio_input: 32, audio_output: 64 }])).toBe('$32.00 audio in, $64.00 audio out per 1M tokens');
    expect(priceText([{ cache_read: 0.1 }], false)).toBe('$0.10 cache read per 1M tokens');
    expect(priceText([{ audio_input: 32, per_unit: 0.01, unit_kind: 'image' }])).toBe('$32.00 audio in per 1M tokens; $0.01 per image');
  });

  it('says No price only when nothing bills', () => {
    const bare = listPrices({ types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a' }] }] });
    expect(bare).toEqual({ prices: [], note: undefined });
    expect(priceText(bare.prices)).toBe('No price');
    expect(priceText([])).toBe('No price');
  });

  it('gives a unit price in its unit, its rules included', () => {
    expect(priceText([{ per_unit: 0.006, unit_kind: 'second' }])).toBe('$0.006 per second');
    expect(priceText([{ per_unit: 0.006, unit_kind: 'second' }, { per_unit: 0.004, unit_kind: 'second' }])).toBe('$0.004 to $0.006 per second');
    expect(priceText([{ unit_kind: 'page', unit_rules: [{ when: { quality: 'high' }, per_unit: 0.01 }] }])).toBe('$0.01 per page');
  });

  it('gives the token rates and the unit price of a price that bills both', () => {
    const both = { input: 1, per_unit: 0.002, unit_kind: 'image' };
    expect(priceText([both])).toBe('$1.00 in per 1M tokens; $0.002 per image');
    expect(priceText([both], false)).toBe('$1.00 in; $0.002 per image');
    expect(priceText([both, { input: 2, output: 4, per_unit: 0.003, unit_kind: 'image' }])).toBe('$1.00 to $2.00 in, $4.00 out per 1M tokens; $0.002 to $0.003 per image');
  });
});

describe('billsTokens', () => {
  it('counts any rate per 1M tokens, audio and image ones included, and no unit price', () => {
    expect(billsTokens({ input: 1 })).toBe(true);
    expect(billsTokens({ audio_output: 4 })).toBe(true);
    expect(billsTokens({ image_input: 2 })).toBe(true);
    expect(billsTokens({ per_unit: 0.04, unit_kind: 'image' })).toBe(false);
    expect(billsTokens({ unit_kind: 'image', unit_rules: [{ when: { size: '1024x1024' }, per_unit: 0.04 }] })).toBe(false);
  });
});

describe('span of unit rates', () => {
  it('gives the per_unit and every unit rule as one price or a range', () => {
    expect(span([{ unit_kind: 'image', unit_rules: [{ when: { size: '1024x1024' }, per_unit: 0.04 }] }], unitRates)).toBe('$0.04');
    const rules = { per_unit: 0.04, unit_kind: 'image', unit_rules: [{ when: { size: '1024x1792' }, per_unit: 0.08 }] };
    expect(span([rules], unitRates)).toBe('$0.04 to $0.08');
    expect(span([{ input: 1 }], unitRates)).toBeUndefined();
  });
});

describe('ratesText', () => {
  it('writes every token rate a price sets, in the units the app uses, then its unit price', () => {
    expect(ratesText({ input: 0.1113, output: 0.4451, cache_read: 0.0223, cache_write: 0.139 })).toBe(
      '$0.1113 in, $0.4451 out, $0.0223 cache read, $0.139 cache write per 1M tokens',
    );
    expect(ratesText({ input: 3, output: 15, cache_write_long: 6, reasoning: 20 })).toBe('$3.00 in, $15.00 out, $6.00 cache write 1 hour, $20.00 reasoning per 1M tokens');
    expect(ratesText({ per_unit: 0.006, unit_kind: 'second' })).toBe('$0.006 per second');
    expect(ratesText({ input: 1, per_unit: 0.002, unit_kind: 'image' })).toBe('$1.00 in per 1M tokens; $0.002 per image');
  });

  it('says No price for a price that bills nothing', () => {
    expect(ratesText(undefined)).toBe('No price');
    expect(ratesText({})).toBe('No price');
  });
});

// An included price: the operator's plan or allowance pays for the calls, so each costs 0 unless the vendor reports a cost.
describe('included', () => {
  const inc: Price = { included: true };
  const model = (spec: Partial<ModelSpec>): ModelSpec => ({ types: ['chat'], ...spec }) as ModelSpec;

  it('counts an included price as a price, and never as a rate', () => {
    expect(included(inc)).toBe(true);
    expect(included({ included: false })).toBe(false);
    expect(included(undefined)).toBe(false);
    expect(priced(inc)).toBe(false);
    expect(ratesText(inc)).toBe('Included');
    expect(ratesText({ included: true, unit_kind: 'page', unit_name: 'pages' })).toBe('Included');
    const own = model({ price: inc, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-1' }] }] });
    expect(priceSource(own)).toEqual({ from: 'model', price: inc, overrides: [] });
    expect(sourceText(priceSource(own))).toBe("The model's own price: the plan pays for these calls, so each costs $0 unless the vendor reports a cost.");
    expect(listPrices(own)).toEqual({ prices: [inc] });
    expect(priceText(listPrices(own).prices)).toBe('Included');
    expect(priceText(listPrices(own).prices, false)).toBe('Included');
  });

  it('says some vendors are included when the route mixes them', () => {
    const mixed = model({ route: [{ vendors: [
      { vendor: 'fake-a', vendor_model: 'a-1', price: inc },
      { vendor: 'fake-b', vendor_model: 'b-1', price: { input: 1, output: 2 } },
    ] }] });
    expect(routePrices(mixed).map((e) => e.vendor)).toEqual(['fake-a', 'fake-b']);
    expect(priceText(listPrices(mixed).prices)).toBe('$1.00 in, $2.00 out per 1M tokens; included at some vendors');
    expect(priceSource(mixed)).toMatchObject({ from: 'route', vendor: 'fake-a', tier: 0, count: 2, same: false });
    expect(sourceText(priceSource(mixed))).toBe(
      'From fake-a in tier 0. The model has no price of its own, so each call bills at the price of the route vendor that serves it. Other vendors bill other prices, shown on the Route card.',
    );
  });

  it('reads a route of only included entries as one price, Included', () => {
    const plan = model({ route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-1', price: inc }, { vendor: 'fake-b', vendor_model: 'b-1', price: inc }] }] });
    expect(priceSource(plan)).toMatchObject({ from: 'route', vendor: 'fake-a', count: 2, same: true });
    expect(priceText(listPrices(plan).prices)).toBe('Included');
  });

  it('gives a unit price then included at some vendors, and keeps the phone line short', () => {
    const units = model({ route: [{ vendors: [
      { vendor: 'fake-a', vendor_model: 'a-1', price: { per_unit: 0.002, unit_kind: 'image' } },
      { vendor: 'fake-b', vendor_model: 'b-1', price: { included: true, unit_kind: 'image' } },
    ] }] });
    expect(priceText(listPrices(units).prices)).toBe('$0.002 per image; included at some vendors');
    const tokens = model({ route: [{ vendors: [
      { vendor: 'fake-a', vendor_model: 'a-1', price: inc },
      { vendor: 'fake-b', vendor_model: 'b-1', price: { input: 1, output: 2 } },
    ] }] });
    expect(priceText(listPrices(tokens).prices, false)).toBe('$1.00 in, $2.00 out; included at some vendors');
  });

  // Not included, so nothing changes: a price that names its units only bills nothing and reads No price.
  it('leaves a price that is not included as it was', () => {
    const units: Price = { included: false, unit_kind: 'page', unit_name: 'pages' };
    expect(included(units)).toBe(false);
    expect(ratesText(units)).toBe('No price');
    expect(priceText([])).toBe('No price');
    const bare = model({ price: units, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-1' }] }] });
    expect(priceSource(bare)).toEqual({ from: 'none' });
    expect(listPrices(bare)).toEqual({ prices: [], note: undefined });
    expect(sourceText(priceSource(bare))).toBe('Neither the model nor any route vendor has a price, so its calls are recorded at no cost.');
    const own = model({ price: { input: 3, output: 15 }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-1' }] }] });
    expect(sourceText(priceSource(own))).toBe("The model's own price: every route vendor bills it.");
    expect(priceText(listPrices(own).prices)).toBe('$3.00 in, $15.00 out per 1M tokens');
  });

  it("lists a route vendor's included price when every vendor replaces the model's", () => {
    const over = model({ price: { input: 3, output: 15 }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-1', price: inc }] }] });
    expect(listPrices(over)).toEqual({ prices: [inc], note: "Every route vendor bills its own price, not the model's" });
    expect(priceText(listPrices(over).prices)).toBe('Included');
  });
});

describe('rateSpan', () => {
  it('rounds each end to the cent from a cent up, and keeps a rate under a cent as it is', () => {
    const p = (input: number) => ({ input }) as Price;
    const input = (x: Price) => [x.input];
    expect(rateSpan([p(0.1113), p(0.2)], input)).toBe('$0.11 to $0.20');
    expect(rateSpan([p(3)], input)).toBe('$3.00');
    expect(rateSpan([p(0.0042)], input)).toBe('$0.0042');
    expect(rateSpan([p(0.111), p(0.114)], input)).toBe('$0.11');
    expect(rateSpan([{} as Price], input)).toBeUndefined();
  });
});
