// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { act } from '@testing-library/react';
import { vi } from 'vitest';

// windowOf stands a window that many pixels wide in for the browser's, for what asks by media query: a
// (max-width: Npx) query matches while the width is no more than N, so the phone's query does under 768px and a
// column drawn from 1280px (ui/DataTable.tsx, Column.from) is left out at 1279. resize changes the width and tells
// the listeners, as a browser does. listeners are the ones listening now and adds how many were ever added. A test
// that calls it ends with vi.unstubAllGlobals().
export function windowOf(width: number): { state: { width: number; listeners: Set<() => void>; adds: number }; resize(next: number): void } {
  const state = { width, listeners: new Set<() => void>(), adds: 0 };
  vi.stubGlobal('matchMedia', (query: string) => ({
    media: query,
    get matches() {
      const max = /^\(max-width: (\d+)px\)$/.exec(query);
      return max ? state.width <= Number(max[1]) : false;
    },
    addEventListener: (_: string, fn: () => void) => {
      state.adds++;
      state.listeners.add(fn);
    },
    removeEventListener: (_: string, fn: () => void) => state.listeners.delete(fn),
  }));
  return {
    state,
    resize(next: number) {
      state.width = next;
      act(() => state.listeners.forEach((fn) => fn()));
    },
  };
}
