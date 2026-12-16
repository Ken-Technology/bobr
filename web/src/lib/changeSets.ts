// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Change sets: many registry writes in one request, all of them or none, one entry in history. A bulk
// drawer builds the writes from the objects it was opened on, each pinned to the version it read, and
// sends them twice: a dry run for the review, then the real write with the person's note.
import { api, type ApiCheck } from '../api/client';
import type { ApiObject, Change, ChangeSet, ChangeSetDetail, ChangeSetResult, ChangeSetWrite, ChangeSetWriteItem } from '../api/types';
import { count } from './format';
import { reloadKinds } from './objects';

// BulkResult is what every bulk write answers: a change set's, a rename's, a quota's, a key batch's.
// change_set is null (or absent) when the write changed fewer than two objects, so it made no set.
export interface BulkResult { change_set?: ChangeSet | null; changes: Change[]; unchanged?: string[]; warnings?: ApiCheck[] }
export interface SendOptions { dryRun: boolean; reason?: string }

// writeChangeSet is POST /admin/v1/change-sets: a dry run answers what the write would do and writes
// nothing; a real write reads again every shared list of a kind it wrote.
export async function writeChangeSet(body: ChangeSetWrite, o: SendOptions): Promise<ChangeSetResult> {
  const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', body, { dryRun: o.dryRun, reason: o.reason });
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
// the server names it by what it does ("Edit 5 operations").
export function sendWrites(writes: ChangeSetWriteItem[], title?: string): (o: SendOptions) => Promise<BulkResult> {
  return (o) => writeChangeSet(title ? { title, writes } : { writes }, o);
}

// howMany is a count and its noun: "1 operation", "1,204 operations", "2 families" with more given.
export function howMany(n: number, one: string, more = `${one}s`): string {
  return `${count(n)} ${n === 1 ? one : more}`;
}
