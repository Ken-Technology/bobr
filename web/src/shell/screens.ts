// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Screens plug in without editing shared files: each folder src/screens/<name>/index.tsx exports
// screens: ScreenDef[] and its sidebar lines nav: NavEntry[], and the shell finds them here.
import type { ReactNode } from 'react';
import type { Role4Key } from '../api/types';
import type { IconName } from '../ui/icons';

export interface ScreenDef {
  path: string; // the route's first segment: "spend" for #/spend and #/spend/...
  nav?: string; // the navigation entry to highlight; defaults to path
  render: (rest: string[], query: URLSearchParams) => ReactNode;
}

// NavEntry is one line in the sidebar. A screen folder's index.tsx exports nav: NavEntry[]
// next to screens; the shell sorts every folder's entries by order. docs/web.md holds the table
// of the orders taken so far: take your number from it; add a row only for an entry the table lacks.
export interface NavEntry {
  path: string; // the section it opens: #/<path>; a screen with this path must exist
  label: string; // the text in the sidebar
  icon: IconName; // from web/src/ui/icons.ts
  order: number; // its place in the sidebar, smallest first; unique across the app
  bar?: boolean; // also on the phone's bottom bar; at most four entries set it
  role?: Role4Key; // the lowest role that sees the entry, as the API's role check for the screen's reads; absent is every role
}

const modules = import.meta.glob<{ screens?: ScreenDef[]; nav?: NavEntry[] }>('../screens/*/index.tsx', { eager: true });
// allScreens is every folder's screens.
export const allScreens: ScreenDef[] = Object.values(modules).flatMap((m) => m.screens ?? []);

// navEntries is every folder's entries, sorted by order.
export const navEntries: NavEntry[] = Object.values(modules)
  .flatMap((m) => m.nav ?? [])
  .sort((a, b) => a.order - b.order);

export function findScreen(path: string): ScreenDef | undefined {
  return allScreens.find((s) => s.path === path);
}
