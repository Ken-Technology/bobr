// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// useColumns is which columns a list shows. The keys a person hid are kept in localStorage under the list's id, so
// they are still hidden after a reload, and every table that shares the id (a list drawn as one table per group)
// shows and hides the same columns at once. It returns the columns to draw and the props of the list's ColumnsMenu.
import { useMemo } from 'react';
import { useStored } from '../lib/stored';
import type { ColumnsMenuProps } from './ColumnsMenu';
import type { Column } from './DataTable';

// What DataTable's Column gains with the refreshed table (its own task): read through a wider type until both are in.
type Wide<R> = Column<R> & { label?: string; hideable?: boolean; icon?: boolean };

const NONE: string[] = [];

export function useColumns<R>(listId: string, columns: Column<R>[]): { columns: Column<R>[]; menu: ColumnsMenuProps } {
  const key = `bobr-cols:${listId}`;
  const [saved, save] = useStored<string[]>(key, NONE);
  return useMemo(() => {
    const wide: Wide<R>[] = columns;
    // The title is the first column that is not an icon; it and a column marked hideable: false always show.
    const title = Math.max(0, wide.findIndex((c) => !c.icon));
    const fixed = new Set(wide.filter((c, i) => i === title || c.hideable === false).map((c) => c.key));
    const hidden = new Set(Array.isArray(saved) ? saved.filter((k): k is string => typeof k === 'string') : NONE);
    return {
      columns: columns.filter((c) => fixed.has(c.key) || !hidden.has(c.key)),
      menu: {
        columns: wide.map((c) => ({ key: c.key, label: c.label ?? (typeof c.header === 'string' ? c.header : c.key), fixed: fixed.has(c.key) })),
        hidden,
        onToggle(k: string) {
          if (fixed.has(k)) return;
          const next = new Set(hidden);
          if (!next.delete(k)) next.add(k);
          save([...next]);
        },
        onReset() {
          save([]);
        },
      },
    };
  }, [columns, saved, save]);
}
