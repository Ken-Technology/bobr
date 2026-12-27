// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// useListFilter is a list's filter kept in the address, as the Operations and Models lists keep theirs: each
// facet's value under its key and the free text under q, so Back and a shared link keep it. scope is the filter
// as text: a list passes it to useSelection, so a new filter starts the ticks over and a bulk action never
// reaches a row the filter hides. A list whose rows the browser filters itself, on the toolbar's search field
// and filter builder, reads and writes this address through useListTools (ui/listTools.tsx).
import { navigate, replaceHash, useRoute } from '../shell/route';
import { type Facet, filterHref, type Filters, filtersFrom, formatFilter } from './filter';

export interface ListFilter {
  filters: Filters; // the facets' values in the address
  q: string; // the free text
  filtering: boolean; // a facet or the text is set
  scope: string; // the filter as text, for useSelection
  clear: string; // the list's address with no filter, for "Clear the filter"
  // FilterBar's onChange: a new step in the history. With 'replace' the address changes in place, as it does
  // while a person types: Back then skips the half-typed text.
  onChange(filters: Filters, free: string, how?: 'replace'): void;
}

// ListFilterOptions: keep names the address parameters that are no part of the filter and stay through a change
// of it and through clear, such as a sort order or an open tab. Every other parameter is dropped, as before.
export interface ListFilterOptions { keep?: string[] }

export function useListFilter(path: string, facets: Facet[], options?: ListFilterOptions): ListFilter {
  const { query } = useRoute();
  const filters = filtersFrom(query, facets);
  const q = query.get('q') ?? '';
  const kept: Filters = {};
  for (const key of options?.keep ?? []) {
    const v = query.get(key);
    if (v) kept[key] = v;
  }
  return {
    filters,
    q,
    filtering: Object.keys(filters).length > 0 || q.trim() !== '',
    scope: formatFilter(filters, q),
    clear: filterHref(path, kept),
    onChange: (f, free, how) => (how === 'replace' ? replaceHash : navigate)(filterHref(path, { ...kept, ...f, q: free })),
  };
}

// matchesText says whether the free text q is in any of fields, case aside; an empty q matches every row.
export function matchesText(q: string, ...fields: (string | undefined)[]): boolean {
  const t = q.trim().toLowerCase();
  return !t || fields.some((s) => !!s && s.toLowerCase().includes(t));
}
