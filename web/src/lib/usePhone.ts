// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useSyncExternalStore } from 'react';

// PHONE is the phone breakpoint, the same width the screens' CSS uses.
export const PHONE = '(max-width: 767px)';

// usePhone is true on a phone's width, and follows the window as it crosses the breakpoint. With no
// matchMedia it is false.
export function usePhone(): boolean {
  return useSyncExternalStore(
    (fn) => {
      const m = window.matchMedia?.(PHONE);
      m?.addEventListener('change', fn);
      return () => m?.removeEventListener('change', fn);
    },
    () => window.matchMedia?.(PHONE).matches ?? false,
  );
}
