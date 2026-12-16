// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Renames, one object at a time, or many of one kind at once, each call one change set. The server renames
// each object, keeps its history and versions, and rewrites every object that names it in the same step. A
// dataset and a key rename one at a time on routes of their own; everything else is a registry object.
import { api } from '../api/client';
import type { Change, ObjectKind } from '../api/types';
import type { BulkResult, SendOptions } from './changeSets';
import { describeChange } from './describeChange';
import { reloadKinds } from './objects';

export type RenameTarget = { kind: ObjectKind; name: string } | { kind: 'dataset'; name: string } | { kind: 'key'; id: string; name: string };

// KEEPS_ANSWERING are the kinds whose old name keeps answering calls after a rename.
export const KEEPS_ANSWERING: ReadonlySet<string> = new Set(['operation', 'model', 'prompt']);

// renamePath is t's rename route. A key is renamed by its id, which a rename keeps.
export function renamePath(t: RenameTarget): string {
  if ('id' in t) return `/admin/v1/keys/${encodeURIComponent(t.id)}/rename`;
  if (t.kind === 'dataset') return `/admin/v1/eval/datasets/${encodeURIComponent(t.name)}/rename`;
  return `/admin/v1/objects/${t.kind}/${encodeURIComponent(t.name)}/rename`;
}

// sendRename is a BulkDrawer's send for renaming t to to. A real rename reads again every shared list of
// a kind it wrote. A key's answer also carries the key; the drawer needs only the changes.
export function sendRename(t: RenameTarget, to: string): (o: SendOptions) => Promise<BulkResult> {
  return async (o) => {
    const res = await api.send<BulkResult>('POST', renamePath(t), { to }, { dryRun: o.dryRun, reason: o.reason, onBehalfOf: o.onBehalfOf });
    if (!o.dryRun) reloadKinds([t.kind, ...res.changes.map((c) => c.kind)]);
    return { change_set: res.change_set ?? null, changes: res.changes, warnings: res.warnings };
  };
}

// sendRenames is a BulkDrawer's send for renaming many objects of kind at once (POST /admin/v1/renames): one change
// set. A real rename reads again every shared list of a kind it wrote.
export function sendRenames(kind: ObjectKind, pairs: { from: string; to: string }[]): (o: SendOptions) => Promise<BulkResult> {
  return async (o) => {
    const res = await api.send<BulkResult>('POST', '/admin/v1/renames', { kind, renames: pairs },
      { dryRun: o.dryRun, reason: o.reason, onBehalfOf: o.onBehalfOf });
    if (!o.dryRun) reloadKinds([kind, ...res.changes.map((c) => c.kind)]);
    return { change_set: res.change_set ?? null, changes: res.changes, warnings: res.warnings };
  };
}

// describeRename words a renamed object's own change in a rename's review: what it keeps (reviewItems puts
// "Renamed from" before it). Every other change is an object that named it, worded by describeChange.
export function describeRename(c: Change): string[] | undefined {
  if (!c.renamed_from) return undefined;
  if (c.kind === 'key') return ['Keeps its secret, its role and its spend.'];
  if (c.kind === 'dataset') return ['Keeps its cases and its runs.'];
  const lines = describeChange(c.kind, c.before, c.after);
  return lines.length ? lines : ['Keeps its settings and its history.'];
}
