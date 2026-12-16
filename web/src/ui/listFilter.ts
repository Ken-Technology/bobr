// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// useListFilter is a list's filter kept in the address, as the Operations and Models lists keep theirs: each
// facet's value under its key and the free text under q, so Back and a shared link keep it. scope is the filter
// as text: a list passes it to useSelection, so a new filter starts the ticks over and a bulk action never
// reaches a row the filter hides.
import { navigate, useRoute } from '../shell/route';
import { type Facet, filterHref, type Filters, filtersFrom, formatFilter } from './filter';

export interface ListFilter {
  filters: Filters; // the facets' values in the address
  q: string; // the free text
  filtering: boolean; // a facet or the text is set
  scope: string; // the filter as text, for useSelection
  clear: string; // the list's address with no filter, for "Clear the filter"
  onChange(filters: Filters, free: string): void; // FilterBar's onChange
}

export function useListFilter(path: string, facets: Facet[]): ListFilter {
  const { query } = useRoute();
  const filters = filtersFrom(query, facets);
  const q = query.get('q') ?? '';
  return {
    filters,
    q,
    filtering: Object.keys(filters).length > 0 || q.trim() !== '',
    scope: formatFilter(filters, q),
    clear: filterHref(path, {}),
    onChange: (f, free) => navigate(filterHref(path, { ...f, q: free })),
  };
}

// matchesText says whether the free text q is in any of fields, case aside; an empty q matches every row.
export function matchesText(q: string, ...fields: (string | undefined)[]): boolean {
  const t = q.trim().toLowerCase();
  return !t || fields.some((s) => !!s && s.toLowerCase().includes(t));
}
