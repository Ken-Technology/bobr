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

export function openHref(it: InboxItem): string | undefined {
  if (it.kind === 'catalog_review') return href('review');
  const { kind, name } = it.subject;
  const e = ENTITY[kind];
  if (e) return entityHref(e, name);
  if (kind === 'family') return href('families', name);
  if (kind === 'settings') return href('settings');
  if (kind === 'source') return href('upstream');
  return undefined; // an override, a variant or a rate limit has no page of its own
}

export function openLabel(it: InboxItem): string {
  if (it.kind === 'catalog_review') return 'Open the review queue';
  return `Open ${NOUN[it.subject.kind] ?? it.subject.kind}`;
}

// replaceHref is the Replace page with the item's model as the one to replace and the new version as
// the one to switch to: the model bobr added, else the vendor's id (Replace creates it), else none.
export function replaceHref(it: InboxItem): string {
  const from = [it.model ?? it.subject.name];
  if (it.new_model) return replacePage({ from, to: it.new_model });
  if (it.vendor && it.vendor_model) return replacePage({ from, vendor: it.vendor, vendorModel: it.vendor_model });
  return replacePage({ from });
}
