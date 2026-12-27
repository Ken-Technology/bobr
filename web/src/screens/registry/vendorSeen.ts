// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the Vendors list says of each vendor beyond its spec: how many of the project's models route to it, and the
// last upstream change bobr saw at it, from GET /admin/v1/upstream/vendors. docs/upstream.md ("In the web app").
import type { components } from '../../api/schema';
import type { ApiObject, ModelSpec } from '../../api/types';
import { ago } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { specOf } from './registry';
import { routeVendors } from './routeBulk';

type S = components['schemas'];
export type VendorSeen = S['UpstreamVendorSeen'];

export const UPSTREAM_VENDORS = '/admin/v1/upstream/vendors';

// useUpstreamVendors reads each vendor of the project with its last change seen.
export const useUpstreamVendors = () => useApi<S['UpstreamVendorList']>(UPSTREAM_VENDORS);

// SEEN_KIND names a kind of change as the cell starts it.
export const SEEN_KIND: Record<NonNullable<VendorSeen['last_change_kind']>, string> = {
  price_change: 'Price change', new_version: 'New version', new_model: 'New model', limits_change: 'Limit change',
};

// SEEN_STATE says what became of the change, in the inbox's words; a dismissal with no resolver is bobr's own close,
// which seenWords says as Closed by bobr.
export const SEEN_STATE: Record<NonNullable<VendorSeen['last_change_state']>, string> = {
  open: 'Needs you', applied: 'Applied', auto_applied: 'Applied automatically', dismissed: 'Dismissed', undone: 'Undone',
};

// modelCount is how many of models route to vendor, in any tier and lane, each model once.
export function modelCount(models: ApiObject[], vendor: string): number {
  return models.filter((o) => routeVendors(specOf<ModelSpec>(o)).includes(vendor)).length;
}

// waitingKind is the kind of a vendor's last change while it waits for a person ("Price change"), else undefined:
// what the vendor's status mark turns amber for (vendorStatus.ts).
export function waitingKind(s: VendorSeen | undefined): string | undefined {
  if (!s?.last_change_kind || s.last_change_state !== 'open') return undefined;
  return SEEN_KIND[s.last_change_kind] ?? s.last_change_kind;
}

// seenWords is a vendor's last change seen in words: "New version, 38 min ago" (text), also as its kind and its
// time so a tight list can put the time under the kind, what became of it ("Needs you", "Closed by bobr"), and the
// item's own sentence for a tooltip. Undefined when bobr saw none at the vendor.
export function seenWords(s: VendorSeen | undefined, now: Date = new Date()):
  { text: string; kind: string; when: string; state: string; title: string } | undefined {
  if (!s?.last_change_at || !s.last_change_kind) return undefined;
  const kind = SEEN_KIND[s.last_change_kind] ?? s.last_change_kind;
  const when = ago(s.last_change_at, now);
  return {
    text: `${kind}, ${when}`, kind, when,
    state: s.last_change_state === 'dismissed' && !s.last_change_resolved_by ? 'Closed by bobr'
      : s.last_change_state ? (SEEN_STATE[s.last_change_state] ?? s.last_change_state) : '',
    title: s.last_change_title ?? '',
  };
}
