// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A list's sort in the address, written the way the Traces list writes it: ?order=released is the column
// ascending, ?order=-released descending, and the list's own first order is no parameter at all. The Models,
// the Vendors and the Catalog lists read and write it here, so a reload, Back and a copied link keep the order.
import type { Sort } from '../../ui/DataTable';

// sortOf is the sort an address asks for: first for no order, or for one that names no column of keys.
export function sortOf(order: string | null | undefined, keys: readonly string[], first: Sort): Sort {
  if (!order) return first;
  const desc = order.startsWith('-');
  const key = desc ? order.slice(1) : order;
  return keys.includes(key) ? { key, dir: desc ? 'desc' : 'asc' } : first;
}

// orderOf is a sort as the address holds it; undefined for first, which the address leaves out.
export function orderOf(s: Sort, first: Sort): string | undefined {
  if (s.key === first.key && s.dir === first.dir) return undefined;
  return s.dir === 'desc' ? `-${s.key}` : s.key;
}

// paramHref is hash with its parameter key set to value, or taken away for undefined; every other parameter
// stays. A switch a person sets on a page (a card's Show) is written with it, as the order is.
export function paramHref(hash: string, key: string, value: string | undefined): string {
  const at = hash.indexOf('?');
  const path = at < 0 ? hash : hash.slice(0, at);
  const query = new URLSearchParams(at < 0 ? '' : hash.slice(at + 1));
  if (value === undefined) query.delete(key);
  else query.set(key, value);
  const q = query.toString();
  return (path || '#/') + (q ? `?${q}` : '');
}

// orderHref is hash with its order set to order, or taken away for undefined; every other parameter stays.
export function orderHref(hash: string, order: string | undefined): string {
  return paramHref(hash, 'order', order);
}
