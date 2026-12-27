// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the person viewed last, for the palette: localStorage['bobr-recent:<project>'], eight pages
// { href, label, at }, newest first, each address once.
import { useMemo, useSyncExternalStore } from 'react';
import { type Stored, stored } from '../lib/stored';

export interface Recent { href: string; label: string; at: number }

const MAX = 8;
const NONE: Recent[] = [];
const stores = new Map<string, Stored<Recent[]>>();

function store(project: string): Stored<Recent[]> {
  let st = stores.get(project);
  if (!st) {
    st = stored<Recent[]>(`bobr-recent:${project}`, NONE);
    stores.set(project, st);
  }
  return st;
}

// sound keeps what this file wrote: another version of the app, or a person, may have left anything there.
function sound(list: unknown): Recent[] {
  if (!Array.isArray(list)) return NONE;
  return list
    .filter((r): r is Recent => typeof r === 'object' && r !== null
      && typeof (r as Recent).href === 'string' && typeof (r as Recent).label === 'string' && typeof (r as Recent).at === 'number')
    .slice(0, MAX);
}

// recent is the project's pages, newest first.
export function recent(project: string): Recent[] {
  return sound(store(project).get());
}

// remember puts a page first. The page already first is left as it is, so a header that reports itself on
// every draw writes once.
export function remember(project: string, v: { href: string; label: string }, now: number = Date.now()): void {
  const label = v.label.trim();
  if (!label || !v.href.startsWith('#/')) return;
  const list = recent(project);
  if (list[0]?.href === v.href && list[0].label === label) return;
  store(project).set([{ href: v.href, label, at: now }, ...list.filter((r) => r.href !== v.href)].slice(0, MAX));
}

// useRecent is recent for a component, redrawn when a page is viewed.
export function useRecent(project: string): Recent[] {
  const st = store(project);
  const raw = useSyncExternalStore(st.subscribe, st.get);
  return useMemo(() => sound(raw), [raw]);
}
