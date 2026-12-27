// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Runs tab at #/evals: every run, newest first, 50 at a time, with the operation it tested, its result, what
// it cost and its status. It is built as the Traces list is: one toolbar, the kit's table with the status mark
// first, and ListBody for loading, error, empty and the count ("50 loaded" while older runs remain, since the
// server gives no total, then "120 runs"). The filters (suite, operation, kind, status) are
// added in the toolbar and live in the hash query under their keys, so a filtered list is a link:
// #/evals?operation=support.reply. The server filters and pages the list: "Show older runs" adds the next 50, and
// a new filter starts over. The suites have a tab of their own (Suites.tsx).
import { type ReactElement, useState } from 'react';
import { api } from '../../api/client';
import { ago, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip, CostChip } from '../../ui/Chip';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { useColumns, useDensity } from '../../ui/columns';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import type { Filters } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { useListFilter } from '../../ui/listFilter';
import { fromAddress, toAddress } from '../../ui/listTools';
import { statusOf } from '../../ui/status';
import { Toolbar } from '../../ui/Toolbar';
import { importOf, recorded, type RunList } from './evals';
import { kindWords, RUN_FACETS, type RunListItem } from './runs';
import { RunState, runHref } from './RunState';
import { StartRunButton } from './StartRun';
import { RESULT_TONE, RESULT_WORDS } from './verdicts';
import './runs.css';

const RUNS = '/admin/v1/eval/runs';
// PAGE is how many runs one read asks for.
export const PAGE = 50;

// Older is the pages read past the first for one filter (key). list numbers the list they belong to: each start
// over gets a new number, so the answer to a page asked of an earlier list is told from this one's, also when
// the filter is the same again.
interface Older { key: string; list: number; runs: RunListItem[]; next?: string; read: boolean; busy: boolean; error?: unknown }
let lists = 0;
const fresh = (key: string): Older => ({ key, list: ++lists, runs: [], read: false, busy: false });

// useRunPages reads the runs the filters match: the newest PAGE, then each older page more() asks for, appended
// in order. A new filter drops the older pages of the last one and starts over from the newest. So does coming
// back to an earlier filter: a page still being read for it then is dropped when it answers, since it follows
// pages this list does not hold.
function useRunPages(filters: Filters) {
  const key = JSON.stringify(filters);
  const first = useApi<RunList>(RUNS, { ...filters, limit: PAGE });
  const [held, setHeld] = useState<Older>(() => fresh(key));
  // Forget the older pages as soon as the filter changes, so coming back to an earlier filter starts over too.
  if (held.key !== key) setHeld(fresh(key));
  const older = held.key === key ? held : fresh(key);
  const next = older.read ? older.next : first.data?.next_cursor;
  const more = () => {
    if (!next || older.busy) return;
    const { list } = older;
    setHeld({ ...older, busy: true, error: undefined });
    api.get<RunList>(RUNS, { ...filters, limit: PAGE, cursor: next }).then(
      (page) => setHeld((h) => (h.list !== list ? h : { ...h, runs: [...h.runs, ...page.runs], next: page.next_cursor, read: true, busy: false })),
      (error: unknown) => setHeld((h) => (h.list !== list ? h : { ...h, busy: false, error })),
    );
  };
  const runs: RunListItem[] | undefined = first.data && [...first.data.runs, ...older.runs];
  return { first, runs, next, more, busy: older.busy, error: older.error };
}

// FIELDS are the filters GET /admin/v1/eval/runs takes, as Add filter offers them: runs.ts's facets with the labels
// a person reads. A status reads as its mark does ("Done"), and the panel starts on the failed runs. The server
// takes no text, so the list has no search field.
const LABELS: Record<string, string> = { suite: 'Suite', operation: 'Operation', kind: 'Kind', status: 'Status' };
const FIELDS: FilterField[] = RUN_FACETS.map((f) => ({
  ...f,
  label: LABELS[f.key] ?? f.label,
  ...(f.key === 'status' ? { first: 'failed', format: (v: string) => statusOf(v).word } : {}),
}));

// On a phone a row holds six cells: the status and the run, Started at the end of the first line, then the suite,
// the result and the cost. A chip says what it is, so none shows its column's label.
const COLUMNS: Column<RunListItem>[] = [
  {
    key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
    cell: (r) => <RunState run={r} />,
  },
  { key: 'run', header: 'Run', cell: (r) => r.id },
  {
    key: 'suite',
    header: 'Suite',
    phone: 'line',
    phoneLabel: false,
    cell: (r) => {
      const imp = importOf(r);
      if (imp) return imp.source ? <span className="mono muted">{imp.source}</span> : null;
      // The suite's tag opens the list filtered to the suite: a suite has no page of its own.
      return r.suite ? <EntityLink kind="suite" name={r.suite} variant="tag" /> : null;
    },
  },
  {
    key: 'operation', header: 'Operation', phone: 'hide',
    cell: (r) => (r.operation ? <EntityLink kind="operation" name={r.operation} variant="tag" /> : null),
  },
  { key: 'kind', header: 'Kind', phone: 'hide', cell: (r) => kindWords(r) },
  {
    key: 'result',
    header: 'Result',
    phone: 'line',
    phoneLabel: false,
    cell: (r) => (r.verdict
      ? <Chip className="rl-res" tone={RESULT_TONE[r.verdict.result]} title={r.verdict.sentence}>{RESULT_WORDS[r.verdict.result]}</Chip>
      : null),
  },
  {
    // phone is said here, not left to the default: this is the seventh column, and a table that places any column
    // with phone leaves one past the sixth off a phone unless it says where it goes (ui/DataTable.tsx, places).
    key: 'cost', header: 'Cost', phone: 'line', phoneLabel: false,
    cell: (r) => (recorded(r.spent_usd, r.kind === 'import') ? <CostChip usd={r.spent_usd} /> : null),
  },
  {
    key: 'started', header: 'Started', align: 'right', phone: 'end',
    cell: (r) => <span title={`${utcStamp(r.created_at)} UTC`}>{ago(r.created_at)}</span>,
  },
];

export function Evals(): ReactElement {
  // The address is the state: the four filters under their keys, sent to the server as they are.
  const address = useListFilter('evals', FIELDS);
  const pages = useRunPages(address.filters);
  const filtered = Object.keys(address.filters).length > 0;
  const mayRun = can(useSession(), 'change');
  const [density, setDensity] = useDensity('eval-runs');
  const cols = useColumns('eval-runs', COLUMNS);
  const rows = pages.runs ?? [];
  // A project with no run yet: the state holds the one filled button, so the header and the toolbar stand back.
  const firstUse = pages.runs !== undefined && !rows.length && !filtered;

  return (
    <div className="ev-page">
      <SectionHeader
        tab="evals"
        actions={<><Button size="sm" href={href('drift')}>Verdict drift</Button>{!firstUse && <StartRunButton variant="primary" />}</>}
      />
      {!firstUse && (
        <Toolbar label="Runs" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
          <FilterBuilder fields={FIELDS} value={fromAddress(address.filters, '', FIELDS)}
            onChange={(terms) => address.onChange(toAddress(terms, '', FIELDS).filters, '')} />
        </Toolbar>
      )}
      <ListBody
        label="Runs"
        density={density}
        loading={pages.runs === undefined && !pages.first.error}
        error={pages.first.error ?? pages.error}
        onRetry={pages.first.error ? pages.first.reload : pages.more}
        count={rows.length}
        noun={['run', 'runs']}
        filtered={filtered}
        onClear={() => navigate(address.clear)}
        empty={{
          icon: 'eval',
          title: 'No runs yet',
          body: `A run tests one side of an operation on a suite's cases. ${mayRun ? 'Pick a suite, the side to test and the cases.' : 'A person with the change role starts one here.'}`,
          action: mayRun ? <StartRunButton variant="primary" size="md" /> : undefined,
        }}
        onMore={pages.next ? pages.more : undefined}
        moreLabel="Show older runs"
        busy={pages.busy}
      >
        <DataTable rows={rows} columns={cols.columns} rowKey={(r) => r.id} label="Runs" rowHref={(r) => runHref(r.id)}
          stickyHeader density={density} />
      </ListBody>
    </div>
  );
}
