// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Where an item's actions lead: the page of what it is about, and Replace with the newer version.
import { href } from '../../shell/route';
import { type EntityKind, entityHref } from '../../ui/EntityLink';
import { replaceHref as replacePage } from '../replace/replace';
import type { InboxItem } from './types';

const ENTITY: Partial<Record<string, EntityKind>> = {
  operation: 'operation', group: 'group', model: 'model', vendor: 'vendor', budget: 'budget', alert: 'alert', judge: 'judge', eval_run: 'run',
};
const NOUN: Record<string, string> = {
  operation: 'operation', group: 'group', model: 'model', vendor: 'vendor', budget: 'budget', alert: 'alert', judge: 'judge',
  eval_run: 'run', family: 'family', settings: 'settings', source: 'sources',
};

// reviewQueueHref is the catalog's review queue, where a catalog_review item's Open leads; with source, only that
// source's guard items.
export const reviewQueueHref = (source?: string): string =>
  source ? `${href('review')}?source=${encodeURIComponent(source)}` : href('review');

// isHeld: the item of a held catalog source, which stands for its guard items (its id is catalog_review:source:...).
export const isHeld = (it: InboxItem): boolean => it.kind === 'catalog_review' && it.id.startsWith('catalog_review:source:');

export function openHref(it: InboxItem): string | undefined {
  if (isHeld(it)) return reviewQueueHref(it.subject.name);
  if (it.kind === 'catalog_review') return reviewQueueHref();
  const { kind, name } = it.subject;
  const e = ENTITY[kind];
  if (e) return entityHref(e, name);
  if (kind === 'family') return href('families', name);
  if (kind === 'settings') return href('settings');
  if (kind === 'source') return href('upstream');
  return undefined; // an override, a variant or a rate limit has no page of its own
}

export function openLabel(it: InboxItem): string {
  if (isHeld(it)) return 'Open its guard items';
  if (it.kind === 'catalog_review') return 'Open the review queue';
  return `Open ${NOUN[it.subject.kind] ?? it.subject.kind}`;
}

// replaceHref is the Replace page with the item's model as the one to replace and the new version as
// the one to switch to: the model bobr added, else a newer version's id at its vendor (Replace creates
// it), else none. A newer version's vendor and id go along even with the model bobr added, so Replace can
// create it again if that model is gone by then. A gone item's vendor id is the one the vendor dropped, so
// it proposes nothing.
export function replaceHref(it: InboxItem): string {
  const from = [it.model ?? it.subject.name];
  const at = it.kind === 'new_version' && it.vendor && it.vendor_model ? { vendor: it.vendor, vendorModel: it.vendor_model } : {};
  return replacePage(it.new_model ? { from, to: it.new_model, ...at } : { from, ...at });
}

// inboxHref is the inbox's address: #/inbox with the state, group and kind that are not the defaults, in that
// order. The page, the model page and the vendor page build it the same way.
export function inboxHref(q: { state?: string; group?: string; kind?: string }): string {
  const s = new URLSearchParams();
  if (q.state && q.state !== 'open') s.set('state', q.state);
  if (q.group) s.set('group', q.group);
  if (q.kind) s.set('kind', q.kind);
  const t = s.toString();
  return t ? `${href('inbox')}?${t}` : href('inbox');
}
