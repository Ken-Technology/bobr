// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's change sets. POST /admin/v1/change-sets writes through each kind's own fixture store, which
// the screen's fixtures register, so a bulk edit in `pnpm demo` shows up on that screen and in each
// object's history. All or none: every write is checked before any is made. The titles and refusals are
// the server's (internal/api/change_sets.go). POST /admin/v1/change-sets/{id}/revert undoes a set the same
// way (internal/api/change_sets_undo.go). Only fixtures mode and tests import this file.
import type { ApiCheck, ApiRequest } from '../api/client';
import type { Change, ChangeSet, ChangeSetDetail, ChangeSetResult, ChangeSetWrite } from '../api/types';
import { NO_UNDO_KINDS } from '../lib/changeSets';
import type { FixtureRoute } from './transport';

export interface SetWriteMeta { reason: string; changeSet?: number; revertOf?: number }

// SetKindStore is a screen's fixture store for one kind: get reads an object, write stores a new spec (null
// deletes) and answers the change it made, added to the object's history.
export interface SetKindStore {
  get(name: string): { version: number; spec: unknown } | undefined;
  write(name: string, spec: unknown | null, meta: SetWriteMeta): Change;
}

export type SetGuard = (plan: { kind: string; name: string; after: unknown }[]) => { status: number; code: string; message: string } | undefined;

const kinds = new Map<string, SetKindStore>();
const checks: ((changes: Change[]) => ApiCheck[])[] = [];
const guards: SetGuard[] = [];

// A SetMover renames an object back for an undo: the object of kind called from takes the name to and the spec spec,
// with its history, and answers the change. The registry's fixtures register theirs.
type SetMover = (kind: string, from: string, to: string, spec: unknown, meta: { reason: string; change_set?: number; revert_of?: number }) => Change;
let mover: SetMover | undefined;

// registerSetMover lets an undo rename an object back first, as the server's undo of a rename set does.
export function registerSetMover(m: SetMover): void {
  mover = m;
}

// registerSetKind lets a change set write kind through store. A later store for the same kind replaces it,
// and gets the store it replaced, to pass on the objects it does not hold (the quotas' budgets do).
export function registerSetKind(kind: string, store: SetKindStore): SetKindStore | undefined {
  const was = kinds.get(kind);
  kinds.set(kind, store);
  return was;
}

// setKindObject is an object of kind as the store registered for it holds it now; undefined when none holds it.
export function setKindObject(kind: string, name: string): { version: number; spec: unknown } | undefined {
  return kinds.get(kind)?.get(name);
}

// registerSetCheck adds warnings the demo's server would give, such as a thinking level a model lacks.
export function registerSetCheck(check: (changes: Change[]) => ApiCheck[]): void {
  checks.push(check);
}

// registerSetGuard adds a refusal the demo's server would give for the whole set, such as deleting an
// object something still uses (409 conflict). It runs before anything is written, on a dry run too; after
// is null for a delete.
export function registerSetGuard(guard: SetGuard): void {
  guards.push(guard);
}

const isObj = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v);

// mergePatch applies an RFC 7396 merge patch: null removes a key, an object merges, anything else replaces.
// The target is left as it was.
export function mergePatch(target: unknown, patch: unknown): unknown {
  if (!isObj(patch)) return patch;
  const out: Record<string, unknown> = isObj(target) ? { ...target } : {};
  for (const [k, v] of Object.entries(patch)) {
    if (v === null) delete out[k];
    else out[k] = mergePatch(out[k], v);
  }
  return out;
}

export const sets = new Map<number, { set: ChangeSet; changes: Change[] }>();

// setOf is a stored set as the server answers it: marked no_undo when it holds a change the server never reverts.
// An undo marks the set it undid with undone_by itself (undoSet).
export function setOf(s: { set: ChangeSet; changes: Change[] }): ChangeSet {
  return s.changes.some((c) => NO_UNDO_KINDS.has(c.kind)) ? { ...s.set, no_undo: true } : s.set;
}
let nextSet = 10;

const refuse = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });
const clone = <T>(v: T): T => (v === undefined ? v : JSON.parse(JSON.stringify(v)));
// stable is JSON with sorted keys: a patch that changes nothing equals the stored spec whatever the key order.
const stable = (v: unknown): string => JSON.stringify(v, (_k, x: unknown) => (isObj(x)
  ? Object.fromEntries(Object.entries(x).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))) : x));

// plural is a kind as plural words, as the server's kindPlural: "rate_limit" "rate limits", "family" "families".
const plural = (kind: string) => {
  const w = kind.replace(/_/g, ' ');
  return w.endsWith('y') ? `${w.slice(0, -1)}ies` : w.endsWith('s') ? w : `${w}s`;
};

// defaultTitle names a set by what it does, as the server's DefaultChangeSetTitle: "Add 3 groups",
// "Edit 5 operations", "Delete 2 families", or "Edit 7 objects" over more than one kind.
function defaultTitle(plan: Planned[]): string {
  const n = plan.length;
  if (plan.some((x) => x.kind !== plan[0].kind)) return `Edit ${n} objects`;
  const verb = plan.every((x) => !x.before) ? 'Add' : plan.every((x) => x.after === null) ? 'Delete' : 'Edit';
  return `${verb} ${n} ${plural(plan[0].kind)}`;
}

interface Planned { kind: string; name: string; store: SetKindStore; before?: { version: number; spec: unknown }; after: unknown }

// conflict is the server's answer to an expected_version that does not match.
function conflict(kind: string, name: string, at: number | undefined, expected: number) {
  const state = at === undefined ? 'does not exist' : expected === 0 ? `already exists, at version ${at}` : `is at version ${at}`;
  return refuse(409, 'conflict', `${kind} ${name} ${state}; the write expected version ${expected}`);
}

function writeSet(req: ApiRequest) {
  let body: ChangeSetWrite;
  try {
    body = JSON.parse(req.body ?? '') as ChangeSetWrite;
  } catch {
    return refuse(400, 'invalid', 'the body is not JSON');
  }
  const writes = Array.isArray(body.writes) ? body.writes : [];
  if (writes.length < 1 || writes.length > 1000) return refuse(400, 'invalid', 'writes must hold 1 to 1,000 writes');
  const dry = req.query.get('dry_run') === 'true';
  const reason = req.headers['X-Bobr-Reason'] ?? '';
  const plan: Planned[] = [];
  const unchanged: string[] = [];
  const seen = new Set<string>();
  for (const [i, w] of writes.entries()) {
    const key = `${w.kind} ${w.name}`;
    const store = kinds.get(w.kind);
    if (!store) return refuse(400, 'invalid', `write ${i + 1}: the demo cannot write kind "${w.kind}" in a change set`);
    const given = [w.spec !== undefined, w.patch !== undefined, w.delete === true].filter(Boolean).length;
    if (given !== 1) return refuse(400, 'invalid', `write ${i + 1}: give one of spec, patch or delete`);
    if (w.spec !== undefined && !isObj(w.spec)) return refuse(400, 'invalid', `write ${i + 1}: spec must be a JSON object`);
    if (w.patch !== undefined && !isObj(w.patch)) return refuse(400, 'invalid', `write ${i + 1}: patch must be a JSON object`);
    if (seen.has(key)) return refuse(400, 'invalid', `${key} is written twice`);
    seen.add(key);
    const before = store.get(w.name);
    if ((w.patch !== undefined || w.delete) && !before) return refuse(404, 'not_found', `${key} does not exist`);
    if (w.expected_version !== undefined && w.expected_version !== (before?.version ?? 0)) {
      return conflict(w.kind, w.name, before?.version, w.expected_version);
    }
    const after = w.delete ? null : w.patch !== undefined ? mergePatch(before!.spec, w.patch) : clone(w.spec);
    if (after !== null && before && stable(after) === stable(before.spec)) {
      unchanged.push(key);
      continue;
    }
    plan.push({ kind: w.kind, name: w.name, store, before, after });
  }
  for (const guard of guards) {
    const no = guard(plan.map((x) => ({ kind: x.kind, name: x.name, after: x.after })));
    if (no) return refuse(no.status, no.code, no.message);
  }

  const now = new Date().toISOString();
  const set = (id: number): ChangeSet => ({
    id, project: 'demo', title: body.title?.trim() || defaultTitle(plan), note: reason,
    actor: 'ana@example.com', actor_kind: 'user', size: plan.length, created_at: now,
  });
  const preview = plan.map((x): Change => ({
    id: 0, project: 'demo', kind: x.kind as Change['kind'], name: x.name, version: (x.before?.version ?? 0) + 1,
    before: (x.before?.spec ?? null) as Change['before'], after: x.after as Change['after'], reason,
    actor: 'ana@example.com', actor_kind: 'user', created_at: now,
  }));
  const warnings = checks.flatMap((c) => c(preview));
  if (dry) return { body: { change_set: plan.length >= 2 ? set(0) : null, changes: preview, unchanged, warnings } satisfies ChangeSetResult };
  const id = plan.length >= 2 ? nextSet++ : undefined;
  const changes = plan.map((x) => x.store.write(x.name, x.after, { reason, changeSet: id }));
  if (id) sets.set(id, { set: set(id), changes });
  return { body: { change_set: id ? set(id) : null, changes, unchanged, warnings } satisfies ChangeSetResult };
}

// writeSetKind writes each object through the store its kind registered, as one change set when there are two or
// more, for a fixture that makes the server's writes itself (the inbox's Apply, a vendor list's Add models). It
// refuses nothing: the caller checks first. A write's own reason wins over the set's note; revertOf marks a write that
// puts back what that change replaced.
export function writeSetKind(
  title: string, note: string, writes: { kind: string; name: string; spec: unknown | null; reason?: string; revertOf?: number }[],
): { set: ChangeSet | null; changes: Change[] } {
  const id = writes.length >= 2 ? nextSet++ : undefined;
  const changes = writes.map((w) => kinds.get(w.kind)!.write(w.name, w.spec, { reason: w.reason ?? note, changeSet: id, revertOf: w.revertOf }));
  if (!id) return { set: null, changes };
  const set: ChangeSet = {
    id, project: 'demo', title, note, actor: 'ana@example.com', actor_kind: 'user', size: writes.length, created_at: new Date().toISOString(),
  };
  sets.set(id, { set, changes });
  return { set, changes };
}

// aKindChange names a change of kind with its article, as the server's AKindChange: "a key change", "an origin change".
const aKindChange = (kind: string) => `${/^[aeiou]/.test(kind) ? 'an' : 'a'} ${kind} change`;

// back is the name a rename is undone to.
interface Undo { kind: string; name: string; store: SetKindStore; before?: { version: number; spec: unknown }; after: unknown; of: number; back?: string }

// undoSet answers POST /admin/v1/change-sets/{id}/revert as the server does: each object of the set goes
// back to its state before the set (deleted when the set created it), all or none, as one new set titled
// "Undo: <title>" whose revert_of is the set, and the set is marked undone_by it, one object or many. An undo
// with nothing to write makes no set and marks nothing. A rename is undone first, by
// renaming the object back (registerSetMover). An object changed after the set refuses the whole undo unless
// force=true. A set that holds a change the server never reverts is refused.
function undoSet(req: ApiRequest, m: RegExpMatchArray | null) {
  const id = Number(m![1]);
  const s = sets.get(id);
  if (!s) return refuse(404, 'not_found', `change set ${id} does not exist`);
  const blocked = s.changes.find((c) => NO_UNDO_KINDS.has(c.kind) || !kinds.has(c.kind));
  if (blocked) return refuse(400, 'invalid', `change set ${id} cannot be undone: it holds ${aKindChange(blocked.kind)}, which cannot be reverted`);
  const renamed = (c: Change) => Boolean(c.renamed_from) && c.renamed_from !== c.name;
  if (!mover && s.changes.some(renamed)) return refuse(400, 'invalid', `change set ${id} renames an object, and undoing a rename is not supported yet`);
  const dry = req.query.get('dry_run') === 'true';
  const force = req.query.get('force') === 'true';
  const reason = req.headers['X-Bobr-Reason'] ?? '';
  const since: string[] = [];
  const unchanged: string[] = [];
  const plan: Undo[] = [];
  for (const c of s.changes) {
    const store = kinds.get(c.kind)!;
    const live = store.get(c.name);
    // Each write adds a version, so an object is at the set's change while its version is the change's.
    const moved = c.after === null ? live !== undefined : live?.version !== c.version;
    if (moved && !force) {
      since.push(live ? `${c.kind} ${c.name} changed after it (now version ${live.version})` : `${c.kind} ${c.name} was deleted after it`);
      continue;
    }
    const after = c.before ?? null;
    const back = renamed(c) ? c.renamed_from : undefined;
    if (back && store.get(back)) return refuse(409, 'conflict', `${c.kind} ${back} already exists`);
    if (!back && (after === null ? live === undefined : live !== undefined && stable(live.spec) === stable(after))) {
      unchanged.push(`${c.kind} ${c.name}`);
      continue;
    }
    plan.push({ kind: c.kind, name: c.name, store, before: live, after, of: c.id, back });
  }
  if (since.length) {
    return refuse(409, 'conflict', `change set ${id} cannot be undone as it is: ${since.join(', ')}. Undo with force=true to write their state from before the set anyway.`);
  }
  // A rename goes back first, so the other writes find the object under its old name.
  const ordered = [...plan.filter((x) => x.back), ...plan.filter((x) => !x.back)];
  const now = new Date().toISOString();
  const set = (sid: number): ChangeSet => ({
    id: sid, project: 'demo', title: `Undo: ${s.set.title}`, note: reason,
    actor: 'ana@example.com', actor_kind: 'user', revert_of: id, size: plan.length, created_at: now,
  });
  if (dry) {
    const preview = ordered.map((x): Change => ({
      id: 0, project: 'demo', kind: x.kind as Change['kind'], name: x.back ?? x.name, version: (x.before?.version ?? 0) + 1,
      before: (x.before?.spec ?? null) as Change['before'], after: x.after as Change['after'], reason,
      actor: 'ana@example.com', actor_kind: 'user', revert_of: x.of, created_at: now, ...(x.back ? { renamed_from: x.name } : {}),
    }));
    return { body: { change_set: plan.length >= 1 ? set(0) : null, changes: preview, unchanged, warnings: [] } satisfies ChangeSetResult };
  }
  const sid = plan.length >= 1 ? nextSet++ : undefined;
  const changes = ordered.map((x) => (x.back
    ? mover!(x.kind, x.name, x.back, x.after, { reason, revert_of: x.of, ...(sid ? { change_set: sid } : {}) })
    : x.store.write(x.name, x.after, { reason, changeSet: sid, revertOf: x.of })));
  if (sid) {
    sets.set(sid, { set: set(sid), changes });
    s.set.undone_by = sid;
  }
  return { body: { change_set: sid ? set(sid) : null, changes, unchanged, warnings: [] } satisfies ChangeSetResult };
}

export const changeSetFixtures: FixtureRoute[] = [
  { method: 'POST', path: '/admin/v1/change-sets', reply: writeSet },
  {
    method: 'GET',
    path: /^\/admin\/v1\/change-sets\/(\d+)$/,
    reply: (_req, m) => {
      const s = sets.get(Number(m![1]));
      return s ? { body: { change_set: setOf(s), changes: s.changes } satisfies ChangeSetDetail } : refuse(404, 'not_found', `change set ${m![1]} does not exist`);
    },
  },
  { method: 'POST', path: /^\/admin\/v1\/change-sets\/(\d+)\/revert$/, reply: undoSet },
];
