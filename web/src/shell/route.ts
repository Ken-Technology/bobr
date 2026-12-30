// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Routing by hash: #/calls/abc?status=error is path "calls", rest ["abc"], query status=error.
// An empty hash is #/home.
import { useMemo, useSyncExternalStore } from 'react';

export interface Route { path: string; rest: string[]; query: URLSearchParams }

function decode(s: string): string {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}

export function parseHash(hash: string): Route {
  const h = hash.replace(/^#\/?/, '');
  const q = h.indexOf('?');
  const segments = (q < 0 ? h : h.slice(0, q)).split('/').filter(Boolean).map(decode);
  return { path: segments[0] ?? 'home', rest: segments.slice(1), query: new URLSearchParams(q < 0 ? '' : h.slice(q + 1)) };
}

// A guard can hold a change of the address back, such as an editor with unsaved changes asking first.
// It gets the new address; true holds it: the address goes back to where it was and no screen hears
// of the change.
type Guard = (to: string) => boolean;
const guards: Guard[] = [];

// guardNavigation adds a guard and returns what lifts it. Guards stack: the newest one (an editor opened
// from another editor) is the one asked, and lifting a guard removes only that one, so an outer editor
// with unsaved changes keeps asking after an inner one closes.
export function guardNavigation(g: Guard): () => void {
  guards.push(g);
  return () => {
    const i = guards.lastIndexOf(g);
    if (i >= 0) guards.splice(i, 1);
    // A change held back for this guard cannot be let through any more (see "Leave" below).
    refused = null;
  };
}

// Each entry of the tab's history the app has been on carries a stamp in history.state: an id and its
// place in the history (pos, counted from the first entry the app stamped). Screens that rewrite the
// address keep it (history.replaceState(history.state, ...)). The stamps tell Back and Forward from a
// new address, so a change a guard holds back is undone by moving back to the entry the app was on,
// and the history after "Stay" has the entries it had before. A move back goes one step at a time until
// it reaches the entry it looks for, so a place that reads one too far costs nothing.
const KEY = 'bobrEntry';
interface Stamp { id: string; pos: number }

function stampOf(state: unknown): Stamp | undefined {
  const s = state && typeof state === 'object' ? (state as Record<string, unknown>)[KEY] : undefined;
  return s && typeof s === 'object' && typeof (s as Stamp).id === 'string' && typeof (s as Stamp).pos === 'number' ? s as Stamp : undefined;
}

let ids = 0;

// stampHere puts the stamp on the entry the tab is on (a new one when s is a place), and url in its address.
function stampHere(s: Stamp | number, url?: string): Stamp {
  const at = typeof s === 'number' ? { id: `${Date.now().toString(36)}-${++ids}`, pos: s } : s;
  const state: unknown = history.state;
  history.replaceState({ ...(state && typeof state === 'object' ? state : {}), [KEY]: at }, '', url);
  return at;
}

// An address replaced in place (a screen's location.replace) has no stamp, as a new entry has, and nor
// has an entry from before the app stamped them. The Navigation API, which every current browser has,
// tells them apart, and counts every move exactly: steps says how many steps the tab moved from the
// entry the app is on, 0 for an address replaced in place (the entry keeps its key). Without it (jsdom,
// an older browser) the stamps count the steps, and an entry with no stamp counts as a new one, unless
// the tab left the entry the app took last, the history did not grow and the address is the one of the
// entry before: then Back went to it. There, a held-back address a guard then lets through counts as
// replaced in place: every screen's "Leave the page" sends it with location.replace.
type Nav = { currentEntry: { key: string; index: number } | null; entries(): { key: string }[] };
const nav = (window as unknown as { navigation?: Nav }).navigation;

function steps(e: HashChangeEvent, s: Stamp | undefined): number {
  const now = nav?.currentEntry;
  const from = now && hereKey !== undefined ? nav!.entries().findIndex((x) => x.key === hereKey) : -1;
  if (now && from >= 0) return now.key === hereKey ? 0 : now.index - from;
  if (s) return s.pos - here.pos;
  return e.oldURL === hereURL && history.length <= size && e.newURL === before ? -1 : 1;
}

// here is the entry the app is on, hereKey its key and hereURL its address when the app took it, before
// the address of the entry before it when known, and size the length of the history then. refused is
// the last change a guard held back: its address, the entry that holds it (the new one, or the one Back
// or Forward went to) and the steps to it. walk is a move this module makes through the history, one
// step at a time: to the entry to, whose address is url, at most left more steps.
let here = stampOf(history.state) ?? stampHere(0);
let hereKey = nav?.currentEntry?.key;
let hereURL = location.href;
let before: string | undefined;
let size = history.length;
let refused: { to: string; at: Stamp; steps: number } | null = null;
let walk: { to: Stamp; url: string; step: 1 | -1; left: number } | null = null;

function settle(s: Stamp, prev?: string): void {
  if (s.id !== here.id) before = prev;
  here = s;
  hereKey = nav?.currentEntry?.key;
  hereURL = location.href;
  size = history.length;
}

// seen is the address screens drew last. While held, they keep drawing it: from the moment the address
// changes (popstate, which a browser fires at once) until a guard has answered, and while a walk puts the
// history back. Without it a screen that draws in between (a list that loads, a timer) would draw the next
// page before the guard is asked, and lose the editor it asks for.
let seen = location.hash;
let held = false;

const listeners = new Set<() => void>();

function draw(): void {
  held = false;
  for (const fn of listeners) fn();
}

// go walks d steps (not 0) to the entry to, whose address is url.
function go(to: Stamp, url: string, d: number): void {
  walk = { to, url, step: d < 0 ? -1 : 1, left: Math.abs(d) - 1 };
  held = true;
  step(walk.step);
}

// Without the Navigation API the steps are a guess, and a walk can head for an entry that is not there:
// a guard let through, as a new entry, the address it held back last, which the guess takes for "Leave
// the page". No step lands then, so after STUCK_MS the walk ends where it is, with the address it went
// for, and the app does not stop following the address. With the API every step lands.
const STUCK_MS = 500;
let stuck: ReturnType<typeof setTimeout> | undefined;

function step(d: 1 | -1): void {
  clearTimeout(stuck);
  if (!nav) {
    stuck = setTimeout(() => {
      const w = walk;
      if (!w) return;
      walk = null;
      settle(stampHere(w.to, w.url));
      draw();
    }, STUCK_MS);
  }
  history.go(d);
}

// The app has one popstate and one hashchange listener, added when this module loads, before any screen
// draws. A browser calls a window's listeners in the order they were added and draws the renders one
// queued before it calls the next, so a guard asked from a later listener would find its page already
// gone. They listen in the capture phase so jsdom, which calls capture listeners first, calls them first
// too. A browser fires popstate as the address changes (Back, Forward, a link, location.hash or
// location.replace) and hashchange later, as a task of its own; jsdom fires both in one task.
window.addEventListener('popstate', () => {
  // The Back closeSheet asked for has landed, or was held back: the next close is asked anew.
  leaving = 0;
  if (walk) {
    clearTimeout(stuck);
    // A step of a walk landed: on the entry it looks for, or, after as many steps as it had, where it
    // can (a place that read too far). An entry with no stamp and another address is one made while the
    // walk ran, such as "Leave the page" pressed at once: the walk ends there.
    const s = stampOf(history.state);
    const there = s ? s.id === walk.to.id : location.href === walk.url;
    if (!there && walk.left > 0) {
      walk.left--;
      step(walk.step);
      return;
    }
    if (there || s) {
      settle(s ?? stampHere(walk.to));
      walk = null;
      return draw();
    }
    walk = null;
    held = false;
    if (refused && location.href === refused.to) {
      // "Leave the page" put the held-back address in place of itself, before the walk got back.
      settle(stampHere(refused.at));
      refused = null;
      return draw();
    }
  }
  if (guards.length && location.hash !== seen) held = true;
  // Back or Forward between two entries with one address (a sheet closed in place, then Back to the list it was
  // opened from) fires no hashchange. The app takes the entry the tab is on here, so the next move is counted
  // from it; the screens drew this address already.
  const s = stampOf(history.state);
  if (!walk && s && s.id !== here.id && location.href === hereURL) settle(s);
}, true);

window.addEventListener('hashchange', (e) => {
  // A step of a walk: popstate takes it.
  if (walk) return;
  const stamp = stampOf(history.state);
  // The end of a walk: popstate has settled on this entry already.
  if (stamp?.id === here.id && location.href === hereURL) return draw();
  // An address replaced in place (location.replace) keeps the state of the entry it replaced in WebKit,
  // stamp and all, and has none in Chromium and Firefox: either way it has no stamp of its own.
  const s = stamp?.id === here.id ? undefined : stamp;
  const d = steps(e, s);
  const guard = guards.at(-1);
  if (guard?.(e.newURL)) {
    refused = null;
    // Held back. Replaced in place, the entry gets its address back. Otherwise the walk goes back to the
    // entry the app was on: one step back from a new entry (a link, navigate), the other way from Back or
    // Forward. Either way the history has the entries it had.
    if (d === 0) {
      stampHere(here, e.oldURL);
      return draw();
    }
    const at = s ?? stampHere(here.pos + d);
    refused = { to: e.newURL, at, steps: d };
    go(here, e.oldURL, -d);
    return;
  }
  if (guard && !s && refused?.to === e.newURL && (d === 0 || !nav)) {
    // "Leave the page" after a held-back change: the screen puts that address in place of the entry the
    // app is on (location.replace). The entry gets its address back, and the move the person made is
    // made instead, so the history reads as if the guard had let it through.
    const r = refused;
    refused = null;
    stampHere(here, e.oldURL);
    go(r.at, r.to, r.steps);
    return;
  }
  refused = null;
  settle(s ?? stampHere(here.pos + d), d === 1 ? e.oldURL : undefined);
  draw();
}, true);

function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}

function snapshot(): string {
  if (!held) seen = location.hash;
  return seen;
}

export function useRoute(): Route {
  const hash = useSyncExternalStore(subscribe, snapshot);
  return useMemo(() => parseHash(hash), [hash]);
}

// navigate goes to to, a "#/..." link. While a guard is up, screens keep the page they drew from here on,
// as popstate has it: a browser fires popstate inside the assignment, but where it comes a task later
// (jsdom) a caller that also changes its own state would draw the next page before the guard is asked.
export function navigate(to: string): void {
  location.hash = to;
  if (guards.length && location.hash !== seen) held = true;
}

// replaceHash goes to to without a new history entry, so Back skips the address it replaces. It is the
// app's own move (an old address sent to its new place), not the person's: the entry the app is on
// keeps its stamp and takes the new address, no guard is asked, and screens draw it at once. how.renamed
// says to is the same object under the name it has now (its page renamed it, or was opened under a former
// name): only the page knows that, since a peek stepping to the next object replaces its address the same way.
export function replaceHash(to: string, how?: { renamed?: boolean }): void {
  const from = location.hash;
  settle(stampHere(here, to));
  for (const fn of [...replaced]) fn(from, to, how?.renamed === true);
  draw();
}

// onReplaced hears each address replaceHash put in place of another, before screens draw it, and whether the page
// said the object was renamed: only then can what was kept under the old address (a page viewed lately) follow
// it. It answers what stops the listening.
const replaced = new Set<(from: string, to: string, renamed: boolean) => void>();
export function onReplaced(fn: (from: string, to: string, renamed: boolean) => void): () => void {
  replaced.add(fn);
  return () => {
    replaced.delete(fn);
  };
}

// goBack closes a page that stands over the one the person came from, such as a sheet with an address of its own:
// it goes back to that entry, so the person is where they opened it and the history is as it was before. An entry
// the app stamped after its first has one of the app's before it. Without one (the address was opened from
// outside, or in a new tab), it goes to fallback, a "#/..." link.
export function goBack(fallback: string): void {
  const s = stampOf(history.state);
  if (s && s.pos > 0) history.back();
  else navigate(fallback);
}

// cameFrom is the address of the entry before the one the app is on, when a link or navigate made that entry: where
// a page with an address of its own (the quickstart's sheet) was opened from. Back, Forward and a reload leave none,
// and so does an entry the app has not taken as its own.
export const cameFrom = (): string | undefined => (stampOf(history.state)?.id === here.id ? before : undefined);

// sameAddress says two "#/..." addresses are one page with one query: the order of the query's parts and the way a
// character is escaped do not make them two.
function sameAddress(a: string, b: string): boolean {
  const parts = (hash: string) => {
    const r = parseHash(hash);
    return JSON.stringify([r.path, r.rest, [...r.query.entries()].map(([k, v]) => `${k}=${v}`).sort()]);
  };
  return parts(a) === parts(b);
}

// leaving is when closeSheet asked the browser to go back, while that move has not landed yet: 0 once it has. A
// Back lands within a task; one that has not after STUCK_MS never will, and must not hold every later close.
let leaving = 0;

// closeSheet closes a sheet that lives in the address ("#/budgets?new" over "#/budgets"): to is the address without
// the sheet, the page under it. When the app itself opened the sheet from to (cameFrom says so: a link or navigate
// made this entry from that address), it goes back, so the history is as it was before the sheet opened and one Back
// leaves the page. When the sheet was opened another way (a link from another page, the address alone, a reload,
// Back or Forward), nothing says the entry before is the page under it, so to takes the place of the sheet's address
// and Back skips the sheet. The move back is the person's own, so a guard is asked about it as about any move; the
// address put in place is the app's and asks none (replaceHash). The Back lands a moment later: a second call before
// it has landed does nothing, so two closes of one sheet never go back twice.
export function closeSheet(to: string): void {
  if (leaving && Date.now() - leaving < STUCK_MS) return;
  leaving = 0;
  const from = cameFrom();
  if (from !== undefined && sameAddress(new URL(from, location.href).hash, to)) {
    leaving = Date.now();
    history.back();
  } else replaceHash(to);
}

// href is the link to a path: href('operations', 'support.reply') is "#/operations/support.reply".
export function href(...segments: string[]): string {
  return '#/' + segments.map(encodeURIComponent).join('/');
}
