// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The bulk rename drawer's preview: each ticked name, its new name, and why the new one cannot be used, worded for
// its row. The server refuses the whole list when one rename fails (POST /admin/v1/renames), so the drawer applies
// nothing until no row has a problem; what only the server knows comes back from its dry run.
import type { ApiObject } from '../api/types';
import { code } from './describeChange';
import { NAME } from './objects';

// NameEdit is the drawer's fields: every occurrence of find in a name becomes replace, then prefix and suffix are added.
export interface NameEdit { find: string; replace: string; prefix: string; suffix: string }

// RenameRow is one row of the preview: the name now, the new name, and why the new one cannot be used.
export interface RenameRow { from: string; to: string; problem?: string }

export const INVALID_NAME = 'Not a valid name';
// The kinds held to the name rule here, as the server holds them. A prompt's name may hold '/', so its check is the
// server's dry run.
const NAME_RULE = new Set(['operation', 'model', 'group', 'vendor', 'budget', 'alert', 'rate_limit', 'suite', 'judge']);

// newName is name with e applied: find is plain text, and every occurrence of it is replaced.
export function newName(name: string, e: NameEdit): string {
  const swapped = e.find ? name.split(e.find).join(e.replace) : name;
  return `${e.prefix}${swapped}${e.suffix}`;
}

// renameRows is the preview of renaming names, all of kind, with e. objects is the kind's list, deleted ones included
// when the list has them: a new name in use, a deleted object's, or a former name of another object is marked. While
// the list loads it is empty, and those checks wait for the server's review.
export function renameRows(kind: string, names: readonly string[], e: NameEdit, objects: readonly ApiObject[]): RenameRow[] {
  const rows = names.map((from) => ({ from, to: newName(from, e) }));
  const picked = new Set(names);
  const given = new Map<string, number>();
  for (const r of rows) given.set(r.to, (given.get(r.to) ?? 0) + 1);
  const word = kind.replace(/_/g, ' ');
  const problemOf = ({ from, to }: RenameRow): string | undefined => {
    if (!to) return 'Name is empty';
    if (to === from) return 'Name unchanged';
    if (NAME_RULE.has(kind) && !NAME.test(to)) return INVALID_NAME;
    if (kind === 'budget' && to.startsWith('quota.')) return 'Kept for quotas';
    if ((given.get(to) ?? 0) > 1) return 'Two rows get this name';
    if (picked.has(to)) return 'Another ticked row has this name now: rename in two steps';
    const same = objects.find((o) => o.name === to);
    if (same) return same.deleted ? `A deleted ${word} had this name` : 'Already in use';
    const owner = objects.find((o) => o.name !== from && !o.deleted && o.former_names?.includes(to));
    return owner ? `A former name of ${code(owner.name)}` : undefined;
  };
  return rows.map((r) => {
    const problem = problemOf(r);
    return problem ? { ...r, problem } : r;
  });
}
