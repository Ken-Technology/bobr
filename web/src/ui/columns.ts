// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// useColumns is which columns a list shows. The keys a person hid are kept in localStorage under the list's id, so
// they are still hidden after a reload, and every table that shares the id (a list drawn as one table per group)
// shows and hides the same columns at once. It returns the columns to draw and the props of the list's ColumnsMenu.
// The menu names a column by its label, else its text header, else its key. A column with no name at all (an empty
// header and no label: a row's actions) cannot be hidden, as a box without a name would hide it.
// useDensity is the list's row height, kept the same way: comfortable until a person picks compact in the
// LayoutMenu beside the columns menu.
import { useMemo } from 'react';
import { stored, useStored } from '../lib/stored';
import type { ColumnsMenuProps } from './ColumnsMenu';
import type { Column } from './DataTable';

// What DataTable's Column gains with the refreshed table (its own task): read through a wider type until both are in.
type Wide<R> = Column<R> & { label?: string; hideable?: boolean; icon?: boolean };

// Density is a list's row height: DataTable's density prop takes the same two words.
export type Density = 'comfortable' | 'compact';

const NONE: string[] = [];

// keysOf reads a stored value as the hidden keys; anything else in storage is nothing hidden.
const keysOf = (saved: unknown): string[] => (Array.isArray(saved) ? saved.filter((k): k is string => typeof k === 'string') : NONE);
// textOf is a string with something to read in it, else nothing.
const textOf = (v: unknown): string | undefined => (typeof v === 'string' && v.trim() ? v : undefined);
// blank is a header that draws nothing.
const blank = (h: unknown): boolean => h === undefined || h === null || typeof h === 'boolean' || (typeof h === 'string' && !h.trim());

export function useColumns<R>(listId: string, columns: Column<R>[]): { columns: Column<R>[]; menu: ColumnsMenuProps } {
  const key = `bobr-cols:${listId}`;
  const [saved, save] = useStored<string[]>(key, NONE);
  return useMemo(() => {
    const wide: Wide<R>[] = columns;
    // The title is the first column that is not an icon; it, a column marked hideable: false and a column with no
    // name always show.
    const title = Math.max(0, wide.findIndex((c) => !c.icon));
    const fixed = new Set(wide.filter((c, i) => i === title || c.hideable === false || (blank(c.header) && !textOf(c.label))).map((c) => c.key));
    const hidden = new Set(keysOf(saved));
    return {
      columns: columns.filter((c) => fixed.has(c.key) || !hidden.has(c.key)),
      menu: {
        columns: wide.map((c) => ({ key: c.key, label: textOf(c.label) ?? textOf(c.header) ?? c.key, fixed: fixed.has(c.key) })),
        hidden,
        onToggle(k: string) {
          if (fixed.has(k)) return;
          // From what is stored now, not what was drawn last: a second call in the same update counts the first.
          const next = new Set(keysOf(stored<string[]>(key, NONE).get()));
          if (!next.delete(k)) next.add(k);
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
