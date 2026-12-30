// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Screens plug in without editing shared files: each folder src/screens/<name>/index.tsx exports
// screens: ScreenDef[], and the shell finds them here. web/src/shell/sections.ts places them: each
// tab of the sidebar's sections is a screen's path. addScreens adds a screen from outside a folder: the
// fixtures demo's kit page.
import type { ReactNode } from 'react';
import type { Route } from './route';

export interface ScreenDef {
  path: string; // the route's first segment: "spend" for #/spend; how deep the page reads past it is in ./claims.ts
  // The tab to light, a path in web/src/shell/sections.ts; defaults to path. A screen whose tab depends on the
  // address gives a function of the route: a sheet with an address of its own lights the page it stands over.
  nav?: string | ((route: Route) => string);
  // The path of the page this screen draws itself over, for a sheet with an address of its own (the quickstart
  // over Home). The shell then keeps that page as it is under the sheet: opening the sheet, and closing it, does
  // not draw the page anew, so it reads nothing again. The screen's render draws the page first, as the page's
  // own screen does, and the sheet after it. None, or undefined for a route: the screen is a page of its own.
  over?: (route: Route) => string | undefined;
  render: (rest: string[], query: URLSearchParams) => ReactNode;
}

// navOf is the tab a screen lights at a route: its nav, asked when it is a function, else the route's own path.
// With no screen (an address no screen claims) it is the path too.
export function navOf(screen: ScreenDef | undefined, route: Route): string {
  const nav = screen?.nav;
  return (typeof nav === 'function' ? nav(route) : nav) ?? route.path;
}

// pageKey is what tells one page from the next for the shell: the route's path, or the path of the page the screen
// draws itself over there.
export function pageKey(screen: ScreenDef | undefined, route: Route): string {
  return screen?.over?.(route) ?? route.path;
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
