// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Route edits the Models and Vendors lists make to many models at once. Each takes a model's spec and returns the
// whole spec to write; one that changes nothing returns spec itself, so a caller tells a change by identity.
import type { ModelSpec, RouteVendor, Tier } from '../../api/types';
import { count } from '../../lib/format';
import { syncRoute } from './registry';

// LimitsEdit is what to do with each limit of a route entry: undefined leaves it, null clears it (no limit), a
// number sets it. NaN is "Set to" with no number typed yet, which limitsProblem refuses.
export interface LimitsEdit { concurrency?: number | null; rpm?: number | null; tpm?: number | null }

type Limits = NonNullable<RouteVendor['limits']>;
const KEYS = ['concurrency', 'rpm', 'tpm'] as const;

const live = (e: RouteVendor) => !e.lane || e.lane === 'sync';
const namesOf = (route: Tier[]) => [...new Set(route.flatMap((t) => (t.vendors ?? []).map((e) => e.vendor)))];

// routeVendors is every vendor of every tier and lane, in route order, once.
export function routeVendors(spec: ModelSpec): string[] {
  return namesOf(spec.route ?? []);
}

// liveVendors is every vendor a live call can go to (the sync lane), in route order, once.
export function liveVendors(spec: ModelSpec): string[] {
  return namesOf(syncRoute(spec.route ?? []));
}

// withVendorAdded adds vendor at the end of the first tier, in the sync lane, as vendorModel. A model whose live
// calls already go to vendor is returned as it is.
export function withVendorAdded(spec: ModelSpec, vendor: string, vendorModel: string): ModelSpec {
  if (liveVendors(spec).includes(vendor)) return spec;
  const [first = { vendors: [] }, ...rest] = spec.route ?? [];
  return { ...spec, route: [{ ...first, vendors: [...(first.vendors ?? []), { vendor, vendor_model: vendorModel }] }, ...rest] };
}

// withVendorRemoved takes every entry of vendor out of the route, in every lane, and drops a tier left empty.
export function withVendorRemoved(spec: ModelSpec, vendor: string): ModelSpec {
  if (!routeVendors(spec).includes(vendor)) return spec;
  const route = spec.route.map((t) => ({ ...t, vendors: (t.vendors ?? []).filter((e) => e.vendor !== vendor) })).filter((t) => t.vendors.length > 0);
  return { ...spec, route };
}

// withVendorMoved puts vendor's sync entry in a tier of its own, first or last, so live calls try it before every
// other vendor, or only after all of them. Inside a tier the router draws by weight, so only a tier of its own
// changes the order. A tier that holds nothing else moves whole, its pool with it; otherwise the entry leaves its
// tier. Flex and batch entries stay. A model with no sync entry at vendor, or whose live calls already find it
// alone in their first (or last) tier, is returned as it is.
export function withVendorMoved(spec: ModelSpec, vendor: string, to: 'first' | 'last'): ModelSpec {
  const route = spec.route ?? [];
  const isIt = (e: RouteVendor) => e.vendor === vendor && live(e);
  const at = route.findIndex((t) => (t.vendors ?? []).some(isIt));
  if (at < 0) return spec;
  const tier = route[at].vendors;
  const entry = tier.find(isIt)!;
  const synced = route.flatMap((t, i) => ((t.vendors ?? []).some(live) ? [i] : []));
  if (tier.filter(live).length === 1 && at === (to === 'first' ? synced[0] : synced[synced.length - 1])) return spec;
  const alone = tier.length === 1;
  const own: Tier = alone ? route[at] : { vendors: [entry] };
  const rest = route.flatMap((t, i) => (i !== at ? [t] : alone ? [] : [{ ...t, vendors: tier.filter((e) => e !== entry) }]));
  return { ...spec, route: to === 'first' ? [own, ...rest] : [...rest, own] };
}

// withLimitsAt edits the limits of every entry of vendor, in every tier and lane, as e says. An entry left with no
// limit loses its limits field. A spec whose limits at vendor are already as asked is returned as it is.
export function withLimitsAt(spec: ModelSpec, vendor: string, e: LimitsEdit): ModelSpec {
  let changed = false;
  const edit = (rv: RouteVendor): RouteVendor => {
    if (rv.vendor !== vendor) return rv;
    const limits: Limits = { ...rv.limits };
    let differs = false;
    for (const k of KEYS) {
      const n = e[k];
      if (n === undefined || (n === null ? limits[k] === undefined : limits[k] === n)) continue;
      differs = true;
      if (n === null) delete limits[k];
      else limits[k] = n;
    }
    if (!differs) return rv;
    changed = true;
    const out: RouteVendor = { ...rv, limits };
    if (!Object.keys(limits).length) delete out.limits;
    return out;
  };
  const route = (spec.route ?? []).map((t) => ({ ...t, vendors: (t.vendors ?? []).map(edit) }));
  return changed ? { ...spec, route } : spec;
}

// limitsProblem is why a limits edit cannot be sent yet, or undefined. A limit is set to a whole number above 0:
// 0 means no limit, which "No limit" says.
export function limitsProblem(e: LimitsEdit): string | undefined {
  const touched = KEYS.map((k) => e[k]).filter((n): n is number | null => n !== undefined);
  if (!touched.length) return 'Change at least one limit.';
  if (touched.some((n) => n !== null && !(Number.isInteger(n) && n > 0))) return 'Enter each limit you set as a whole number above 0.';
  return undefined;
}

// limitsLine is an entry's limits in history's words: "10 at once, 600 a minute, 90,000 tokens a minute", or
// "No limits". 0 is no limit.
export function limitsLine(l: RouteVendor['limits']): string {
  const words = [
    l?.concurrency ? `${count(l.concurrency)} at once` : '',
    l?.rpm ? `${count(l.rpm)} a minute` : '',
    l?.tpm ? `${count(l.tpm)} tokens a minute` : '',
  ].filter(Boolean);
  return words.length ? words.join(', ') : 'No limits';
}
