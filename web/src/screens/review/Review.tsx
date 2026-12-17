// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The review page's frame: the catalog tabs, and one switch between the open items, every item and the retirement
// map, kept in the address (?status=all, ?view=retiring).
import { navigate } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { Segmented } from '../../ui/kit';
import { CATALOG_TABS } from '../catalog/catalog';
import { Queue } from './Queue';
import { Retiring, WithinControl } from './Retiring';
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

export function Review({ query }: { query: URLSearchParams }) {
  const view = viewOf(query);
  const show: Show = view === 'retiring' ? 'retiring' : statusOf(query);
  const go = (changes: Record<string, string | undefined>) => navigate(reviewHref(query, changes));
  return (
    <>
      <SectionHeader tab="catalog" />
      <SubTabs label="Catalog" value="review" tabs={CATALOG_TABS} />
      <div className="scroll">
        <div className="content rv-stack">
          <div className="rv-bar">
            <Segmented label="Show" value={show} options={SHOW} onChange={(v) => go(GO[v])} />
            <span className="sp" />
            {view === 'retiring' && <WithinControl query={query} go={go} />}
          </div>
          {view === 'queue' ? <Queue query={query} /> : <Retiring query={query} />}
        </div>
      </div>
    </>
  );
}
