// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Renames in words, and the names they leave behind. A renamed object keeps answering to its former names
// (former_names on the listed object): a call that uses a former name of an operation or a model still runs on it.
// An object's page is keyed by its name (screens/registry/index.tsx), so the page under a new name is a new page:
// the page that renamed, or followed an undo, leaves its line there with leaveNotice.
import { useEffect, useState } from 'react';
import { ApiError } from '../api/client';
import type { ApiObject, Change } from '../api/types';
import type { BulkResult } from './changeSets';
import { code } from './describeChange';

// renames is whether c renamed its object, as the server's Change.Renames: once the object is renamed back, its
// history takes the old name again, so the first rename's change reads renamed_from equal to its name.
export const renames = (c: Pick<Change, 'name' | 'renamed_from'>): boolean => Boolean(c.renamed_from) && c.renamed_from !== c.name;

// renameLine is the sentence an entry of c leads with when c renamed its object.
export function renameLine(c: Pick<Change, 'name' | 'renamed_from'>): string | undefined {
  if (!c.renamed_from) return undefined;
  return renames(c) ? `Renamed from ${code(c.renamed_from)}.` : 'Renamed, and later renamed back.';
}

// renamedBack is the name an undo or a revert gave back to the object of kind that was called name: the name of its
// change that renamed it from name. undefined when it renamed nothing of that object.
export function renamedBack(res: BulkResult, kind: string, name: string): string | undefined {
  return res.changes.find((c) => c.kind === kind && c.renamed_from === name && renames(c))?.name;
}

// formerOwner is the object of objects that was once called name.
export function formerOwner(objects: readonly ApiObject[], name: string): ApiObject | undefined {
  return objects.find((o) => o.former_names?.includes(name));
}

// CALLED are the kinds a call names: a call that uses a former name of one still runs on the object.
const CALLED = new Set(['operation', 'model']);
const stillRuns = (kind: string, from: string) => (CALLED.has(kind) ? ` Calls to ${code(from)} still run here.` : '');
const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// FORMER_TITLE is the hover of an operation's or a model's Formerly row.
export const FORMER_TITLE = 'Calls that use a former name still run here';

// renamedWords is the line over a page after it renamed its object. A rename made alone makes no set, so the line
// says where its Revert is: where is "on the Changes tab" or "under History".
export function renamedWords(kind: string, from: string, to: string, res: BulkResult, where: string): string {
  const undo = res.change_set ? '' : ` To undo it, revert the rename ${where}.`;
  return `Renamed ${kind} ${code(from)} to ${code(to)}.${stillRuns(kind, from)}${undo}`;
}

// backWords is the line after an undo or a revert gave the object its name back.
export const backWords = (kind: string, from: string, to: string): string => `Renamed ${kind} ${code(from)} back to ${code(to)}.`;

// renamedSaid is what a page's toast says after it renamed its object: one sentence, verb first, that names the
// object with its article, "Renamed the model `a` to `b`.". The operation's, the model's and the vendor's pages
// say it the same way. That calls to a former name still run is a fact of the page's header (Formerly), and the
// way back is the toast's own Undo, so the sentence says neither. renamedWords and backWords are the longer lines
// from before it.
export const renamedSaid = (kind: string, from: string, to: string): string => `Renamed the ${kind} ${code(from)} to ${code(to)}.`;

// renamedBackSaid is the toast after an undo or a revert gave the object its name back.
export const renamedBackSaid = (kind: string, from: string, to: string): string => `Renamed the ${kind} ${code(from)} back to ${code(to)}.`;

// aloneRename is the one change of a rename made alone: it rewrote no other object, so the server made no change
// set and there is no Undo all for it. Its Undo is the revert of that change. undefined for a rename made in a
// set, and for an answer that is no rename.
export const aloneRename = (res: BulkResult): Change | undefined =>
  (!res.change_set && res.changes.length === 1 && renames(res.changes[0]) && res.changes[0].id > 0 ? res.changes[0] : undefined);

// formerWords is the line over a page opened from an address that names a former name of its object.
export const formerWords = (kind: string, former: string, now: string): string =>
  `${cap(kind)} ${code(former)} is now called ${code(now)}.${stillRuns(kind, former)}`;

// formerNameProblem is the words for a create the server refused because the name is a former name of another object
// ("key ci is a former name of key ci-2, and its calls count there; pick another name"); undefined for any other
// refusal, such as a name in use.
export function formerNameProblem(e: unknown): string | undefined {
  if (!(e instanceof ApiError) || !e.message.includes(' is a former name of ')) return undefined;
  const s = e.message.replace(/; pick another name\.?$/, '');
  return `${cap(s)}. Choose another name.`;
}

// PageNotice is the line over an object's page: what was done, with Undo all when result made a change set.
export interface PageNotice { message: string; result: BulkResult }
export const NO_RESULT: BulkResult = { changes: [] };

const notices = new Map<string, PageNotice>();
// The results of the lines pages left. Each line has a result of its own: an answer that holds nothing
// (NO_RESULT, which many lines share) is copied, so the same sentence left twice is two lines, each said.
const left = new WeakSet<BulkResult>();

// leaveNotice leaves notice for the page of the object of kind called name, which opens next.
export function leaveNotice(kind: string, name: string, notice: PageNotice): void {
  const result = notice.result.changes.length ? notice.result : { ...notice.result };
  left.add(result);
  notices.set(`${kind}/${name}`, { ...notice, result });
}

// isPageNotice says result is behind a line a page left with leaveNotice: what a rename did, a former name's
// new name. Such a line has to be read, so with no Undo it stays until it is dismissed or its page is left
// (ui/SetApplied.tsx); a plain confirmation leaves after 4 seconds.
export const isPageNotice = (result: BulkResult): boolean => left.has(result);

// usePageNotice is the line left for this page, taken once as the page opens, and a way to change or drop it. It is
// read in the state's first value and dropped in an effect, so a page drawn twice before its effects (strict mode)
// reads it both times.
export function usePageNotice(kind: string, name: string): [PageNotice | undefined, (n: PageNotice | undefined) => void] {
  const key = `${kind}/${name}`;
  const [notice, setNotice] = useState(() => notices.get(key));
  useEffect(() => {
    notices.delete(key);
  }, [key]);
  return [notice, setNotice];
}
