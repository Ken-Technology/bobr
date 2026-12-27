// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The review page's frame: the catalog's scope switch, then one switch between the open items, every item and the
// retirement map, kept in the address (?status=all, ?view=retiring). Each list draws the page's one toolbar itself,
// these two switches first, because the search and the filter belong to the list under it.
import { navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Segmented } from '../../ui/kit';
import { CATALOG_TABS } from '../catalog/catalog';
import { Queue, QUEUE_FIELDS } from './Queue';
import { Retiring, RETIRING_FIELDS } from './Retiring';
import { reviewHref, statusOf, viewOf } from './review';

type Show = 'open' | 'all' | 'retiring';

const SHOW: { value: Show; label: string }[] = [
  { value: 'open', label: 'Open' },
  { value: 'all', label: 'All' },
  { value: 'retiring', label: 'Retiring' },
];

// GO is what each choice writes in the address: Retiring drops ?status, Open and All drop ?view.
const GO: Record<Show, Record<string, string | undefined>> = {
  open: { view: undefined, status: undefined },
  all: { view: undefined, status: 'all' },
  retiring: { view: 'retiring', status: undefined },
};

// NO_FILTER takes the search and the filter out of the address. The queue and the retirement map share this
// page's address, and what was typed over one list means nothing over the other: a new Show starts unfiltered.
const NO_FILTER: Record<string, undefined> = Object.fromEntries(
  ['q', ...QUEUE_FIELDS.map((f) => f.key), ...RETIRING_FIELDS.map((f) => f.key)].map((k) => [k, undefined]),
);

export function Review({ query }: { query: URLSearchParams }) {
  const view = viewOf(query);
  const show: Show = view === 'retiring' ? 'retiring' : statusOf(query);
  const go = (changes: Record<string, string | undefined>) => navigate(reviewHref(query, changes));
  // lead opens each list's toolbar: the catalog's pages, then what this page shows.
  const lead = (
    <>
      <Segmented<string> className="pk-hide" label="Catalog" value="review" options={CATALOG_TABS}
        onChange={(v) => navigate(CATALOG_TABS.find((t) => t.value === v)!.href)} />
      <Segmented label="Show" value={show} options={SHOW} onChange={(v) => go({ ...NO_FILTER, ...GO[v] })} />
    </>
  );
  return (
    <>
      <SectionHeader tab="catalog" />
      {view === 'queue' ? <Queue query={query} lead={lead} /> : <Retiring query={query} lead={lead} go={go} />}
    </>
  );
}
