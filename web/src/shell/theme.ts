// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The theme is the class on <html>, which public/theme.js sets before the app runs: ?theme= in the
// page's query wins, then localStorage['bobr-theme'], then dark.
import { useSyncExternalStore } from 'react';

export type Theme = 'light' | 'dark';

const listeners = new Set<() => void>();

function current(): Theme {
  return document.documentElement.classList.contains('light') ? 'light' : 'dark';
}

function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}

// setTheme switches the theme, keeps it in localStorage and, when the query names a theme, rewrites it.
export function setTheme(t: Theme): void {
  document.documentElement.className = t;
  try {
    localStorage.setItem('bobr-theme', t);
  } catch {
    // The theme lasts for this page only.
  }
  const url = new URL(location.href);
  if (url.searchParams.has('theme')) {
    url.searchParams.set('theme', t);
    history.replaceState(history.state, '', url.href);
  }
  for (const fn of listeners) fn();
}

export function useTheme(): [Theme, (t: Theme) => void] {
  return [useSyncExternalStore(subscribe, current), setTheme];
}
