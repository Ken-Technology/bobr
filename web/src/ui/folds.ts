// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Which groups of a list are folded (DataTable's groupFold names the list), kept for one person in one project. A
// group's name is a name from a project's data, so the folds are kept as shell/recent.ts keeps the pages a person
// viewed: localStorage['bobr-folds:<project>:<who>'], one entry per list, { operations: ["support"] }. Two people
// on one browser, and one person in two projects, never fold each other's groups, and forgetFolds takes a
// person's own out of the browser when they sign out. A group the list no longer has leaves with the next fold
// or unfold of a list that names its groups. The session reads this file to forget, so it imports nothing of the
// table: ui/columns.ts hands useFolds on to the lists.
import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { type Stored, stored } from '../lib/stored';

const NONE: string[] = [];

// keysOf reads a stored value as its keys; anything else in storage is no group.
const keysOf = (saved: unknown): string[] => (Array.isArray(saved) ? saved.filter((k): k is string => typeof k === 'string') : NONE);

// Folds is what one person's key holds in one project: for each list that has a folded group, the groups' keys.
type Folds = Record<string, string[]>;

const FOLDS = 'bobr-folds:';
const NO_FOLDS: Folds = {};
// The key has the shape of shell/recent.ts's: the project, then the person's name as one word.
const foldsKey = (project: string, who: string): string => `${FOLDS}${project}:${encodeURIComponent(who)}`;
// UNKEPT stands in for the browser's store when nobody is named: it holds nothing and keeps nothing.
const UNKEPT: Stored<Folds> = { get: () => NO_FOLDS, set: () => undefined, subscribe: () => () => undefined };

// foldsIn reads a stored value as the lists it holds; anything this file did not write is no list. What it gives
// has no prototype, so a list id like "constructor" is only an id.
function foldsIn(saved: unknown): Folds {
  const lists = Object.create(null) as Folds;
  if (typeof saved !== 'object' || saved === null || Array.isArray(saved)) return lists;
  for (const [list, groups] of Object.entries(saved)) if (Array.isArray(groups)) lists[list] = keysOf(groups);
  return lists;
}

// refold is a list's folded groups after one is folded or opened. has is every group the list has now: a
// folded one not among them is a group that was deleted or renamed, and goes.
function refold(was: string[], group: string, fold: boolean, has?: Iterable<string>): string[] {
  const next = new Set(was);
  if (fold) next.add(group);
  else next.delete(group);
  if (has === undefined) return [...next];
  const there = new Set(has);
  return [...next].filter((g) => there.has(g));
}

// dropKey empties a key for the page and takes it out of the browser.
function dropKey(key: string): void {
  stored<Folds>(key, NO_FOLDS).set(NO_FOLDS);
  try {
    localStorage.removeItem(key);
  } catch {
    // A browser that blocks storage kept the folds for the page only, and they are gone now.
  }
}

// forgetFolds takes what one person folded in one project out of the browser: signing out is how a person
// clears their own, as it is for the pages they viewed. What other people folded on the browser, or the same
// person in another project, stays.
export function forgetFolds(project: string, who: string): void {
  dropKey(foldsKey(project, who));
}

// FoldsOf is what useFolds gives: the folded groups' keys, and the function that folds or opens one.
type FoldsOf = [ReadonlySet<string>, (group: string, folded: boolean, has?: Iterable<string>) => void];

// useFolds is the keys of a list's folded groups and the function that folds or opens one. With no id nothing is
// kept: no group is folded and the function does nothing. by is whose folds they are, the signed-in person's
// project and name: every table of that person that shares the id folds the same groups, and they are still
// folded after a reload. Without by the folds last as long as the table that asked: a group's name is never
// written to the browser under a key the next person would read.
// The function's has is every group the list has now, from a list that knows them all: a stored group not among
// them goes with this write. A list that may be showing a part of its groups (a filtered one) passes none, and
// what is stored stays.
// Before folds had an owner they were kept under 'bobr-folds:<listId>', one entry for everyone on the browser:
// that entry is removed when the list is first read, and nothing is taken over from it.
export function useFolds(listId: string | undefined, by?: { project: string; who: string }): FoldsOf {
  const key = by === undefined ? undefined : foldsKey(by.project, by.who);
  const st = useMemo(() => (key === undefined ? UNKEPT : stored<Folds>(key, NO_FOLDS)), [key]);
  const saved = useSyncExternalStore(st.subscribe, st.get);
  // The folds of a table nobody owns: this mount's, gone with it.
  const [own, setOwn] = useState<string[]>(NONE);
  useEffect(() => {
    if (listId === undefined) return;
    try {
      localStorage.removeItem(FOLDS + listId);
    } catch {
      // A browser that blocks storage kept nothing under the old key.
    }
  }, [listId]);
  return useMemo<FoldsOf>(() => {
    if (listId === undefined) return [new Set<string>(), () => undefined];
    if (key === undefined) return [new Set(own), (group, fold, has) => setOwn((was) => refold(was, group, fold, has))];
    return [new Set(foldsIn(saved)[listId] ?? NONE), (group, fold, has) => {
      // From what is stored now, not what was drawn last: a second call in the same update counts the first.
      // The other lists of the key stay as they are.
      const { [listId]: was = NONE, ...rest } = foldsIn(st.get());
      const next = refold(was, group, fold, has);
      if (next.length) st.set({ ...rest, [listId]: next });
      else if (Object.keys(rest).length) st.set(rest);
      // Nothing folded in any list: the key holds the person's name, so it goes whole.
      else dropKey(key);
    }];
  }, [listId, saved, own, st, key]);
}
