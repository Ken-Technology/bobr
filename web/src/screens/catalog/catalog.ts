// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Pure helpers of the catalog screen. Every catalog string is data from outside: the screen shows
// it as React text, never as HTML.
import { ApiError } from '../../api/client';
import { money } from '../../lib/format';
import { href } from '../../shell/route';
import type { CatalogChange } from './types';

// CATALOG_TABS are the parts of Models > Catalog, the row under its header on the catalog, families
// and review lists.
export const CATALOG_TABS: { value: 'catalog' | 'families' | 'review'; label: string; href: string }[] = [
  { value: 'catalog', label: 'Identities', href: '#/catalog' },
  { value: 'families', label: 'Families', href: '#/families' },
  { value: 'review', label: 'Review', href: '#/review' },
];

// subjectText reads a history row's subject: "model:acme/swift-3" is the identity acme/swift-3,
// "offer:demo-a/swift-3" is the text demo-a/swift-3 with no identity, anything else stays as it is.
export function subjectText(subject: string): { text: string; identity?: string } {
  if (subject.startsWith('model:') && subject.length > 6) {
    const id = subject.slice(6);
    return { text: id, identity: id };
  }
  if (subject.startsWith('offer:')) return { text: subject.slice(6) };
  return { text: subject };
}

const MAX_VALUE = 60;

// valueText is a history value as text: a string as it is, anything else as compact JSON, cut to
// 60 characters, the last three of them "...".
function valueText(v: unknown): string {
  const s = typeof v === 'string' ? v : (JSON.stringify(v) ?? 'null');
  return s.length > MAX_VALUE ? s.slice(0, MAX_VALUE - 3) + '...' : s;
}

// changeText is one line of the catalog diff: "acme/swift-4 added" for a row a run created, and for a
// field it changed the field in words, "_" and "." as spaces: "acme/swift-3 context window: 128000 to
// 200000". A price with a number is "<name> price" in dollars: "demo-a/swift-3 input price: $3.00 to $2.40".
export function changeText(c: Pick<CatalogChange, 'subject' | 'field' | 'before' | 'after'>): string {
  const { text } = subjectText(c.subject);
  if (c.field === '*') return `${text} added`;
  const price = c.field.startsWith('price.') && (typeof c.before === 'number' || typeof c.after === 'number');
  const field = price ? `${c.field.slice(6)} price` : c.field;
  const value = (v: unknown) => (price && typeof v === 'number' ? money(v) : valueText(v));
  return `${text} ${field.replace(/[._]/g, ' ')}: ${value(c.before)} to ${value(c.after)}`;
}

// priceCell is a price per million tokens, or "-" when there is none.
export function priceCell(n?: number): string {
  return n !== undefined && n > 0 ? money(n) : '-';
}

// identityHref is the link to an identity's page: acme/swift-3 is #/catalog/acme/swift-3.
export function identityHref(id: string): string {
  const i = id.indexOf('/');
  return i < 0 ? href('catalog', id) : href('catalog', id.slice(0, i), id.slice(i + 1));
}

// notBuilt reports whether e is a route the server does not have yet.
export function notBuilt(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && e.message.endsWith('is not built yet');
}

// retryable reports whether asking again can answer otherwise: a network failure, a server error or
// a rate limit. A 4xx is the request itself, and the same request gets the same answer.
export function retryable(e: unknown): boolean {
  return !(e instanceof ApiError) || e.status >= 500 || e.status === 429;
}

// statusTone colors a catalog status: ga is ok, any other status a warning, none nothing.
export function statusTone(status: string | undefined): 'ok' | 'warn' | 'none' {
  if (!status) return 'none';
  return status === 'ga' ? 'ok' : 'warn';
}
