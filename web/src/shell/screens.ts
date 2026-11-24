// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Screens plug in without editing shared files: each folder src/screens/<name>/index.tsx exports
// screens: ScreenDef[], and the shell finds them here.
import type { ReactNode } from 'react';

export interface ScreenDef {
  path: string; // the route's first segment: "spend" for #/spend and #/spend/...
  nav?: string; // the navigation entry to highlight; defaults to path
  render: (rest: string[], query: URLSearchParams) => ReactNode;
}

const modules = import.meta.glob<{ screens?: ScreenDef[] }>('../screens/*/index.tsx', { eager: true });
const all: ScreenDef[] = Object.values(modules).flatMap((m) => m.screens ?? []);

export function findScreen(path: string): ScreenDef | undefined {
  return all.find((s) => s.path === path);
}
