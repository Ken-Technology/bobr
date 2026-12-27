// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the person viewed last, for the palette: localStorage['bobr-recent:<project>:<who>'], eight pages
// { href, label, at, kind? }, newest first, each page once. who is the signed-in principal's name, so two
// people on one browser never read each other's list, and forgetRecent empties every list when a person
// signs out. A session that ends by itself leaves them: who signs back in finds their own.
import { useMemo, useSyncExternalStore } from 'react';
import { type Stored, stored } from '../lib/stored';

// kind is the word beside the page in the palette ("Operation", "Agent"), when whoever kept it knew one.
export interface Recent { href: string; label: string; at: number; kind?: string }

const MAX = 8;
const NONE: Recent[] = [];
const PREFIX = 'bobr-recent:';
const stores = new Map<string, Stored<Recent[]>>();

// The key with no who is the one a caller outside a sign-in reads; the shell always names the person.
function store(project: string, who?: string): Stored<Recent[]> {
  const key = PREFIX + project + (who === undefined ? '' : `:${encodeURIComponent(who)}`);
  let st = stores.get(key);
  if (!st) {
    st = stored<Recent[]>(key, NONE);
    stores.set(key, st);
  }
  return st;
}

// pageOf is the address a page is kept under. An object's page (#/operations/support.reply?tab=route) is
// that object whatever its query says, so the query goes. An address with no object in its path
// (#/calls?caller=support-bot) is told apart by its query, so it stays.
export function pageOf(href: string): string {
  const q = href.indexOf('?');
  if (q < 0) return href;
  const path = href.slice(0, q);
  return path.split('/').filter(Boolean).length > 2 ? path : href;
}

// sound keeps what this file wrote: another version of the app, or a person, may have left anything there.
// An address outside the app is not a page of it, so it is never a row.
function sound(list: unknown): Recent[] {
  if (!Array.isArray(list)) return NONE;
  return list
    .filter((r): r is Recent => typeof r === 'object' && r !== null
      && typeof (r as Recent).href === 'string' && (r as Recent).href.startsWith('#/')
      && typeof (r as Recent).label === 'string' && typeof (r as Recent).at === 'number'
      && ((r as Recent).kind === undefined || typeof (r as Recent).kind === 'string'))
    .slice(0, MAX);
}

// recent is the pages of the project that who viewed, newest first.
export function recent(project: string, who?: string): Recent[] {
  return sound(store(project, who).get());
}

// remember puts a page first. The page already first is left as it is, so a header that reports itself on
// every draw writes once. A page kept before under another query, or with a kind, is the same page: it moves
// to the front and keeps the kind when the new report has none.
export function remember(project: string, v: { href: string; label: string; kind?: string }, now: number = Date.now(), who?: string): void {
  const label = v.label.trim();
  if (!label || !v.href.startsWith('#/')) return;
  const href = pageOf(v.href);
  const list = recent(project, who);
  const was = list.find((r) => r.href === href);
  const kind = v.kind ?? was?.kind;
  if (list[0]?.href === href && list[0].label === label && list[0].kind === kind) return;
  store(project, who).set([{ href, label, at: now, ...(kind ? { kind } : {}) }, ...list.filter((r) => r.href !== href)].slice(0, MAX));
}

// forgetRecent empties every list on this browser, the ones of other people and projects too: the next
// person to sign in here starts with none.
export function forgetRecent(): void {
  for (const st of stores.values()) st.set(NONE);
  try {
    for (let i = localStorage.length - 1; i >= 0; i--) {
      const key = localStorage.key(i);
      if (key?.startsWith(PREFIX)) localStorage.removeItem(key);
    }
  } catch {
    // A browser that blocks storage kept the lists for the page only, and those are empty now.
  }
}

// useRecent is recent for a component, redrawn when a page is viewed.
export function useRecent(project: string, who?: string): Recent[] {
  const st = store(project, who);
  const raw = useSyncExternalStore(st.subscribe, st.get);
  return useMemo(() => sound(raw), [raw]);
}
