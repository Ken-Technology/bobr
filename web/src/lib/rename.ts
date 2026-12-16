// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Renames, one object at a time, each its own change set. The server renames the object, keeps its
// history and versions, and rewrites every object that names it in the same step. A dataset and a key
// have routes of their own; everything else is a registry object.
import { api } from '../api/client';
import type { ObjectKind } from '../api/types';
import type { BulkResult, SendOptions } from './changeSets';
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
