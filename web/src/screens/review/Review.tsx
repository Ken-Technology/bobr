// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The review page's frame: the catalog tabs, and the choice between the queue and the retirement map,
// kept in the address.
import { navigate } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { Segmented } from '../../ui/kit';
import { CATALOG_TABS } from '../catalog/catalog';
import { Queue, StatusControl } from './Queue';
import { Retiring, WithinControl } from './Retiring';
import { reviewHref, type View, viewOf } from './review';

const VIEWS: { value: View; label: string }[] = [
  { value: 'queue', label: 'Queue' },
  { value: 'retiring', label: 'Retiring' },
];

export function Review({ query }: { query: URLSearchParams }) {
  const view = viewOf(query);
  const go = (changes: Record<string, string | undefined>) => navigate(reviewHref(query, changes));
  return (
    <>
      <SectionHeader tab="catalog" />
      <SubTabs label="Catalog" value="review" tabs={CATALOG_TABS} />
      <div className="scroll">
        <div className="content rv-stack">
          <div className="rv-bar">
            <Segmented label="View" value={view} options={VIEWS} onChange={(v) => go({ view: v === 'queue' ? undefined : v })} />
            <span className="sp" />
            {view === 'queue' ? <StatusControl query={query} go={go} /> : <WithinControl query={query} go={go} />}
          </div>
          {view === 'queue' ? <Queue query={query} /> : <Retiring query={query} />}
        </div>
      </div>
    </>
  );
}
