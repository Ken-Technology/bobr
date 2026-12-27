// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The theme is the class on <html>, which public/theme.js sets before the app runs: ?theme= in the
// page's query wins, then localStorage['bobr-theme'], then the device's setting. While the person has
// picked none here, the theme follows the device when its setting changes.
import { useSyncExternalStore } from 'react';

export type Theme = 'light' | 'dark';

const DEVICE_LIGHT = '(prefers-color-scheme: light)';
const listeners = new Set<() => void>();
let stopFollowing: (() => void) | undefined;

function current(): Theme {
  return document.documentElement.classList.contains('light') ? 'light' : 'dark';
}

// show switches the class. Only the theme's two words change: a class another part of the page put on <html>
// (the kit page's kit-tall) stays.
function show(t: Theme): void {
  const classes = document.documentElement.classList;
  classes.remove(t === 'light' ? 'dark' : 'light');
  classes.add(t);
}

// picked reports a theme the person chose: one the address names, or one kept in localStorage.
function picked(): boolean {
  const named = (v: string | null) => v === 'light' || v === 'dark';
  if (named(new URLSearchParams(location.search).get('theme'))) return true;
  try {
    return named(localStorage.getItem('bobr-theme'));
  } catch {
    return false;
  }
}

// followDevice switches the theme with the device's setting while none is picked. It returns its stop.
function followDevice(): () => void {
  const m = window.matchMedia?.(DEVICE_LIGHT);
  if (!m) return () => undefined;
  const onChange = () => {
    if (picked()) return;
    show(m.matches ? 'light' : 'dark');
    for (const fn of listeners) fn();
  };
  m.addEventListener('change', onChange);
  return () => m.removeEventListener('change', onChange);
}

// The device is listened to while something on the page reads the theme, once however many do. The shell reads it
// for as long as a person is signed in, and the sign-in screen's switch before that.
function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  if (listeners.size === 1) stopFollowing = followDevice();
  return () => {
    listeners.delete(fn);
    if (listeners.size === 0) {
      stopFollowing?.();
      stopFollowing = undefined;
    }
  };
}

// setTheme switches the theme, keeps it in localStorage and, when the query names a theme, rewrites it.
export function setTheme(t: Theme): void {
  show(t);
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
