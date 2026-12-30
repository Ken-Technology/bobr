// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the person viewed last, for the palette: localStorage['bobr-recent:<project>:<who>'], eight pages
// { href, label, at, kind? }, newest first, each page once. who is the signed-in principal's name, so two
// people on one browser never read each other's list, and forgetRecent empties the signer's own when a person
// signs out. A session that ends by itself leaves them: who signs back in finds their own. The list outlives a
// closed tab, so a page stays in it for 30 days after it was viewed and no longer: a read leaves the older ones
// out, and takes them out of the browser. A page follows its object: moved gives it the object's new address
// after a rename, and forget drops a page that answers nothing is there.
import { useEffect, useMemo, useSyncExternalStore } from 'react';
import { type Stored, stored } from '../lib/stored';

// kind is the word beside the page in the palette ("Operation", "Agent"), when whoever kept it knew one.
export interface Recent { href: string; label: string; at: number; kind?: string }

const MAX = 8;
const DAY = 24 * 60 * 60 * 1000;
// How long a page stays after it was viewed: an address may name a traced user or a tenant, and the list is on
// the device with no sign-out to clear it when the tab was closed first.
const KEPT = 30 * DAY;
const NONE: Recent[] = [];
const PREFIX = 'bobr-recent:';
const stores = new Map<string, Stored<Recent[]>>();

function storeAt(key: string): Stored<Recent[]> {
  let st = stores.get(key);
  if (!st) {
    st = stored<Recent[]>(key, NONE);
    stores.set(key, st);
  }
  return st;
}

// The key with no who is the one a caller outside a sign-in reads; the shell always names the person.
const keyOf = (project: string, who?: string): string => PREFIX + project + (who === undefined ? '' : `:${encodeURIComponent(who)}`);
const store = (project: string, who?: string): Stored<Recent[]> => storeAt(keyOf(project, who));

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
// An address outside the app is not a page of it, so it is never a row. Nor is a page viewed more than 30
// days before now, by the time it was kept with.
function sound(list: unknown, now: number): Recent[] {
  if (!Array.isArray(list)) return NONE;
  return list
    .filter((r): r is Recent => typeof r === 'object' && r !== null
      && typeof (r as Recent).href === 'string' && (r as Recent).href.startsWith('#/')
      && typeof (r as Recent).label === 'string' && typeof (r as Recent).at === 'number' && now - (r as Recent).at <= KEPT
      && ((r as Recent).kind === undefined || typeof (r as Recent).kind === 'string'))
    .slice(0, MAX);
}

// recent is the pages of the project that who viewed in the 30 days before now, newest first.
export function recent(project: string, who?: string, now: number = Date.now()): Recent[] {
  return sound(store(project, who).get(), now);
}

// remember puts a page first. The page already first is left as it is, so a header that reports itself on
// every draw writes once. A page kept before under another query, or with a kind, is the same page: it moves
// to the front and keeps the kind when the new report has none. What it writes holds no page too old to read.
export function remember(project: string, v: { href: string; label: string; kind?: string }, now: number = Date.now(), who?: string): void {
  const label = v.label.trim();
  if (!label || !v.href.startsWith('#/')) return;
  const href = pageOf(v.href);
  const list = recent(project, who, now);
  const was = list.find((r) => r.href === href);
  const kind = v.kind ?? was?.kind;
  if (list[0]?.href === href && list[0].label === label && list[0].kind === kind) return;
  store(project, who).set([{ href, label, at: now, ...(kind ? { kind } : {}) }, ...list.filter((r) => r.href !== href)].slice(0, MAX));
}

// segments are an address's words as they are written, without its query: "#/operations/support.reply?x=1" is
// ["operations", "support.reply"].
const segments = (href: string): string[] => href.replace(/^#\/?/, '').split('?')[0].split('/').filter(Boolean);
const word = (s: string): string => {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
};

// moved follows a page the app sent from one address to another: an object renamed from its page, or one opened
// under a former name. The two addresses differ in one word, the object's name, and every page kept under the old
// name (the object's page, one of its tabs) takes the new one where it stands in the list, with the new name as
// its label when the old name was. A page already kept under the new address stays once.
export function moved(project: string, from: string, to: string, who?: string): void {
  const a = segments(from);
  const b = segments(to);
  const at = a.findIndex((s, i) => s !== b[i]);
  if (at < 1 || a.length !== b.length || a.some((s, i) => i > at && s !== b[i])) return;
  const list = recent(project, who);
  const under = (r: Recent) => {
    const s = segments(r.href);
    return s.length > at && a.slice(0, at + 1).every((x, i) => x === s[i]);
  };
  if (!list.some(under)) return;
  const next = list.map((r) => {
    if (!under(r)) return r;
    const s = segments(r.href);
    const q = r.href.indexOf('?');
    const href = `#/${[...b.slice(0, at + 1), ...s.slice(at + 1)].join('/')}${q < 0 ? '' : r.href.slice(q)}`;
    return { ...r, href, label: r.label === word(a[at]) ? word(b[at]) : r.label };
  });
  store(project, who).set(next.filter((r, i) => next.findIndex((x) => x.href === r.href) === i));
}

// forget drops the page kept under an address: its page said nothing is there (the object was deleted, or renamed
// somewhere else).
export function forget(project: string, href: string, who?: string): void {
  const page = pageOf(href);
  const list = recent(project, who);
  if (list.some((r) => r.href === page)) store(project, who).set(list.filter((r) => r.href !== page));
}

// forgetRecent empties the list of one person in one project and takes it out of the browser: signing out is how
// a person clears their own, and the lists other people keep on the browser, or the same person in another
// project, stay as they are. With no project it empties every list on the browser.
export function forgetRecent(project?: string, who?: string): void {
  if (project !== undefined) {
    store(project, who).set(NONE);
    try {
      localStorage.removeItem(keyOf(project, who));
    } catch {
      // A browser that blocks storage kept the list for the page only, and it is empty now.
    }
    return;
  }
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

// expire takes the pages too old to read out of every list this browser keeps, the lists of other people and
// projects too: a read only leaves them out, and this is what makes an address leave the device. A list left
// with no page goes whole, since its key holds the person's name. A list with nothing old is not written.
function expire(now: number): void {
  const keys: string[] = [];
  try {
    for (let i = 0; i < localStorage.length; i++) {
      const key = localStorage.key(i);
      if (key?.startsWith(PREFIX)) keys.push(key);
    }
  } catch {
    return; // A browser that blocks storage kept the lists for the page only: they go with the tab.
  }
  for (const key of keys) {
    const st = storeAt(key);
    const raw: unknown = st.get();
    if (!Array.isArray(raw)) continue;
    const list = sound(raw, now);
    if (list.length === raw.length) continue;
    st.set(list.length ? list : NONE);
    if (!list.length) localStorage.removeItem(key);
  }
}

// useRecent is recent for a component, redrawn when a page is viewed. Reading the list is also when the old
// pages leave the browser: when the component mounts, and again on each new day in a tab left open.
export function useRecent(project: string, who?: string): Recent[] {
  const st = store(project, who);
  const raw = useSyncExternalStore(st.subscribe, st.get);
  const day = Math.floor(Date.now() / DAY);
  useEffect(() => expire(Date.now()), [day]);
  return useMemo(() => sound(raw, Date.now()), [raw, day]);
}
