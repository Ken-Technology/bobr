// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useSyncExternalStore } from 'react';

// PHONE is the phone breakpoint, the same width the screens' CSS uses.
export const PHONE = '(max-width: 767px)';

// subscribe and snapshot live out here: React subscribes again whenever it gets a new subscribe, so
// one made inside usePhone would add the listener again on each draw.
function subscribe(fn: () => void): () => void {
  const m = window.matchMedia?.(PHONE);
  m?.addEventListener('change', fn);
  return () => m?.removeEventListener('change', fn);
}
const snapshot = () => window.matchMedia?.(PHONE).matches ?? false;

// usePhone is true on a phone's width, and follows the window as it crosses the breakpoint. With no
// matchMedia it is false.
export function usePhone(): boolean {
  return useSyncExternalStore(subscribe, snapshot);
}
