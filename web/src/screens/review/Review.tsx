// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The review page's frame: a tab of Models, with one switch between the open items, every item and the retirement
// map, kept in the address (?status=all, ?view=retiring). Each list draws the page's one toolbar itself, the switch
// first, because the search and the filter belong to the list under it. The switch counts the queue's items, as the
// inbox counts its own.
import type { ReactNode } from 'react';
import { count } from '../../lib/format';
import { navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Segmented } from '../../ui/kit';
import { Queue, QUEUE_FIELDS, type QueueCounts } from './Queue';
import { Retiring, RETIRING_FIELDS } from './Retiring';
import { reviewHref, statusOf, viewOf } from './review';

type Show = 'open' | 'all' | 'retiring';

const SHOW: { value: Show; label: string }[] = [
  { value: 'open', label: 'Open' },
  { value: 'all', label: 'All' },
  { value: 'retiring', label: 'Retiring' },
];

// GO is what each choice writes in the address: Retiring drops ?status, Open and All drop ?view and what only the
// map reads, its window and its order.
const GO: Record<Show, Record<string, string | undefined>> = {
  open: { view: undefined, status: undefined, within: undefined, order: undefined },
  all: { view: undefined, status: 'all', within: undefined, order: undefined },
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
  // lead opens each list's toolbar: what this page shows. A choice whose count the queue has read says it.
  const lead = (counts: QueueCounts = {}) => {
    const n: Partial<Record<Show, number>> = counts;
    const options = SHOW.map((o): { value: Show; label: ReactNode } => {
      const of = n[o.value];
      return of === undefined ? o : { value: o.value, label: <>{o.label} <span className="rv-n">{count(of)}</span></> };
    });
    return <Segmented label="Show" value={show} options={options} onChange={(v) => go({ ...NO_FILTER, ...GO[v] })} />;
  };
  return (
    <>
      <SectionHeader tab="review" />
      {view === 'queue' ? <Queue query={query} lead={lead} /> : <Retiring query={query} lead={lead()} go={go} />}
    </>
  );
}
