// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Routing by hash: #/calls/abc?status=error is path "calls", rest ["abc"], query status=error.
// An empty hash is #/spend.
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
  return { path: segments[0] ?? 'spend', rest: segments.slice(1), query: new URLSearchParams(q < 0 ? '' : h.slice(q + 1)) };
}

function subscribe(fn: () => void): () => void {
  window.addEventListener('hashchange', fn);
  return () => window.removeEventListener('hashchange', fn);
}

export function useRoute(): Route {
  const hash = useSyncExternalStore(subscribe, () => location.hash);
  return useMemo(() => parseHash(hash), [hash]);
}

// navigate goes to to, a "#/..." link.
export function navigate(to: string): void {
  location.hash = to;
}

// replaceHash goes to to without a new history entry, so Back skips the address it replaces.
export function replaceHash(to: string): void {
  history.replaceState(history.state, '', to);
  window.dispatchEvent(new HashChangeEvent('hashchange'));
}

// href is the link to a path: href('operations', 'support.reply') is "#/operations/support.reply".
export function href(...segments: string[]): string {
  return '#/' + segments.map(encodeURIComponent).join('/');
}
