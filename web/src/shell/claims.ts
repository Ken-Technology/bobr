// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What of an address a page reads. The shell finds a page by the address's first word (screens.ts) and hands it
// the rest. A page with no rule here reads none of it: #/spend/x is no page, and nor is #/settings/general/extra.
// The shell draws its page for an unknown address there ("Nothing here"), once, for every page: drawn at an
// address it does not read, a page would open a sheet that address asks for (?new) and could not close it, and
// two addresses would show one thing.
import { allScreens, type ScreenDef } from './screens';

// A Claim is how much of the rest a page reads: at most that many segments, or the rests it reads.
type Claim = number | ((rest: string[]) => boolean);

// tabs is an object's page with tabs: the object's name, then one of the tab's words. The first tab is also the
// page's own address.
const tabs = (...words: string[]): Claim => (rest) => rest.length <= 1 || (rest.length === 2 && words.includes(rest[1]));

// DEEP are the pages that read more than their first word, on purpose. claims.test.tsx lists each with the
// addresses it has: a page that gets a deeper address is added here and there.
export const DEEP: Record<string, Claim> = {
  // An object's page, or its peek beside the list: the object's name. A name that holds a slash is one segment
  // (href encodes it).
  alerts: 1, batch: 1, budget: 1, cache: 1, calls: 1, dashboards: 1, datasets: 1, families: 1, judges: 1, labels: 1, models: 1,
  'prompt-edit': 1, prompts: 1, 'prompt-variables': 1, tenants: 1, vendors: 1,
  // An object's page with tabs.
  agents: tabs('overview', 'traces', 'access'),
  operations: tabs('route', 'changes'),
  experiments: tabs('history'),
  // A section's own tabs.
  observability: (rest) => rest.length === 0 || (rest.length === 1 && ['exporters', 'ingest'].includes(rest[0])),
  // The traces, the sessions and the users, each a list and one's page; a trace's page is under t.
  traces: (rest) => rest.length === 0 || (rest.length <= 2 && (rest[0] === 'sessions' || rest[0] === 'users')) || (rest.length === 2 && rest[0] === 't'),
  // An eval run's page.
  evals: (rest) => rest.length === 0 || (rest.length === 2 && rest[0] === 'runs'),
  // A row named by three words: the operation, its variant and the vendor.
  'prompt-cache': 3,
  // A catalog model's id holds slashes (acme/swift-4), written as they are.
  catalog: Infinity,
};

// claimed says whether screen reads all of rest, the address after its first word. A screen added at run time
// (the fixtures demo's kit page) is held to no rule: it is no page of the app.
export function claimed(screen: ScreenDef, rest: string[]): boolean {
  if (!allScreens.includes(screen)) return true;
  const claim = Object.hasOwn(DEEP, screen.path) ? DEEP[screen.path] : 0;
  return typeof claim === 'number' ? rest.length <= claim : claim(rest);
}
