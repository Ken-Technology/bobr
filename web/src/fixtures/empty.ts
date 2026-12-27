// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ?fixture=empty in the page's query, before the #, shows the demo as a project with nothing in it: every list
// answers no rows. fixtureTransport applies it to each GET it answers, so no screen's fixtures know of it, and a
// test gets it too (renderWithApp's search). A read that is not a GET, such as the analytics query, asks
// emptyDemo() itself. What a person writes in the emptied demo shows up: the transport tells emptied which rows
// of a list were written, and those stay. Two lists hold more than their own writes: the views keep the presets,
// which bobr ships, and the audit log keeps the changes of whatever was written, in any collection.

// KEPT are the reads that answer as always: the session, then what bobr ships, which a new project has before
// anyone adds anything and which its create forms pick from.
export const KEPT: readonly string[] = [
  '/healthz', '/admin/v1/me', '/admin/v1/status',
  '/admin/v1/presets', '/admin/v1/adapters', '/admin/v1/skills', '/admin/v1/thinking/levels',
];

// KEPT_NUMBERS are numbers of a list answer that say what was asked, not how much was found.
const KEPT_NUMBERS: readonly string[] = ['days'];

// SETTINGS is the one object that holds lists two pages draw: the project's channels and exporters, each a map
// by name under spec.observability.
const SETTINGS = '/admin/v1/objects/settings/project';
const SETTINGS_LISTS: readonly string[] = ['channels', 'exporters'];

// The ledger is the one list nobody writes: a call lands when a key sends one. So under the ledger's path (the
// list, and one call with its attempts) a row stays when a key made in this emptied demo sent it: the row is kept
// by its caller, against what was written under KEYS. Without this the quickstart's wait for the first call of the
// key it just made would never end here.
const CALLS = '/admin/v1/calls';
const KEYS = '/admin/v1/keys';
const inLedger = (path: string) => path === CALLS || path.startsWith(`${CALLS}/`) || path.startsWith(`${CALLS}?`);

// The views list bobr's presets before anything a person saved: the rows with no updated_at, which a new project
// has. So they stay, and the Analytics views menu of the emptied demo is the one a new project shows.
const VIEWS = '/admin/v1/views';
const shipped = (row: unknown): boolean => isObject(row) && !('updated_at' in row);

// The audit log lists the changes of every kind. A write answers its change, which this demo's log then holds,
// so the log keeps a change by the name it changed, against what was written in any collection: the History tab
// of a thing just made shows that it was made.
const CHANGES = '/admin/v1/changes';
const pathOf = (path: string) => path.split('?')[0];

// writtenAt is the collection whose writes say which rows a GET of path keeps: its own, or the keys for the ledger.
export function writtenAt(path: string): string {
  return inLedger(path) ? KEYS : path;
}

// everywhere reports whether a GET of path keeps its rows by what was written in every collection, not one: the
// audit log.
export function everywhere(path: string): boolean {
  return pathOf(path) === CHANGES;
}

// emptyDemo reports whether the page's query holds fixture=empty.
export function emptyDemo(): boolean {
  return new URLSearchParams(location.search).get('fixture') === 'empty';
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
const holdsList = (v: Record<string, unknown>) => Object.values(v).some(Array.isArray);

// isEnvelope reports whether the value v of key k of an answer wraps a list. An object's spec never does.
function isEnvelope(k: string, v: unknown): v is Record<string, unknown> {
  return k !== 'spec' && isObject(v) && holdsList(v);
}

// namesOf is what a row goes by: its name and its id, or the row itself when it is a name.
export function namesOf(row: unknown): string[] {
  if (typeof row === 'string') return [row];
  if (!isObject(row)) return [];
  return [row.name, row.id].filter((v) => typeof v === 'string' || typeof v === 'number').map(String);
}

// callerOf is what a row of the ledger is kept by: the key that sent the call.
const callerOf = (row: unknown): string[] => (isObject(row) && typeof row.caller === 'string' ? [row.caller] : []);

// changedOf is what a row of the audit log is kept by: the name of what it changed. Its id is a number of the
// log's own, which a key or a run of that number has nothing to do with.
const changedOf = (row: unknown): string[] => (isObject(row) && typeof row.name === 'string' ? [row.name] : []);

// isOne reports whether an answer is one object of the registry: its kind, its name and its spec. It may hold
// lists beside the spec (its former names), and is still one thing.
const isOne = (v: Record<string, unknown>) => typeof v.kind === 'string' && typeof v.name === 'string' && isObject(v.spec);

// zeroed is what stands beside an empty list: every list in v emptied and every number 0, at any depth.
function zeroed(v: unknown): unknown {
  if (Array.isArray(v)) return [];
  if (typeof v === 'number') return 0;
  if (isObject(v)) return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, zeroed(x)]));
  return v;
}

// withoutLists is the project settings with no channel and no exporter, and everything else as it is.
function withoutLists(body: unknown): unknown {
  const spec = isObject(body) ? body.spec : undefined;
  const observability = isObject(spec) ? spec.observability : undefined;
  if (!isObject(body) || !isObject(spec) || !isObject(observability)) return body;
  const lists = Object.fromEntries(SETTINGS_LISTS.filter((k) => k in observability).map((k) => [k, {}]));
  return { ...body, spec: { ...spec, observability: { ...observability, ...lists } } };
}

// emptied is the answer of GET path with no rows. An array is empty. An object that holds a list at its top
// level, or in an object one level down (an envelope: { data: { rows: [] } }), is a list answer: its lists are
// empty, its numbers 0 (a KEPT_NUMBERS key aside), its next cursor '', an envelope in it the same, and the other
// objects beside the list zeroed. Anything else is one thing, and stays, a list in its spec included: so does
// every path of KEPT, and an answer with a kind, a name and a spec, which is one object whatever lists it holds
// beside its spec. The project settings are one thing whose channels and exporters are emptied. The views keep
// their presets.
//
// written, when given, are the names and ids a person wrote in this list's collection: a list then holds its
// rows that go by one of them, and the settings answer as written. For a path of the ledger they are the names
// and ids written under the keys (writtenAt), and a row goes by its caller. For the audit log they are what was
// written in every collection (everywhere), and a row goes by the name it changed.
export function emptied(path: string, body: unknown, written?: ReadonlySet<string>): unknown {
  if (KEPT.includes(path)) return body;
  if (path === SETTINGS) return written ? body : withoutLists(body);
  const goesBy = inLedger(path) ? callerOf : everywhere(path) ? changedOf : namesOf;
  const stays = pathOf(path) === VIEWS ? shipped : () => false;
  const list = (rows: unknown[]) => rows.filter((row) => stays(row) || (written !== undefined && goesBy(row).some((name) => written.has(name))));
  const answer = (o: Record<string, unknown>, top: boolean): Record<string, unknown> => Object.fromEntries(Object.entries(o).map(([k, v]) => {
    if (Array.isArray(v)) return [k, list(v)];
    if (typeof v === 'number') return [k, KEPT_NUMBERS.includes(k) ? v : 0];
    if (typeof v === 'string') return [k, k.startsWith('next') ? '' : v];
    return [k, top && isEnvelope(k, v) ? answer(v, false) : zeroed(v)];
  }));
  if (Array.isArray(body)) return list(body);
  if (!isObject(body) || isOne(body) || !(holdsList(body) || Object.entries(body).some(([k, v]) => isEnvelope(k, v)))) return body;
  return answer(body, true);
}
