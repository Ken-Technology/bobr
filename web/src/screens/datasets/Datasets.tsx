// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The datasets list: every dataset of the project with its counts of live cases by side. Counts are
// aggregates, so every reader sees them; case text is never shown here. A person with the change role creates
// a dataset in a sheet (NewDataset.tsx), and ticks datasets to give them one description or delete them, or
// one to rename it (DatasetsBulk.tsx). A row names the suites that run on its dataset. The search and the filters
// live in the address.
import { createContext, useContext, useMemo, useState } from 'react';
import type { components } from '../../api/schema';
import type { ApiObject } from '../../api/types';
import { count } from '../../lib/format';
import { useObjects } from '../../lib/objects';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { MoreChip } from '../../ui/MoreChip';
import { SearchField } from '../../ui/SearchField';
import { Toolbar } from '../../ui/Toolbar';
import { SUBJECTS } from '../evals/suite';
import { type Dataset, datasetActions, KIND_WORDS, kindWord } from './DatasetsBulk';
import { NewDataset } from './NewDataset';

type DatasetList = components['schemas']['DatasetList'];

const NOUN = ['dataset', 'datasets'] as const;
// What the plain words search: the name, the description, and the operation or rubric the dataset belongs to.
const text = (d: Dataset) => [d.name, d.description, d.operation, d.rubric];

// belongsTo is what a dataset's cases belong to: the operation as its tag, a labels dataset's rubric as its tag,
// and for a dataset of traces or sessions the words for them.
function belongsTo(d: Dataset) {
  if (d.operation) return <EntityLink kind="operation" name={d.operation} variant="tag" />;
  if (d.rubric) return <EntityLink kind="label" name={d.rubric} variant="tag" />;
  const words = d.subject && d.subject !== 'call' ? SUBJECTS.find((s) => s.value === d.subject)?.label : undefined;
  return words ? <span className="muted">{words}</span> : '';
}

// suitesOf is the suites that run on each dataset, by the dataset's name, each list in the suites' order by name.
function suitesOf(suites: readonly ApiObject[] | null | undefined): Map<string, string[]> {
  const by = new Map<string, string[]>();
  for (const o of suites ?? []) {
    const d = (o.spec as { dataset?: unknown } | null)?.dataset;
    if (typeof d === 'string' && d) by.set(d, [...(by.get(d) ?? []), o.name]);
  }
  for (const names of by.values()) names.sort();
  return by;
}

// UsedBy is what a row's Suites cell reads: the suites by dataset, from the list of suites the header's Suites tab
// counts, so the column costs no request of its own.
const UsedBy = createContext<Map<string, string[]>>(new Map());

// Suites names the first suite that runs on the dataset, as its tag, and counts the rest in a chip that opens the
// suites list on this dataset. A dataset no suite runs on has an empty cell.
function Suites({ d }: { d: Dataset }) {
  const names = useContext(UsedBy).get(d.name);
  if (!names?.length) return null;
  return (
    <span className="ds-suites">
      <EntityLink kind="suite" name={names[0]} variant="tag" />
      <MoreChip hidden={names.slice(1)} noun={['suite', 'suites']} href={`${href('suites')}?dataset=${encodeURIComponent(d.name)}`} opens="Suites" />
    </span>
  );
}

// A wide table has the room for the column; a phone's card keeps its six values, and the dataset's page lists them.
const SUITES: Column<Dataset> = { key: 'suites', header: 'Suites', phone: 'hide', cell: (d) => <Suites d={d} /> };

// On a phone a row is the name, then its values in one order, each after its label: the kind, what it belongs to, its
// cases and the two sides.
const COLUMNS: Column<Dataset>[] = [
  { key: 'name', header: 'Name', cell: (d) => d.name },
  // A kind is plain text in the secondary tone, as every list's Kind is.
  { key: 'kind', header: 'Kind', phone: 'line', phoneLabel: true, phoneInline: true, cell: (d) => <span className="muted">{kindWord(d.kind)}</span> },
  // The column holds an operation or, for a labels dataset, a rubric, and its head says both.
  { key: 'operation', header: 'Operation or rubric', label: 'Operation or rubric', phone: 'line', phoneLabel: true, phoneInline: true, cell: belongsTo },
  SUITES,
  { key: 'cases', header: 'Cases', align: 'right', phone: 'line', phoneLabel: true, phoneInline: true, cell: (d) => count(d.cases) },
  { key: 'dev', header: 'Dev', align: 'right', phone: 'line', phoneLabel: true, phoneInline: true, cell: (d) => count(d.dev) },
  { key: 'holdout', header: 'Held out', align: 'right', phone: 'line', phoneLabel: true, phoneInline: true, cell: (d) => count(d.holdout) },
];

// On a phone the column's header is the label of its value, one of six in a card: short, so every card breaks after it.
const PHONE_COLUMNS = COLUMNS.map((c) => (c.key === 'operation' ? { ...c, header: 'Belongs to' } : c));

export function Datasets() {
  const { data, error, loading, reload } = useApi<DatasetList>('/admin/v1/eval/datasets');
  const session = useSession();
  const changer = can(session, 'change');
  const [creating, setCreating] = useState(false);
  const list = data?.datasets;
  const suites = useObjects('suite').data;
  const usedBy = useMemo(() => suitesOf(suites), [suites]);
  const fields = useMemo<ListField<Dataset>[]>(() => {
    // With no operation to pick, the filter takes one as text: a list of none would draw an empty select.
    const operations = [...new Set((list ?? []).flatMap((d) => (d.operation ? [d.operation] : [])))].sort();
    return [
      { key: 'kind', label: 'Kind', values: ['cases', 'labels'], words: KIND_WORDS, get: (d) => d.kind },
      { key: 'operation', label: 'Operation', values: operations.length ? operations : undefined, get: (d) => d.operation },
    ];
  }, [list]);
  const tools = useListTools({ path: 'datasets', rows: list, fields, text, noun: NOUN });
  const sel = useSelection(tools.scope, tools.rows.map((d) => d.name));
  const picked = tools.rows.filter((d) => sel.selected.has(d.name));
  const bulk = useBulk({ noun: 'datasets', actions: datasetActions({ admin: can(session, 'admin') }), picked, onClear: sel.clear, reload, dock: 'foot' });
  const cols = useColumns('datasets', usePhone() ? PHONE_COLUMNS : COLUMNS);
  const [density, setDensity] = useDensity('datasets');
  // One filled button on the page: the header's while the list has rows, the empty state's when it has none.
  const none = list?.length === 0;
  // In the header it is the small button every list's header has; in the empty state the kit's own size.
  const create = (header?: boolean) => changer && <Button variant="primary" size={header ? 'sm' : 'md'} icon="plus" onClick={() => setCreating(true)}>New dataset</Button>;
  return (
    <>
      <SectionHeader tab="datasets" counts={{ datasets: list?.length }} actions={!none && create(true)} />
      {!none && (
        <Toolbar label="Datasets" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
          <SearchField {...tools.search} placeholder="Search datasets" help />
          <FilterBuilder {...tools.builder} />
        </Toolbar>
      )}
      {/* A reload after a write keeps the rows it has until the answer comes. With no dataset at all a filter left
          in the address filters nothing: the page says there is none yet, with its action. */}
      <ListBody label="Datasets" density={density} loading={loading && !list} error={error} onRetry={reload} {...tools.body}
        filtered={tools.filtered && !none}
        empty={{
          icon: 'table', title: 'No datasets yet',
          body: changer
            ? 'A dataset holds the cases a suite runs on: create one here or with bobr dataset create, then add cases from a file or from a call.'
            : 'A dataset holds the cases a suite runs on. A person with the change role creates one here or with bobr dataset create.',
          action: create() || undefined,
        }}>
        <UsedBy.Provider value={usedBy}>
          <DataTable label="Datasets" rows={tools.rows} columns={cols.columns} rowKey={(d) => d.name} rowHref={(d) => href('datasets', d.name)}
            stickyHeader density={density} selected={changer ? sel.selected : undefined} onSelect={changer ? sel.onSelect : undefined} />
        </UsedBy.Provider>
      </ListBody>
      {/* The bar of the ticked rows is docked under the list (useBulk's dock), as the mock docks it. */}
      {changer && bulk.bar}
      {bulk.banner}{bulk.drawer}
      {creating && <NewDataset taken={(list ?? []).map((d) => d.name)} onClose={() => setCreating(false)} />}
    </>
  );
}
