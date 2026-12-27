// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Screens plug in without editing shared files: each folder src/screens/<name>/index.tsx exports
// screens: ScreenDef[], and the shell finds them here. web/src/shell/sections.ts places them: each
// tab of the sidebar's sections is a screen's path. addScreens adds a screen from outside a folder: the
// fixtures demo's kit page.
import type { ReactNode } from 'react';

export interface ScreenDef {
  path: string; // the route's first segment: "spend" for #/spend and #/spend/...
  nav?: string; // the tab to light, a path in web/src/shell/sections.ts; defaults to path
  render: (rest: string[], query: URLSearchParams) => ReactNode;
}

const modules = import.meta.glob<{ screens?: ScreenDef[] }>('../screens/*/index.tsx', { eager: true });
// allScreens is every folder's screens.
export const allScreens: ScreenDef[] = Object.values(modules).flatMap((m) => m.screens ?? []);

// added are screens registered at run time: the fixtures demo's kit page. They are not in allScreens, so the sidebar
// and the tests that check every screen against its sections never see them, and a folder's screen wins a path.
const added: ScreenDef[] = [];

export function addScreens(defs: ScreenDef[]): void {
  added.push(...defs);
}

export function findScreen(path: string): ScreenDef | undefined {
  return allScreens.find((s) => s.path === path) ?? added.find((s) => s.path === path);
}
