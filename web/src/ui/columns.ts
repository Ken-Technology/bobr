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
// useFolds is which groups of a list are folded, kept the same way: DataTable's groupFold names the list.
import { useMemo } from 'react';
import { stored, useStored } from '../lib/stored';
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

// useFolds is the keys of a list's folded groups and the function that folds or opens one, for every table that
// shares the id. With no id nothing is kept: no group is folded and the function does nothing.
export function useFolds(listId: string | undefined): [ReadonlySet<string>, (group: string, folded: boolean) => void] {
  const key = `bobr-folds:${listId ?? ''}`;
  const [saved, save] = useStored<string[]>(key, NONE);
  return useMemo(() => {
    const folded = new Set(listId === undefined ? NONE : keysOf(saved));
    return [folded, (group: string, fold: boolean) => {
      if (listId === undefined) return;
      // From what is stored now, as onToggle above reads it.
      const next = new Set(keysOf(stored<string[]>(key, NONE).get()));
      if (fold) next.add(group);
      else next.delete(group);
      save([...next]);
    }];
  }, [listId, saved, save, key]);
}
