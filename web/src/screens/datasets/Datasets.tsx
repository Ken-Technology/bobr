// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The datasets list: every dataset of the project with its counts of live cases by side. Counts are
// aggregates, so every reader sees them; case text is never shown here. A person with the change role
// ticks datasets to give them one description or delete them, or one to rename it (DatasetsBulk.tsx). A
// filter in the address narrows it by kind, operation or text.
import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import type { Facet } from '../../ui/filter';
import { FilterBar } from '../../ui/FilterBar';
import { Card, EmptyState, ErrorState } from '../../ui/kit';
import { matchesText, useListFilter } from '../../ui/listFilter';
import { type Dataset, datasetActions } from './DatasetsBulk';

type DatasetList = components['schemas']['DatasetList'];

const casesText = (n: number) => (n === 1 ? '1 case' : `${count(n)} cases`);

// A phone shows the name with the counts by side under it (ds-sub), and the cases beside it.
const COLUMNS: Column<Dataset>[] = [
  {
    key: 'dataset', header: 'Dataset', cell: (d) => (
      <span className="ds-first">
        <span className="mono ds-name"><a className="ent" href={href('datasets', d.name)}>{d.name}</a></span>
        <span className="ds-sub muted">{`${count(d.dev)} dev · ${count(d.holdout)} held out`}</span>
      </span>
    ),
  },
  { key: 'kind', header: 'Kind', hidePhone: true, cell: (d) => <span className="muted">{d.kind}</span> },
  {
    key: 'operation', header: 'Operation', mono: true, hidePhone: true,
    cell: (d) => d.operation || (d.rubric ? <span className="muted">Rubric {d.rubric}</span> : ''),
  },
  { key: 'cases', header: 'Cases', align: 'right', phoneAside: true, cell: (d) => casesText(d.cases) },
  { key: 'dev', header: 'Dev', align: 'right', hidePhone: true, cell: (d) => <span className="muted">{count(d.dev)} dev</span> },
  { key: 'holdout', header: 'Held out', align: 'right', hidePhone: true, cell: (d) => <span className="muted">{count(d.holdout)} held out</span> },
];

export function Datasets() {
  const { data, error, reload } = useApi<DatasetList>('/admin/v1/eval/datasets');
  const session = useSession();
  const changer = can(session, 'change');
  const list = data?.datasets ?? [];
  const facets: Facet[] = [
    { key: 'kind', label: 'kind', values: ['cases', 'labels'] },
    { key: 'operation', label: 'operation', values: [...new Set(list.flatMap((d) => (d.operation ? [d.operation] : [])))].sort() },
  ];
  const filter = useListFilter('datasets', facets);
  const shown = list.filter((d) => (!filter.filters.kind || d.kind === filter.filters.kind)
    && (!filter.filters.operation || d.operation === filter.filters.operation)
    && matchesText(filter.q, d.name, d.description, d.operation, d.rubric));
  const sel = useSelection(filter.scope, shown.map((d) => d.name));
  const picked = shown.filter((d) => sel.selected.has(d.name));
  const bulk = useBulk({ noun: 'datasets', actions: datasetActions({ admin: can(session, 'admin') }), picked, onClear: sel.clear, reload });
  let body;
  // A reload after a write keeps the rows it has until the answer comes.
  if (error) body = <ErrorState error={error} onRetry={reload} />;
  else if (!data) body = null;
  else if (!list.length) {
    body = <EmptyState title="No datasets yet">Create one with bobr dataset create &lt;name&gt; --op &lt;operation&gt;.</EmptyState>;
  } else {
    body = (
      <>
        <div className="ds-filter">
          <FilterBar facets={facets} value={filter.filters} free={filter.q} placeholder="Filter datasets" onChange={filter.onChange} />
        </div>
        <Card className="ds-list">
          {changer && bulk.bar}
          <DataTable label="Datasets" rows={shown} columns={COLUMNS} rowKey={(d) => d.name}
            selected={changer ? sel.selected : undefined} onSelect={changer ? sel.onSelect : undefined}
            empty={<EmptyState title="No datasets match." action={<a className="link" href={filter.clear}>Clear the filter</a>} />} />
        </Card>
      </>
    );
  }
  // The banner and the drawer sit outside body, so deleting the last dataset still says so above the empty state.
  return (
    <>
      <SectionHeader tab="datasets" />
      <div className="scroll">
        <div className="content">{bulk.banner}{body}{bulk.drawer}</div>
      </div>
    </>
  );
}
