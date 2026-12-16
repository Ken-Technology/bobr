// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Runs tab at #/evals: every run, newest first, 50 at a time, with the operation it tested, its result, what
// it cost and its status. The filter (suite:, operation:, kind:, status:) lives in the hash query, so a filtered
// list is a link: #/evals?operation=support.reply. "Show older runs" adds the next 50; a new filter starts over.
// The suites have a tab of their own (Suites.tsx).
import { type ReactElement, type ReactNode, useState } from 'react';
import { api } from '../../api/client';
import { ago, money, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate, useRoute } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBar } from '../../ui/FilterBar';
import { type Filters, filterHref, filtersFrom } from '../../ui/filter';
import { Button, Card, EmptyState, ErrorState } from '../../ui/kit';
import { importOf, recorded, type RunList, runStatus } from './evals';
import { ResultPill } from './RunResult';
import { kindWords, RUN_FACETS, type RunListItem } from './runs';
import { RunState, runHref } from './RunState';
import { StartRunButton } from './StartRun';
import './runs.css';

const RUNS = '/admin/v1/eval/runs';
// PAGE is how many runs one read asks for.
export const PAGE = 50;

// Older is the pages read past the first for one filter (key).
interface Older { key: string; runs: RunListItem[]; next?: string; read: boolean; busy: boolean; error?: unknown }
const fresh = (key: string): Older => ({ key, runs: [], read: false, busy: false });

// useRunPages reads the runs the filters match: the newest PAGE, then each older page more() asks for, appended
// in order. A new filter drops the older pages of the last one and starts over from the newest.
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
    setHeld({ ...older, busy: true, error: undefined });
    api.get<RunList>(RUNS, { ...filters, limit: PAGE, cursor: next }).then(
      (page) => setHeld((h) => (h.key !== key ? h : { key, runs: [...h.runs, ...page.runs], next: page.next_cursor, read: true, busy: false })),
      (error: unknown) => setHeld((h) => (h.key !== key ? h : { ...h, busy: false, error })),
    );
  };
  const runs: RunListItem[] | undefined = first.data && [...first.data.runs, ...older.runs];
  return { first, runs, next, more, busy: older.busy, error: older.error };
}

const COLUMNS: Column<RunListItem>[] = [
  { key: 'run', header: 'Run', cell: (r) => <a className="mono rl-id" href={runHref(r.id)}>{r.id}</a> },
  {
    key: 'suite',
    header: 'Suite',
    cell: (r) => {
      const imp = importOf(r);
      if (imp) return imp.source ? <span className="mono muted">{imp.source}</span> : null;
      return r.suite ? <a className="mono rl-suite" href={filterHref('evals', { suite: r.suite })}>{r.suite}</a> : null;
    },
  },
  { key: 'operation', header: 'Operation', cell: (r) => (r.operation ? <EntityLink kind="operation" name={r.operation} /> : null) },
  { key: 'kind', header: 'Kind', cell: (r) => kindWords(r) },
  {
    key: 'result',
    header: 'Result',
    cell: (r) => (r.verdict ? <span className="rl-res" title={r.verdict.sentence}><ResultPill verdict={r.verdict} /></span> : null),
  },
  { key: 'cost', header: 'Cost', align: 'right', cell: (r) => (recorded(r.spent_usd, r.kind === 'import') ? money(r.spent_usd) : null) },
  {
    key: 'started',
    header: 'Started',
    align: 'right',
    hidePhone: true,
    cell: (r) => <span title={`${utcStamp(r.created_at)} UTC`}>{ago(r.created_at)}</span>,
  },
  { key: 'status', header: 'Status', cell: (r) => <span className="rl-st" title={runStatus(r).text}><RunState run={r} /></span> },
];

export function Evals(): ReactElement {
  const { query } = useRoute();
  const filters = filtersFrom(query, RUN_FACETS);
  const [free, setFree] = useState('');
  const pages = useRunPages(filters);
  const filtered = Object.keys(filters).length > 0;
  const mayRun = can(useSession(), 'change');

  const onFilter = (next: Filters, text: string) => {
    setFree(text);
    navigate(filterHref('evals', next));
  };

  const footer = pages.next || pages.error ? (
    <div className="rl-more">
      {pages.next && <Button size="sm" held={pages.busy} onClick={pages.more}>Show older runs</Button>}
      {pages.error ? <span className="rl-err">Older runs could not be read.</span> : null}
    </div>
  ) : undefined;

  let body: ReactNode = null;
  if (pages.first.error) {
    body = <ErrorState error={pages.first.error} onRetry={pages.first.reload} />;
  } else if (pages.runs && !pages.runs.length && !filtered) {
    // A person who may start a run is shown the button that does; one who may only read, the command a key that
    // may change runs would use.
    body = mayRun ? (
      <EmptyState title="No runs yet" action={<StartRunButton variant="primary" />}>
        <p>Pick a suite, the side to test and the cases.</p>
      </EmptyState>
    ) : (
      <EmptyState title="No runs yet">
        <p>A person with the change role starts a run here. From the CLI, with a key that may change runs:</p>
        <div className="ev-cmd"><code>bobr eval run --suite &lt;name&gt; --candidate variant:default</code></div>
      </EmptyState>
    );
  } else if (pages.runs) {
    body = (
      <Card className="ev-card rl-card">
        <DataTable rows={pages.runs} columns={COLUMNS} rowKey={(r) => r.id} label="Runs" empty="No runs match this filter." footer={footer} />
      </Card>
    );
  }

  return (
    <div className="ev-page">
      <SectionHeader
        tab="evals"
        actions={<><StartRunButton variant="primary" /><a className="btn out sm" href={href('drift')}>Verdict drift</a></>}
      />
      <div className="scroll">
        <div className="content ev-content">
          <div className="rl-filter">
            <FilterBar facets={RUN_FACETS} value={filters} free={free} onChange={onFilter} placeholder="Filter runs" />
            {free.trim() !== '' && <p className="rl-hint">Filter with suite:, operation:, kind: or status:.</p>}
          </div>
          {body}
        </div>
      </div>
    </div>
  );
}
