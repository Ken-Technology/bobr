// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A list's order kept in the address, as the trace list keeps its own: ?order=<column> sorts by that column,
// lowest first, and ?order=-<column> highest first. The list's own order is written as nothing, so a plain
// address stays plain. The browser sorts the rows: the table is given the sort and each column's own compare.
import { navigate, useRoute } from '../../shell/route';
import type { Sort } from '../../ui/DataTable';

// orderOf is a sort as the address writes it: "name", or "-name" for highest first.
export function orderOf(s: Sort): string {
  return s.dir === 'desc' ? `-${s.key}` : s.key;
}

// sortOf reads an order of the address. One that names no column in keys (a link written by hand, a column
// since removed) reads as the list's own order.
export function sortOf(order: string | null | undefined, keys: readonly string[], own: Sort): Sort {
  if (!order) return own;
  const desc = order.startsWith('-');
  const key = desc ? order.slice(1) : order;
  return keys.includes(key) ? { key, dir: desc ? 'desc' : 'asc' } : own;
}

// orderHref is the address path with query's parameters and the order s; the list's own order is left out.
export function orderHref(path: string, query: URLSearchParams, s: Sort, own: Sort): string {
  const q = new URLSearchParams(query);
  if (s.key === own.key && s.dir === own.dir) q.delete('order');
  else q.set('order', orderOf(s));
  const text = q.toString();
  return `#/${path}${text ? `?${text}` : ''}`;
}

// useOrder is the sort a list's table shows and the handler of a press on a header: spread on DataTable. keys
// are the columns that sort, own the order the list has with nothing in the address. Every other parameter of
// the address stays as it is. A list passes "order" in its filter's keep, so a new filter keeps the order.
export function useOrder(path: string, keys: readonly string[], own: Sort): { sort: Sort; onSort(s: Sort): void } {
  const { query } = useRoute();
  return {
    sort: sortOf(query.get('order'), keys, own),
    onSort: (s) => navigate(orderHref(path, query, s, own)),
  };
}
