// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// stored keeps one small value in localStorage under a key, as JSON. Every reader of the key in the page stays in
// step: set tells each subscriber, and so does a change made in another tab. A browser that blocks storage keeps the
// value for the page only. get returns the same value until the key changes, so it can feed useSyncExternalStore.
// The first fallback given for a key is the one every reader of that key gets.
import { useMemo, useSyncExternalStore } from 'react';

export interface Stored<T> { get(): T; set(v: T): void; subscribe(fn: () => void): () => void }

const subs = new Map<string, Set<() => void>>();
// parsed is each key's value as last read, beside the text it was read from.
const parsed = new Map<string, { raw: string | null; value: unknown }>();
// memory stands in for a storage the browser blocks: it holds the keys whose last write the storage refused.
const memory = new Map<string, string>();

function read(key: string): string | null {
  const kept = memory.get(key);
  if (kept !== undefined) return kept;
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

// tell calls the subscribers of key, or everyone's when key is null.
function tell(key: string | null): void {
  for (const [k, fns] of subs) {
    if (key === null || k === key) for (const fn of [...fns]) fn();
  }
}

let listening = false;
function listen(): void {
  if (listening || typeof window === 'undefined') return;
  listening = true;
  // Another tab changed a key; its key is null when that tab cleared the storage.
  window.addEventListener('storage', (e) => tell(e.key));
}

export function stored<T>(key: string, fallback: T): Stored<T> {
  return {
    get() {
      const raw = read(key);
      const hit = parsed.get(key);
      if (hit && hit.raw === raw) return hit.value as T;
      let value = fallback;
      if (raw !== null) {
        try {
          value = JSON.parse(raw) as T;
        } catch {
          value = fallback; // not JSON: not a value this function wrote
        }
      }
      parsed.set(key, { raw, value });
      return value;
    },
    set(v) {
      const raw = JSON.stringify(v);
      try {
        localStorage.setItem(key, raw);
        memory.delete(key);
      } catch {
        memory.set(key, raw);
      }
      parsed.set(key, { raw, value: v });
      tell(key);
    },
    subscribe(fn) {
      listen();
      const fns = subs.get(key) ?? new Set<() => void>();
      subs.set(key, fns);
      fns.add(fn);
      return () => {
        fns.delete(fn);
      };
    },
  };
}

// useStored is stored for a component: the value, and a function that sets it for every mount that reads the key.
export function useStored<T>(key: string, fallback: T): [T, (v: T) => void] {
  // The fallback is read once per key: a caller may pass a new [] each time it draws.
  const s = useMemo(() => stored(key, fallback), [key]);
  return [useSyncExternalStore(s.subscribe, s.get), s.set];
}
