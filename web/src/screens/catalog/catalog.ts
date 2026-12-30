// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Pure helpers of the catalog screen. Every catalog string is data from outside: the screen shows
// it as React text, never as HTML.
import { ApiError } from '../../api/client';
import { dateShort, dateYear } from '../../lib/format';
import { priceUsd } from '../../lib/objects';
import { valueLine } from '../../lib/valueWords';
import { href } from '../../shell/route';
import type { CatalogChange } from './types';

// CATALOG_TABS are the three pages that were the catalog's parts, with their addresses. No page draws them as a
// switch any more: Catalog, Families and Review are tabs of Models (shell/sections.ts), at these same addresses.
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

// valueText is a history value in words (valueLine), cut to 60 characters, the last three of them "...".
const valueText = (v: unknown): string => valueLine(v, MAX_VALUE);

// changeText is one line of the catalog diff: "acme/swift-4 added" for a row a run created, and for a
// field it changed the field in words, "_" and "." as spaces: "acme/swift-3 context window: 128,000 to
// 200,000". A price with a number is "<name> price" in dollars: "demo-a/swift-3 input price: $3.00 to $2.40".
export function changeText(c: Pick<CatalogChange, 'subject' | 'field' | 'before' | 'after'>): string {
  const { text } = subjectText(c.subject);
  if (c.field === '*') return `${text} added`;
  const price = c.field.startsWith('price.') && (typeof c.before === 'number' || typeof c.after === 'number');
  const field = price ? `${c.field.slice(6)} price` : c.field;
  const value = (v: unknown) => (price && typeof v === 'number' ? priceUsd(v) : valueText(v));
  return `${text} ${field.replace(/[._]/g, ' ')}: ${value(c.before)} to ${value(c.after)}`;
}

// localNoon is noon of a day stored without a time ("2026-11-20"), where the browser is: the time a stored day is
// read at, so it is written as that day, and in its year, in every zone. Midnight UTC is the evening before west
// of UTC, and noon UTC the day after twelve hours east of it; noon with no zone is the same day everywhere. Every
// screen that writes a stored day reads it here: the catalog's, a model's release, the day a model retires.
export function localNoon(day: string): string {
  return `${day}T12:00:00`;
}

// dayText is a day the catalog stores as 2026-11-20, written as the app writes a date with its year (lib/format.ts
// dateYear): "Nov 20", and "May 13, 2024" when the year is not this one, as a release may be years back.
// A year and a month alone (a knowledge cutoff, "2026-03") is the month and its year, "Mar 2026"; anything else
// reads as stored. The stored day goes in the hover of the place that draws it.
export function dayText(day: string, now: Date = new Date()): string {
  // A month alone is read mid-month.
  if (/^\d{4}-\d{2}$/.test(day)) return `${dateShort(localNoon(`${day}-15`)).split(' ')[0]} ${day.slice(0, 4)}`;
  if (!/^\d{4}-\d{2}-\d{2}$/.test(day)) return day;
  return dateYear(localNoon(day), now);
}

// priceCell is a price per million tokens, as priceUsd writes it, or "-" when there is none.
export function priceCell(n?: number): string {
  return n !== undefined && n > 0 ? priceUsd(n) : '-';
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

// FROM_WORDS name what wrote an identity (its source) or linked an offer to one (its linked_by), as the upstream
// page names the sources.
const FROM_WORDS: Record<string, string> = {
  file: 'A catalog file', modelsdev: 'models.dev', seed: 'Built-in snapshot', litellm: 'LiteLLM', openrouter: 'OpenRouter',
  person: 'A person', vendor: "The vendor's list",
};

// fromWord is an identity's source or an offer's linked_by in words; anything else reads as given.
export function fromWord(from: string): string {
  return FROM_WORDS[from] ?? from;
}
