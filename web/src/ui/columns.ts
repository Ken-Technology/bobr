// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// useColumns is which columns a list shows. The keys a person hid are kept in localStorage under the list's id, so
// they are still hidden after a reload, and every table that shares the id (a list drawn as one table per group)
// shows and hides the same columns at once. It returns the columns to draw and the props of the list's ColumnsMenu.
// The menu names a column by its label, else its text header, else its key. A column with no name at all (an empty
// header and no label: a row's actions) cannot be hidden, as a box without a name would hide it.
// A column marked hidden: true starts off: it is left out until a person ticks it in the menu, and "Reset columns"
// brings every column back to how the list starts. What is stored is still a list of keys: a key a person hid as
// it is, and a column that starts off and was turned on with a plus before it ("+tokens"), so a choice stored
// before a list had such columns reads as it always did.
// A table still sorts by a column a person hid: allColumns gives DataTable the whole list the shown columns were
// cut from, so the rows keep their order and the header shows the sort again when the column is back.
// useDensity is the list's row height, kept the same way: comfortable until a person picks compact in the
// LayoutMenu beside the columns menu.
// useFolds is which groups of a list are folded: DataTable's groupFold names the list. A group's name is a name
// from a project's data, so the folds are not kept under the list's id alone, as the columns are, but as
// shell/recent.ts keeps the pages a person viewed: localStorage['bobr-folds:<project>:<who>'], one entry per
// list, { operations: ["support"] }. Two people on one browser, and one person in two projects, never fold each
// other's groups, and forgetFolds takes a person's own out of the browser when they sign out. A group the list
// no longer has leaves with the next fold or unfold of a list that names its groups.
import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { type Stored, stored, useStored } from '../lib/stored';
import type { ColumnsMenuProps } from './ColumnsMenu';
import type { Column } from './DataTable';

// What DataTable's Column gains with the refreshed table (its own task): read through a wider type until both are in.
type Wide<R> = Column<R> & { label?: string; hideable?: boolean; icon?: boolean; hidden?: boolean };

// Density is a list's row height: DataTable's density prop takes the same two words.
export type Density = 'comfortable' | 'compact';

const NONE: string[] = [];

// keysOf reads a stored value as its keys; anything else in storage is no choice made.
const keysOf = (saved: unknown): string[] => (Array.isArray(saved) ? saved.filter((k): k is string => typeof k === 'string') : NONE);
// ON marks, in the stored keys, a column that starts hidden and a person turned on.
const ON = '+';
// textOf is a string with something to read in it, else nothing.
const textOf = (v: unknown): string | undefined => (typeof v === 'string' && v.trim() ? v : undefined);
// blank is a header that draws nothing.
const blank = (h: unknown): boolean => h === undefined || h === null || typeof h === 'boolean' || (typeof h === 'string' && !h.trim());

// WHOLE is, for each list of columns useColumns gave out, the list it was cut from.
const WHOLE = new WeakMap<object, unknown[]>();

// allColumns is every column of the list the shown ones belong to, the hidden ones too; for columns that did
// not come from useColumns, the columns themselves.
export function allColumns<R>(shown: Column<R>[]): Column<R>[] {
  return (WHOLE.get(shown) as Column<R>[] | undefined) ?? shown;
}

export function useColumns<R>(listId: string, columns: Column<R>[]): { columns: Column<R>[]; menu: ColumnsMenuProps } {
  const key = `bobr-cols:${listId}`;
  const [saved, save] = useStored<string[]>(key, NONE);
  return useMemo(() => {
    const wide: Wide<R>[] = columns;
    // The title is the first column that is not an icon; it, a column marked hideable: false and a column with no
    // name always show.
    const title = Math.max(0, wide.findIndex((c) => !c.icon));
    const fixed = new Set(wide.filter((c, i) => i === title || c.hideable === false || (blank(c.header) && !textOf(c.label))).map((c) => c.key));
    // off are the columns that start hidden; a fixed one never does.
    const off = new Set(wide.filter((c) => c.hidden && !fixed.has(c.key)).map((c) => c.key));
    const chosen = keysOf(saved);
    // What is hidden: every key a person hid, and each column that starts hidden and was not turned on. For a
    // column that starts hidden only the plus counts: its plain key, stored before it started hidden, says
    // nothing new, and would keep it off whatever a person ticks.
    const hidden = new Set(chosen.filter((k) => !k.startsWith(ON) && !off.has(k)));
    for (const k of off) if (!chosen.includes(ON + k)) hidden.add(k);
    const shown = columns.filter((c) => fixed.has(c.key) || !hidden.has(c.key));
    WHOLE.set(shown, columns);
    return {
      columns: shown,
      menu: {
        columns: wide.map((c) => ({ key: c.key, label: textOf(c.label) ?? textOf(c.header) ?? c.key, fixed: fixed.has(c.key) })),
        hidden,
        // A choice is a stored key that changes one of this table's columns from how it starts.
        changed: wide.some((c) => !fixed.has(c.key) && chosen.includes(off.has(c.key) ? ON + c.key : c.key)),
        onToggle(k: string) {
          if (fixed.has(k)) return;
          // From what is stored now, not what was drawn last: a second call in the same update counts the first.
          const next = new Set(keysOf(stored<string[]>(key, NONE).get()));
          // The stored key is the one that says the column differs from how it starts: taking it out puts the
          // column back, adding it changes it.
          const mark = off.has(k) ? ON + k : k;
          if (!next.delete(mark)) next.add(mark);
          save([...next]);
        },
        onReset: () => save([]),
      },
    };
  }, [columns, saved, save, key]);
}

// useDensity is the row height of a list and the function that sets it, for every table that shares the id. A
// stored value that is neither word is comfortable.
export function useDensity(listId: string): [Density, (d: Density) => void] {
  const [saved, save] = useStored<Density>(`bobr-density:${listId}`, 'comfortable');
  return [saved === 'compact' ? 'compact' : 'comfortable', save];
}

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
      // From what is stored now, as onToggle above reads it. The other lists of the key stay as they are.
      const { [listId]: was = NONE, ...rest } = foldsIn(st.get());
      const next = refold(was, group, fold, has);
      if (next.length) st.set({ ...rest, [listId]: next });
      else if (Object.keys(rest).length) st.set(rest);
      // Nothing folded in any list: the key holds the person's name, so it goes whole.
      else dropKey(key);
    }];
  }, [listId, saved, own, st, key]);
}
