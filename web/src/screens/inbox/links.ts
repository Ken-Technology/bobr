// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Where an item's actions lead: the page of what it is about, and the model page with the newer version.
import { href } from '../../shell/route';
import { type EntityKind, entityHref } from '../../ui/EntityLink';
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

// replaceHref is the model page with the version to switch to: ?replace=<model> once bobr added it, else
// ?replace_vendor=<vendor>&replace_id=<vendor's id>. The Replace screen reads them; until it exists the
// model page opens.
export function replaceHref(it: InboxItem): string {
  const from = it.model ?? it.subject.name;
  const page = href('models', from);
  if (it.new_model) return `${page}?replace=${encodeURIComponent(it.new_model)}`;
  if (it.vendor && it.vendor_model) {
    return `${page}?replace_vendor=${encodeURIComponent(it.vendor)}&replace_id=${encodeURIComponent(it.vendor_model)}`;
  }
  return page;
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
