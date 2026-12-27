// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useCallback, useSyncExternalStore } from 'react';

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
