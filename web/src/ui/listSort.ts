// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the tables on the page can be sorted by, for the one place a phone offers it: the toolbar's Filters sheet
// (ui/Toolbar.tsx). A DataTable says here which of its columns sort and which one is on, a toolbar reads it and
// draws the buttons, and a press goes back to the table, which sorts as a press on its own header does. The
// table and the toolbar are siblings a screen draws, so neither can hand the other a prop: this is where they
// meet. A table says nothing new when its columns and its sort are as it last said.
import { type ReactNode, useSyncExternalStore } from 'react';

// ListSort is one table's sorting: the columns a phone row shows that sort, in the table's order.
export interface ListSort {
  label: string; // the table's label, which a list's toolbar shares
  table: HTMLTableElement; // the table, to tell which toolbar's list it is
  columns: { key: string; header: ReactNode; on: boolean; desc: boolean }[];
  // What a press on that column's header does now: a reader may hold a ListSort said draws ago, so the table
  // gives one that calls what it sorts with at the press, not at the draw that said it.
  sortBy(key: string): void;
}

const tables = new Map<string, { sort: ListSort; same: string }>();
const heard = new Set<() => void>();
let version = 0;

function changed(): void {
  version += 1;
  for (const fn of [...heard]) fn();
}

// saySort is a table's word: id is the table's own, sort what it sorts by now (undefined when it is gone or sorts
// by nothing), and same a text that is equal while a reader would draw the same buttons.
export function saySort(id: string, sort: ListSort | undefined, same = ''): void {
  const was = tables.get(id);
  if (!sort) {
    if (was && tables.delete(id)) changed();
    return;
  }
  tables.set(id, { sort, same });
  if (!was || was.same !== same || was.sort.table !== sort.table) changed();
}

function subscribe(fn: () => void): () => void {
  heard.add(fn);
  return () => {
    heard.delete(fn);
  };
}

const never = (): (() => void) => () => undefined;

// useListSorts is every table's sorting, read again when one of them says something new. A reader that is off
// (a toolbar on a wide screen, which draws no sort) gets none and is never drawn again for a table's sake.
export function useListSorts(on = true): ListSort[] {
  useSyncExternalStore(on ? subscribe : never, () => (on ? version : 0));
  return on ? [...tables.values()].map((t) => t.sort) : [];
}
