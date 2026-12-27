// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Addresses the app used to have, and where each opens now. The shell sends an old address to its
// new place in place of the history entry, so links in mail, chat and notices keep working and Back
// does not bounce. A task that retires an address adds a Move here.
import { href, type Route } from './route';

export interface Move {
  path: string; // the old address's first segment
  rest?: string; // when set, only #/<path>/<rest>... moves
  to(r: Route): string; // the new "#/..." address, with the query it keeps
}

// withQuery is to with q after it, when q has anything.
export function withQuery(to: string, q: URLSearchParams): string {
  const s = q.toString();
  return s ? `${to}?${s}` : to;
}

export const MOVES: Move[] = [
  // Connect an agent was a panel over the keys; it is a flow of its own now.
  {
    path: 'keys', rest: 'connect',
    to: (r) => {
      const q = new URLSearchParams(r.query);
      if (!q.has('connect')) q.set('connect', '');
      return withQuery('#/agents', q);
    },
  },
  { path: 'observability', rest: 'channels', to: (r) => withQuery('#/channels', r.query) },
  // Capacity's load is on the model and vendor pages now. A model wins over a vendor.
  {
    path: 'capacity',
    to: (r) => {
      const model = r.query.get('model');
      const vendor = r.query.get('vendor');
      if (model) return href('models', model);
      if (vendor) return href('vendors', vendor);
      return r.query.get('view') === 'vendor' ? href('vendors') : href('models');
    },
  },
  // Analytics is a chart open large over the dashboards now. The bare address opens Overview. Any other opens
  // the chart it described, over the 24 hours that page opened on; a window with no end runs to the end of
  // this hour, as it did there.
  {
    path: 'analytics',
    to: (r) => {
      const q = new URLSearchParams(r.query);
      if (!q.toString()) return href('dashboards');
      if (!q.has('measure') && !q.has('view')) q.set('measure', 'cost_usd');
      if (!q.has('range') && !q.has('since')) q.set('range', '24h');
      if (q.has('since') && !q.has('until')) q.set('until', new Date((Math.floor(Date.now() / 3600_000) + 1) * 3600_000).toISOString().replace('.000Z', 'Z'));
      return withQuery(href('dashboards'), q);
    },
  },
];

// redirectFor is where an old address opens now, or undefined for an address that has not moved.
export function redirectFor(r: Route): string | undefined {
  return MOVES.find((m) => m.path === r.path && (m.rest === undefined || r.rest[0] === m.rest))?.to(r);
}
