// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ?fixture=empty in the page's query, before the #, shows the demo as a project with nothing in it: every list
// answers no rows. fixtureTransport applies it to each GET it answers, so no screen's fixtures know of it, and a
// test gets it too (renderWithApp's search). A read that is not a GET, such as the analytics query, asks
// emptyDemo() itself.

// KEPT are the reads that answer as always: the session, then what bobr ships, which a new project has before
// anyone adds anything and which its create forms pick from.
export const KEPT: readonly string[] = [
  '/healthz', '/admin/v1/me', '/admin/v1/status',
  '/admin/v1/presets', '/admin/v1/adapters', '/admin/v1/skills', '/admin/v1/thinking/levels',
];

// KEPT_NUMBERS are top-level numbers that say what was asked, not how much was found.
const KEPT_NUMBERS: readonly string[] = ['days'];

// emptyDemo reports whether the page's query holds fixture=empty.
export function emptyDemo(): boolean {
  return new URLSearchParams(location.search).get('fixture') === 'empty';
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);

// zeroed is what stands beside an empty list: every list in v emptied and every number 0, at any depth.
function zeroed(v: unknown): unknown {
  if (Array.isArray(v)) return [];
  if (typeof v === 'number') return 0;
  if (isObject(v)) return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, zeroed(x)]));
  return v;
}

// emptied is the answer of GET path with no rows. An array is empty. An object that holds a list at its top level
// is a list answer: its lists are empty, its numbers 0 (a KEPT_NUMBERS key aside), its next cursor '', and the
// objects beside the list zeroed. Anything else is one thing, and stays: so does every path of KEPT.
export function emptied(path: string, body: unknown): unknown {
  if (KEPT.includes(path)) return body;
  if (Array.isArray(body)) return [];
  if (!isObject(body) || !Object.values(body).some(Array.isArray)) return body;
  return Object.fromEntries(Object.entries(body).map(([k, v]) => {
    if (typeof v === 'number') return [k, KEPT_NUMBERS.includes(k) ? v : 0];
    if (typeof v === 'string') return [k, k.startsWith('next') ? '' : v];
    return [k, zeroed(v)];
  }));
}
