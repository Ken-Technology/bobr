// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A model's prices as the ledger bills them (internal/pricing/pricer.go): a call bills at the price
// of the route entry that served it when that entry has one, which replaces the model's price
// whole, else at the model's own price. A live call runs on the sync route, so that is the route
// read here.
import type { ModelSpec, RouteVendor } from '../../api/types';
import { effectiveRoute, priceUsd } from './registry';

export type Price = NonNullable<ModelSpec['price']>;

// priced reports whether p bills anything: a token rate or a unit rate above 0, as the server's
// pricer reads it. A price that only names its unit kind or its source bills nothing.
export function priced(p: Price | undefined | null): p is Price {
  if (!p) return false;
  const rates = [
    p.input, p.cache_read, p.cache_write, p.cache_write_long, p.reasoning, p.output,
    p.audio_input, p.image_input, p.audio_output, p.image_output, p.per_unit, ...(p.unit_rules ?? []).map((r) => r.per_unit),
  ];
  return rates.some((v) => (v ?? 0) > 0);
}

// included reports whether p is a price the operator's plan or allowance pays: each call costs 0, cost source
// subscription, unless the vendor reports a cost. It takes no rate, so priced is false for it. It narrows to
// an included Price, so a Price that is not included stays a Price.
export function included(p: Price | undefined | null): p is Price & { included: true } {
  return !!p?.included;
}

// billed reports whether p is a price a call bills at: one with a rate, or an included one.
const billed = (p: Price | undefined | null): p is Price => priced(p) || included(p);

// billedPrice is the price a call served by rv bills at, and whether it is rv's own: rv's price
// when it has one, even one that bills nothing (it still replaces the model's), else the model's.
export function billedPrice(model: ModelSpec, rv: RouteVendor): { price?: Price; own: boolean } {
  return rv.price != null ? { price: rv.price, own: true } : { price: model.price, own: false };
}

// An entry of the sync route that bills something (a rate, or an included price), with its tier counted from 0,
// as the server counts it.
export interface RoutePrice { tier: number; vendor: string; price: Price }

// routePrices are the sync route's entries that bill something or are included, in route order.
export function routePrices(model: ModelSpec): RoutePrice[] {
  return effectiveRoute(model).tiers.flatMap((t, i) =>
    (t.vendors ?? []).flatMap((rv) => {
      const { price } = billedPrice(model, rv);
      return billed(price) ? [{ tier: i, vendor: rv.vendor, price }] : [];
    }),
  );
}

// syncVendors are the sync route's entries, every tier's in order.
const syncVendors = (model: ModelSpec) => effectiveRoute(model).tiers.flatMap((t) => t.vendors ?? []);

// PriceSource is where a model's shown price comes from: its own price (overrides names the sync
// route's vendors with a price of their own, which bill that instead); else the first route entry
// with a price (count is how many entries bill something, same whether they all bill one price);
// else none.
export type PriceSource =
  | { from: 'model'; price: Price; overrides: string[] }
  | { from: 'route'; price: Price; vendor: string; tier: number; count: number; same: boolean }
  | { from: 'none' };

// priceSource reads where a model's price comes from.
export function priceSource(model: ModelSpec): PriceSource {
  if (billed(model.price)) {
    const overrides = [...new Set(syncVendors(model).filter((rv) => rv.price != null).map((rv) => rv.vendor))];
    return { from: 'model', price: model.price, overrides };
  }
  const all = routePrices(model);
  if (!all.length) return { from: 'none' };
  const [first] = all;
  const same = all.every((e) => ratesText(e.price) === ratesText(first.price));
  return { from: 'route', price: first.price, vendor: first.vendor, tier: first.tier, count: all.length, same };
}

const and = (names: string[]) => (names.length < 2 ? names.join('') : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`);

// sourceText says where the Price card's price comes from, as the ledger bills a call.
export function sourceText(s: PriceSource): string {
  if (s.from === 'none') return 'Neither the model nor any route vendor has a price, so its calls are recorded at no cost.';
  if (s.from === 'model') {
    if (!s.overrides.length) {
      if (included(s.price)) return "The model's own price: the plan pays for these calls, so each costs $0 unless the vendor reports a cost.";
      return "The model's own price: every route vendor bills it.";
    }
    const one = s.overrides.length === 1;
    return `The model's own price. ${and(s.overrides)} ${one ? 'bills its own price' : 'bill their own prices'} instead, shown on the Route card.`;
  }
  const from = `From ${s.vendor} in tier ${s.tier}. The model has no price of its own, so each call bills at the price of the route vendor that serves it.`;
  if (s.count === 1) return from;
  return `${from} ${s.same ? 'Every route vendor with a price bills the same.' : 'Other vendors bill other prices, shown on the Route card.'}`;
}

// listPrices are the prices the models list shows, with a note when they are not the model's own:
// the model's own price when a sync route vendor bills it, else every price its sync route bills (a
// model whose every route vendor has a price of its own never bills its own), else none.
export function listPrices(model: ModelSpec): { prices: Price[]; note?: string } {
  const live = syncVendors(model);
  const overridden = live.length > 0 && live.every((rv) => rv.price != null);
  if (billed(model.price) && !overridden) return { prices: [model.price] };
  const prices = routePrices(model).map((e) => e.price);
  if (billed(model.price)) return { prices, note: "Every route vendor bills its own price, not the model's" };
  return { prices, note: prices.length ? "The model has no price of its own: its route vendors' prices" : undefined };
}

// span is one rate across prices, "$0.20" or "$0.20 to $0.40", from the prices that set it above 0.
export function span(prices: Price[], rate: (p: Price) => (number | undefined)[]): string | undefined {
  const vs = prices.flatMap(rate).filter((v): v is number => (v ?? 0) > 0);
  if (!vs.length) return undefined;
  const lo = Math.min(...vs);
  const hi = Math.max(...vs);
  return lo === hi ? priceUsd(lo) : `${priceUsd(lo)} to ${priceUsd(hi)}`;
}

// cents is a rate rounded to the cent from a cent up, as a list column shows it; under a cent priceUsd keeps it.
const cents = (v: number) => priceUsd(v >= 0.01 ? Math.round(v * 100) / 100 : v);

// rateSpan is span rounded for a list column: "$0.11", "$0.11 to $0.20".
export function rateSpan(prices: Price[], rate: (p: Price) => (number | undefined)[]): string | undefined {
  const vs = prices.flatMap(rate).filter((v): v is number => (v ?? 0) > 0);
  if (!vs.length) return undefined;
  const lo = cents(Math.min(...vs));
  const hi = cents(Math.max(...vs));
  return lo === hi ? lo : `${lo} to ${hi}`;
}

// unitRates are the unit prices a price can bill a call at: its per_unit, and each unit rule's, which
// a call whose facts match the rule bills instead.
export const unitRates = (p: Price) => [p.per_unit, ...(p.unit_rules ?? []).map((r) => r.per_unit)];

// tokenRates are a price's rates per 1M tokens, labelled as the list writes them.
const tokenRates = (p: Price): [string, number | undefined][] => [
  ['in', p.input], ['out', p.output], ['cache read', p.cache_read], ['cache write', p.cache_write],
  ['cache write 1 hour', p.cache_write_long], ['reasoning', p.reasoning],
  ['audio in', p.audio_input], ['image in', p.image_input], ['audio out', p.audio_output], ['image out', p.image_output],
];

// billsTokens reports whether a price sets a rate per 1M tokens above 0.
export const billsTokens = (p: Price) => tokenRates(p).some(([, v]) => (v ?? 0) > 0);

// priceText is prices' input and output in one line, each a range when the prices differ, then their
// unit price: "$3.00 in, $15.00 out per 1M tokens", "$0.11 to $0.20 in, $0.45 to $0.80 out per 1M
// tokens", "$0.006 per second", "$1.00 in per 1M tokens; $0.002 per image". Without perTokens a token
// price leaves out "per 1M tokens", for the phone's line under the name. A price that bills neither
// input nor output gives every rate it sets; "No price" when none of them bills anything. Included prices
// take no rate: "Included" when every price is, else the others' text then "; included at some vendors".
export function priceText(prices: Price[], perTokens = true): string {
  const rated = prices.filter((p) => !included(p));
  if (prices.length > 0 && rated.length === 0) return 'Included';
  const text = ratedText(rated, perTokens);
  return rated.length < prices.length ? `${text}; included at some vendors` : text;
}

// ratedText is priceText over prices none of which is included.
function ratedText(prices: Price[], perTokens: boolean): string {
  const perUnit = span(prices, unitRates);
  const unit = perUnit && `${perUnit} per ${prices.find((p) => unitRates(p).some((v) => (v ?? 0) > 0))?.unit_kind ?? 'unit'}`;
  const parts: string[] = [];
  const input = span(prices, (p) => [p.input]);
  const output = span(prices, (p) => [p.output]);
  if (input) parts.push(`${input} in`);
  if (output) parts.push(`${output} out`);
  if (!parts.length) {
    const first = prices.find((p) => priced(p));
    return unit && first && !billsTokens(first) ? unit : ratesText(first); // bills units or other token rates only, or nothing
  }
  const tokens = perTokens ? `${parts.join(', ')} per 1M tokens` : parts.join(', ');
  return unit ? `${tokens}; ${unit}` : tokens;
}

// ratesText is every token rate a price sets, then its unit price: "$0.1113 in, $0.4451 out, $0.0223
// cache read per 1M tokens", "$0.006 per second"; "Included" for an included price; "No price" when it
// bills nothing.
export function ratesText(p: Price | undefined): string {
  if (included(p)) return 'Included';
  if (!priced(p)) return 'No price';
  const tokens = tokenRates(p).filter(([, v]) => (v ?? 0) > 0).map(([label, v]) => `${priceUsd(v!)} ${label}`);
  const unit = span([p], unitRates);
  const parts: string[] = [];
  if (tokens.length) parts.push(`${tokens.join(', ')} per 1M tokens`);
  if (unit) parts.push(`${unit} per ${p.unit_kind ?? 'unit'}`);
  return parts.join('; ');
}
