// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Change sets: many registry writes in one request, all of them or none, one entry in history. A bulk
// drawer builds the writes from the objects it was opened on, each pinned to the version it read, and
// sends them twice: a dry run for the review, then the real write with the person's note.
import { api, type ApiCheck } from '../api/client';
import type { ApiObject, Change, ChangeList, ChangeSet, ChangeSetDetail, ChangeSetResult, ChangeSetWrite, ChangeSetWriteItem } from '../api/types';
import { count } from './format';
import { reloadKinds } from './objects';

// BulkResult is what every bulk write answers: a change set's, a rename's, a quota's, a key batch's.
// change_set is null (or absent) when the write changed fewer than two objects, so it made no set; an undo of a
// set makes one even for one object.
export interface BulkResult { change_set?: ChangeSet | null; changes: Change[]; unchanged?: string[]; warnings?: ApiCheck[] }
// SendOptions are a write's: a dry run or not, the reason, the person or issue a change key writes for (onBehalfOf),
// and on an apply the dry run's change count, which a title built from the count reads.
export interface SendOptions { dryRun: boolean; reason?: string; onBehalfOf?: string; changes?: number }

// writeChangeSet is POST /admin/v1/change-sets: a dry run answers what the write would do and writes
// nothing; a real write reads again every shared list of a kind it wrote.
export async function writeChangeSet(body: ChangeSetWrite, o: SendOptions): Promise<ChangeSetResult> {
  const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', body, { dryRun: o.dryRun, reason: o.reason, onBehalfOf: o.onBehalfOf });
  if (!o.dryRun) reloadKinds(body.writes.map((w) => w.kind));
  return res;
}

// getChangeSet is GET /admin/v1/change-sets/{id}: the set and its changes, in id order.
export function getChangeSet(id: number): Promise<ChangeSetDetail> {
  return api.get<ChangeSetDetail>(`/admin/v1/change-sets/${id}`);
}

// Each write expects the version its object was read at, so a write that landed since refuses the whole set.
const pin = (o: ApiObject) => ({ kind: o.kind, name: o.name, expected_version: o.version });

// specWrite replaces the object's spec with spec.
export function specWrite(o: ApiObject, spec: unknown): ChangeSetWriteItem {
  return { ...pin(o), spec: spec as ChangeSetWriteItem['spec'] };
}

// patchWrite merges patch over the object's spec (RFC 7396: null removes a key, an object merges).
export function patchWrite(o: ApiObject, patch: Record<string, unknown>): ChangeSetWriteItem {
  return { ...pin(o), patch: patch as ChangeSetWriteItem['patch'] };
}

// deleteWrite deletes the object.
export function deleteWrite(o: ApiObject): ChangeSetWriteItem {
  return { ...pin(o), delete: true };
}

// sendWrites is a BulkDrawer's send for a list of writes. title names the set in history; without it
// the server names it by what it does ("Edit 5 operations"). A title that is a function gets the change count:
// the dry run's on an apply, else the number of writes.
export function sendWrites(writes: ChangeSetWriteItem[], title?: string | ((changes: number) => string)): (o: SendOptions) => Promise<BulkResult> {
  return (o) => {
    const t = typeof title === 'function' ? title(o.changes ?? writes.length) : title;
    return writeChangeSet(t ? { title: t, writes } : { writes }, o);
  };
}

// howMany is a count and its noun: "1 operation", "1,204 operations", "2 families" with more given.
export function howMany(n: number, one: string, more = `${one}s`): string {
  return `${count(n)} ${n === 1 ? one : more}`;
}

// NO_UNDO_KINDS are the kinds the server records but never reverts (ChangeOnlyKinds in
// internal/core/registry.go): a change set that holds one cannot be undone, so no Undo is offered for it.
export const NO_UNDO_KINDS: ReadonlySet<string> = new Set([
  'key', 'secret', 'cache', 'origin', 'capacity', 'hold', 'bills', 'dataset', 'judge_status', 'trace_deletion', 'pick', 'tenant_key',
  'tenant_deletion',
]);

// undoable is whether a change set with these changes can be undone in one step.
export function undoable(changes: readonly { kind: string }[]): boolean {
  return changes.length > 0 && !changes.some((c) => NO_UNDO_KINDS.has(c.kind));
}

// setUndoable is whether Undo is offered for a stored set: the server marks a set that holds a change it never
// reverts (no_undo) and a set an undo already undid (undone_by). To put an undone edit back, undo its undo.
export const setUndoable = (s: ChangeSet): boolean => s.id > 0 && !s.no_undo && !s.undone_by;

// revertChangeSet undoes change set id: each object goes back to how it was before the set, as one new
// set titled "Undo: <title>". force writes that over changes made after the set. A real undo reads again
// every shared list of a kind it wrote.
export async function revertChangeSet(id: number, o: SendOptions & { force?: boolean }): Promise<ChangeSetResult> {
  const res = await api.send<ChangeSetResult>('POST', `/admin/v1/change-sets/${id}/revert`, undefined,
    { dryRun: o.dryRun, reason: o.reason, onBehalfOf: o.onBehalfOf, query: o.force ? { force: true } : undefined });
  if (!o.dryRun) reloadKinds(res.changes.map((c) => c.kind));
  return res;
}

// changeSetSummary reads a change set's title and size without its changes: the set's newest change,
// which the change list answers together with its set. A set holds up to 1,000 changes, and a card
// that marks a change of a set needs only the set's title and size.
export async function changeSetSummary(id: number): Promise<ChangeSet | undefined> {
  const l = await api.get<ChangeList>('/admin/v1/changes', { change_set: id, limit: 1 });
  return l.change_sets?.find((s) => s.id === id);
}

// historyHref is the link to Settings > History: "#/history", one change set opened ("#/history?set=12"),
// or the changes bobr made itself ("#/history?actor=upstream").
export function historyHref(o: { set?: number; actor?: 'upstream' } = {}): string {
  if (o.set) return `#/history?set=${o.set}`;
  return o.actor ? `#/history?actor=${o.actor}` : '#/history';
}
