// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Registry objects: a kind's list (one request for every caller on a page), a write and a delete with an
// optional note, the dry run and the version they were read at, and the words a change shows in.
import { useCallback, useSyncExternalStore } from 'react';
import { api, type Query } from '../api/client';
import type { ApiObject, NoChange, ObjectKind, Role4Key, WriteResult } from '../api/types';
import { count } from './format';
import { lookup } from './lookup';

const listPath = (kind: ObjectKind) => `/admin/v1/objects/${kind}`;
const objectPath = (kind: ObjectKind, name: string) => `${listPath(kind)}/${encodeURIComponent(name)}`;

export interface Shared<T> { data?: T; error?: unknown; loading: boolean }
export type ObjectList = Shared<ApiObject[]>;

// A GET's answer while a page reads it: users counts the callers, seq drops the answer of an older read.
interface Entry { path: string; query?: Query; list: Shared<unknown>; users: number; seq: number; listeners: Set<() => void> }

const entries = new Map<string, Entry>();
const LOADING: Shared<never> = { loading: true };
const keyOf = (path: string, query?: Query) => JSON.stringify([path, query ?? {}]);

function publish(e: Entry, list: Shared<unknown>): void {
  e.list = list;
  for (const fn of [...e.listeners]) fn();
}

// load reads the entry's path, keeping what the entry has until the answer comes.
function load(key: string, e: Entry): void {
  const seq = ++e.seq;
  publish(e, { ...e.list, error: undefined, loading: true });
  const live = () => entries.get(key) === e && e.seq === seq;
  api.get<unknown>(e.path, e.query).then(
    (data) => live() && publish(e, { data, loading: false }),
    (error: unknown) => live() && publish(e, { data: e.list.data, error, loading: false }),
  );
}

// reloadKind reads a kind's list again when a page holds it, after a write of that kind.
function reloadKind(kind: ObjectKind): void {
  const key = keyOf(listPath(kind));
  const e = entries.get(key);
  if (e) load(key, e);
}

// reloadKinds reads each kind's shared list again, after a change set wrote objects of those kinds.
export function reloadKinds(kinds: Iterable<string>): void {
  for (const k of new Set(kinds)) reloadKind(k as ObjectKind);
}

// useSharedGet reads path with GET once for every caller on a page with the same path and query: a list
// that many pickers on one form read (the tenants, a kind's objects). It is read when the first caller
// mounts and forgotten when the last one goes, so the next page reads it fresh. reload reads it again for
// every caller. For a request only one component makes, useApi is enough.
export function useSharedGet<T>(path: string, query?: Query): Shared<T> & { reload(): void } {
  const key = keyOf(path, query);
  const subscribe = useCallback((fn: () => void) => {
    let e = entries.get(key);
    if (!e) {
      const [p, q] = JSON.parse(key) as [string, Query];
      e = { path: p, query: Object.keys(q).length ? q : undefined, list: LOADING, users: 0, seq: 0, listeners: new Set() };
      entries.set(key, e);
      load(key, e);
    }
    const entry = e;
    entry.users++;
    entry.listeners.add(fn);
    return () => {
      entry.listeners.delete(fn);
      if (--entry.users === 0 && entries.get(key) === entry) entries.delete(key);
    };
  }, [key]);
  const list = useSyncExternalStore(subscribe, () => (entries.get(key)?.list ?? LOADING) as Shared<T>);
  const reload = useCallback(() => {
    const e = entries.get(key);
    if (e) load(key, e);
  }, [key]);
  return { ...list, reload };
}

// useObjects is GET /admin/v1/objects/{kind}: the project's objects of one kind. Callers on one page
// share a request (useSharedGet): the list is read when the first caller mounts and forgotten when the
// last one goes, so the next page reads it fresh. reload reads it again for every caller, and so does a
// write of the kind through writeObject or deleteObject.
export function useObjects(kind: ObjectKind): ObjectList & { reload(): void } {
  return useSharedGet<ApiObject[]>(listPath(kind));
}

// getObject is GET /admin/v1/objects/{kind}/{name}: the stored object as it is now, with its version.
export function getObject(kind: ObjectKind, name: string): Promise<ApiObject> {
  return api.get<ApiObject>(objectPath(kind, name));
}

// writeObject is PUT /admin/v1/objects/{kind}/{name} with { spec, expected_version } (0 for a new
// object), an optional note (X-Bobr-Reason, left out when empty), an optional on-behalf-of and an
// optional dry run.
export async function writeObject(kind: ObjectKind, name: string, spec: unknown,
  o: { expectedVersion: number; reason?: string; onBehalfOf?: string; dryRun?: boolean }): Promise<WriteResult | NoChange> {
  const res = await api.send<WriteResult | NoChange>('PUT', objectPath(kind, name), { spec, expected_version: o.expectedVersion },
    { reason: o.reason, onBehalfOf: o.onBehalfOf, dryRun: o.dryRun });
  if (!o.dryRun) reloadKind(kind);
  return res;
}

// deleteObject is DELETE /admin/v1/objects/{kind}/{name}, the same way: the server keeps the deleted
// version, so a revert can bring it back. An object something still uses is refused (409).
export async function deleteObject(kind: ObjectKind, name: string,
  o: { expectedVersion: number; reason?: string; onBehalfOf?: string; dryRun?: boolean }): Promise<WriteResult> {
  const res = await api.send<WriteResult>('DELETE', objectPath(kind, name), undefined,
    { reason: o.reason, onBehalfOf: o.onBehalfOf, dryRun: o.dryRun, query: { expected_version: o.expectedVersion } });
  if (!o.dryRun) reloadKind(kind);
  return res;
}

// isNoChange tells the server's "the spec equals the stored one" from a write's result.
export function isNoChange(res: WriteResult | NoChange): res is NoChange {
  return 'changed' in res && res.changed === false;
}

// patch is a copy of spec with the changes applied. A key set to undefined is removed. Every other key
// of spec is kept, so a form never drops a field it does not show.
export function patch<S extends object>(spec: S, changes: Partial<S>): S {
  const out = { ...spec } as Record<string, unknown>;
  for (const [k, v] of Object.entries(changes)) {
    if (v === undefined) delete out[k];
    else out[k] = v;
  }
  return out as S;
}

// unlessDefault is the value a form writes for key when the person picks value: undefined (patch removes
// the key) when value is the field's default and the stored spec did not hold the key, else value. So a
// form that shows a default (Dollars, Every month, UTC, alerts at 80%) writes nothing the person did not
// change, and a spec that names the default keeps naming it. stored is the saved spec, absent for a new
// object. Values compare by content, so arrays and objects work too.
export function unlessDefault<V>(stored: object | undefined, key: string, value: V, dflt: V): V | undefined {
  return same(value, dflt) && !(stored && Object.hasOwn(stored, key)) ? undefined : value;
}

// rebase puts the changes from base to mine on top of latest: a key mine left as base had it takes
// latest's value, a key mine changed takes mine's (removed when mine removed it), and objects on both
// sides merge key by key. Arrays and other values are whole. It is how "Load the latest version" keeps a
// person's edits after someone else saved the object meanwhile.
export function rebase<S extends object>(base: S, mine: S, latest: S): S {
  const b = base as Record<string, unknown>;
  const m = mine as Record<string, unknown>;
  const out: Record<string, unknown> = { ...(latest as Record<string, unknown>) };
  for (const k of new Set([...Object.keys(b), ...Object.keys(m)])) {
    // Each side is read by its own keys: a map's key may be named constructor, which every object answers.
    const [was, now, there] = [lookup(b, k), lookup(m, k), lookup(out, k)];
    if (same(was, now)) continue;
    if (now === undefined) delete out[k];
    else if (isObject(was) && isObject(now) && isObject(there)) out[k] = rebase(was, now, there);
    else out[k] = now;
  }
  return out as S;
}

export type SettingKey = 'model' | 'vendors' | 'thinking' | 'max_tokens' | 'temperature' | 'prompt' | 'cache' | 'capture' | 'eval_gate';
export const SETTING_KEYS: SettingKey[] = ['model', 'vendors', 'thinking', 'max_tokens', 'temperature', 'prompt', 'cache', 'capture', 'eval_gate'];

export interface PathChange { path: string; before?: unknown; after?: unknown }

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
// stable is JSON with each object's keys sorted: the server's stored copy (Postgres jsonb) orders keys its own way.
const stable = (v: unknown) =>
  JSON.stringify(v, (_k, x: unknown) => (isObject(x) ? Object.fromEntries(Object.entries(x).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))) : x));
const same = (a: unknown, b: unknown) => stable(a) === stable(b);

// specKey is a spec as text that is the same for two equal specs, whatever the order of their keys.
export const specKey = (spec: unknown): string => stable(spec) ?? '';

function walk(before: unknown, after: unknown, at: string, out: PathChange[]): void {
  const b = before === null ? undefined : before;
  const a = after === null ? undefined : after;
  if ((isObject(b) || isObject(a)) && (isObject(b) || b === undefined) && (isObject(a) || a === undefined)) {
    const bo = (b ?? {}) as Record<string, unknown>;
    const ao = (a ?? {}) as Record<string, unknown>;
    for (const k of new Set([...Object.keys(bo), ...Object.keys(ao)])) walk(lookup(bo, k), lookup(ao, k), at ? `${at}.${k}` : k, out);
    return;
  }
  if (same(b, a)) return;
  const c: PathChange = { path: at };
  if (b !== undefined) c.before = b;
  if (a !== undefined) c.after = a;
  out.push(c);
}

// changedPaths is the leaves that differ, in dot form and sorted by path. Arrays compare whole, with no regard
// to the key order of the objects in them.
export function changedPaths(before: unknown, after: unknown): PathChange[] {
  const out: PathChange[] = [];
  walk(before, after, '', out);
  return out.sort((x, y) => (x.path < y.path ? -1 : x.path > y.path ? 1 : 0));
}

// valueText writes a value in a change line: a string as it is, anything else as JSON.
export function valueText(v: unknown): string {
  return typeof v === 'string' ? v : JSON.stringify(v);
}

const cents = new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 4 });
const underCent = new Intl.NumberFormat('en-US', { maximumSignificantDigits: 3 });

// priceUsd is a model's price, per 1M tokens or per unit: two decimals from a cent up, more only when the
// price has them, "$0.20", "$1.60", "$0.075"; under a cent its significant digits, "$0.0042"; 0 is "$0.00".
export function priceUsd(usd: number): string {
  const a = Math.abs(usd);
  return (usd < 0 ? '-' : '') + '$' + (a === 0 || a >= 0.01 ? cents : underCent).format(a);
}

const words = (key: string) => key.replace(/_/g, ' ');
const namesText = (v: unknown) => (Array.isArray(v) && v.every((x) => typeof x === 'string') ? v.join(', ') : valueText(v));

// fieldWords names the paths a change line says in words, as Catalog's lines do, with how their values read:
// a model's types ("types: chat, rerank") and prices ("input price: $2.50 to $3.00"), and a setting of an
// operation, group or override ("max tokens: 1,024 to 2,048") or of the project ("default thinking"). Any
// other path keeps its dot form and raw values.
function fieldWords(c: PathChange): { name: string; value(v: unknown): string } | undefined {
  if (c.path === 'types') return { name: 'types', value: namesText };
  const price = /^price\.([a-z_]+)$/.exec(c.path);
  if (price && [c.before, c.after].every((v) => v === undefined || typeof v === 'number')) {
    return { name: `${words(price[1])} price`, value: (v) => priceUsd(v as number) };
  }
  const setting = /^(settings|defaults)\.([a-z_]+)$/.exec(c.path);
  if (setting && (SETTING_KEYS as string[]).includes(setting[2])) {
    const key = setting[2];
    return {
      name: (setting[1] === 'defaults' ? 'default ' : '') + words(key),
      value: (v) => (key === 'max_tokens' && typeof v === 'number' ? count(v) : namesText(v)),
    };
  }
  return undefined;
}

// rankIn is where path comes in order (a form's data-fields, top to bottom): at the longest entry that is
// the path or a dot-prefix of it, so "settings.cache.ttl" goes where its own field or its wrapper
// ("settings.cache") is drawn, not where "settings" is. A path order does not name comes after the rest.
function rankIn(path: string, order: string[]): number {
  let at = order.length;
  let len = -1;
  order.forEach((f, i) => {
    if (f.length > len && (path === f || path.startsWith(`${f}.`))) {
      at = i;
      len = f.length;
    }
  });
  return at;
}

// inOrder sorts changes by rankIn, then by path.
function inOrder(changes: PathChange[], order: string[]): PathChange[] {
  return [...changes].sort((x, y) => rankIn(x.path, order) - rankIn(y.path, order) || (x.path < y.path ? -1 : x.path > y.path ? 1 : 0));
}

// changeLines says what a change did: "Created", "Deleted", or one line per changed leaf. order lists
// the fields in the order to say them (a form's data-fields, a nested one by its full dot path); each
// change goes where the longest of them it falls under is. Without it the lines go by path.
export function changeLines(before: unknown, after: unknown, revertOf?: number, order?: string[]): string[] {
  const lines = revertOf ? [`Reverted change ${revertOf}`] : [];
  if (before === null || before === undefined) return [...lines, 'Created'];
  if (after === null || after === undefined) return [...lines, 'Deleted'];
  const changes = changedPaths(before, after);
  for (const c of order ? inOrder(changes, order) : changes) {
    const f = fieldWords(c);
    const name = f?.name ?? c.path;
    const text = f?.value ?? valueText;
    if (c.before === undefined) lines.push(`${name}: set to ${text(c.after)}`);
    else if (c.after === undefined) lines.push(`${name}: removed (was ${text(c.before)})`);
    else lines.push(`${name}: ${text(c.before)} to ${text(c.after)}`);
  }
  return lines;
}

// CHANGE_KINDS are the kinds a change key may write, as the server's changeRoleKinds lists them
// (internal/core/registry.go); every other kind (vendor, settings, catalog_source, budget, rate_limit) needs admin.
export const CHANGE_KINDS: ReadonlySet<string> = new Set<string>([
  'model', 'group', 'operation', 'override', 'family', 'prompt', 'prompt_labels', 'experiment', 'rubric', 'judge', 'suite', 'alert',
]);

// editRole is the role a write of kind needs on this screen. The server also asks for admin on
// any write that changes sensitive or a capture setting; the screen shows that refusal.
export function editRole(kind: string): Role4Key {
  return CHANGE_KINDS.has(kind) ? 'change' : 'admin';
}

// MAX_HEADER is the most UTF-8 bytes the server takes in X-Bobr-Reason and X-Bobr-On-Behalf-Of,
// after it trims the ends (maxAuditField in internal/api/objects.go).
const MAX_HEADER = 1000;

// headerProblem says why s cannot travel in a request header, or undefined when it can. The
// reason and on-behalf-of go in headers as their UTF-8 bytes, so any language fits, up to 1,000
// bytes; a control character, a tab too, does not: the server refuses every one (plainText in
// internal/api/call.go).
export function headerProblem(s: string): string | undefined {
  const bytes = new TextEncoder().encode(s.trim()).length;
  if (bytes > MAX_HEADER) {
    return `Too long: a request header holds at most ${count(MAX_HEADER)} bytes, and this is ${count(bytes)}. Shorten it.`;
  }
  const bad = [...s].find((c) => {
    const n = c.codePointAt(0)!;
    return n === 0x7f || n < 0x20;
  });
  return bad === undefined ? undefined : `A request header cannot carry "${bad}". Remove line breaks, tabs and other control characters.`;
}

// NAME is what the server accepts as an object name.
export const NAME = /^[a-z0-9][a-z0-9._-]{0,127}$/;
