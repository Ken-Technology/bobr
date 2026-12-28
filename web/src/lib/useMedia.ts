// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useCallback, useMemo, useSyncExternalStore } from 'react';

// useMedia is whether the window matches a media query now, and follows the window as it crosses it, as
// lib/usePhone.ts follows the phone's width. A list reads it to leave out the columns its window has no room
// for. With no matchMedia it is false: every column shows.
export function useMedia(query: string): boolean {
  // One subscribe per query: React subscribes again whenever it is handed a new one.
  const subscribe = useCallback((fn: () => void) => {
    const m = window.matchMedia?.(query);
    m?.addEventListener('change', fn);
    return () => m?.removeEventListener('change', fn);
  }, [query]);
  return useSyncExternalStore(subscribe, () => window.matchMedia?.(query).matches ?? false);
}

// under is the query a window narrower than width px matches.
const under = (width: number): string => `(max-width: ${width - 1}px)`;
const NO_WIDTHS: ReadonlySet<number> = new Set();

// useUnder is which of the given widths, in px, the window is narrower than now, and follows the window as it
// crosses one: a 1279px window is under 1280 and a 1280px one is not. The shared table reads it for the columns
// that are drawn from a width (ui/DataTable.tsx, Column.from), and the columns menu to say which those are. The
// set is the same one from draw to draw until the window crosses a width. With no widths, and with no
// matchMedia, it is empty.
export function useUnder(widths: readonly number[]): ReadonlySet<number> {
  // The widths as one text, each once and in order: the listeners are added again only when a width changes.
  const key = [...new Set(widths)].sort((a, b) => a - b).join(',');
  const subscribe = useCallback((fn: () => void) => {
    const all = key ? key.split(',').map((w) => window.matchMedia?.(under(Number(w)))) : [];
    for (const m of all) m?.addEventListener('change', fn);
    return () => {
      for (const m of all) m?.removeEventListener('change', fn);
    };
  }, [key]);
  const now = useSyncExternalStore(subscribe, () => (key ? key.split(',').filter((w) => window.matchMedia?.(under(Number(w))).matches).join(',') : ''));
  return useMemo(() => (now ? new Set(now.split(',').map(Number)) : NO_WIDTHS), [now]);
}
