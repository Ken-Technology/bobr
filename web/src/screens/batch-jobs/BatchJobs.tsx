// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The batch jobs, newest first, built like the Traces list: one toolbar (Jobs or Targets, the search, the State
// and Operation filters, the columns and the row height) over ListBody and the kit's table. The server pages the
// jobs and applies the address's exact state and operation; the plain words narrow the jobs loaded so far.
// Read only: jobs are made by the CLI, the API and the SDKs.
import { useEffect, useState } from 'react';
import { api } from '../../api/client';
import { count, money } from '../../lib/format';
import { href, navigate } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { CostChip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { filterHref, filtersFrom } from '../../ui/filter';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, EmptyState, Segmented } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { doneOf, etaOf, type Job, type JobPage, lanesOf, shortId, when } from './batch';

const LIST = '/admin/v1/batch/jobs';
const GUIDE = 'https://github.com/Ken-Technology/bobr/blob/main/docs/batch.md';
const HEDGE = 'Paid for late answers that lost to a faster lane';
const ETA = 'Time left, projected from the rows done so far';
// The states of a job, as the list route takes them.
const STATES = ['running', 'canceling', 'completed', 'canceled', 'draft'];
// The list's two filters. Both take "is" only, so the address holds each under its own key and the route can be
// asked with it. A state reads as the kit's status word.
const JOB_FIELDS: ListField<Job>[] = [
  { key: 'state', label: 'State', values: STATES, words: Object.fromEntries(STATES.map((s) => [s, statusOf(s).word])), get: (j) => j.state },
  { key: 'operation', label: 'Operation', get: (j) => j.operation },
];
// What the plain words search; the id holds the short id.
const jobText = (j: Job) => [j.id, j.operation, j.created_by];
const NOUN = ['batch job', 'batch jobs'] as const;
// The count's word while older jobs wait on the server: "2 batch jobs loaded".
const LOADED: [string, string] = ['batch job loaded', 'batch jobs loaded'];

const EMPTY: ListEmpty = {
  icon: 'stack',
  title: 'No batch jobs yet',
  body: <>Jobs are created with <span className="mono">bobr batch submit</span>, the API or an SDK.</>,
  action: <Button href={GUIDE} newTab icon="ext">Read how to send a batch</Button>,
};

// BatchTabs are the two parts of Calls > Batch, the row under its header: the jobs here and the
// targets screen.
export function BatchTabs({ on }: { on: 'jobs' | 'targets' }) {
  return (
    <SubTabs
      label="Batch"
      value={on}
      tabs={[
        { value: 'jobs', label: 'Jobs', href: href('batch') },
        { value: 'targets', label: 'Targets', href: href('batch-targets') },
      ]}
    />
  );
}

const SCOPES = [
  { value: 'jobs', label: 'Jobs', href: href('batch') },
  { value: 'targets', label: 'Targets', href: href('batch-targets') },
];

// BatchScope is the two parts of Calls > Batch as the toolbar's first control: the jobs and the targets.
export function BatchScope({ on }: { on: 'jobs' | 'targets' }) {
  return (
    <Segmented<string> className="pk-hide" label="Scope" value={on} options={SCOPES}
      onChange={(v) => navigate(SCOPES.find((s) => s.value === v)!.href)} />
  );
}

// DoneBar is the rows done over all rows, as a bar and "38 of 100".
export function DoneBar({ job }: { job: Job }) {
  const { done, total } = doneOf(job);
  const pct = total > 0 ? Math.min(100, (done / total) * 100) : 0;
  return (
    <div className="bj-done">
      <div className="bj-track" aria-hidden="true">
        <div className="bj-fill" style={{ width: `${pct}%` }} />
      </div>
      <span className="bj-done-t num">{`${count(done)} of ${count(total)}`}</span>
    </div>
  );
}

// Lanes is the rows per lane, "sync 30 batch 70"; nothing for a job that has run no row.
export function Lanes({ job }: { job: Job }) {
  const lanes = lanesOf(job);
  if (!lanes.length) return null;
  return (
    <span className="bj-lanes">
      {lanes.map((l) => (
        <span key={l.lane} className={`bj-lane lane-${l.lane}`}>{`${l.lane} ${count(l.rows)}`}</span>
      ))}
    </span>
  );
}

// columnsAt are the table's columns; now is what the deadline and the ETA are read against. A cell with
// nothing answers null, which the table draws as its dash.
function columnsAt(now: Date): Column<Job>[] {
  return [
    // The icon column is as narrow as its mark, so its header is for a screen reader and the columns menu.
    { key: 'state', header: <span role="img" aria-label="State" />, label: 'State', icon: true, hideable: false, cell: (j) => <StatusMark value={j.state} /> },
    { key: 'job', header: 'Job', mono: true, cell: (j) => shortId(j.id) },
    { key: 'operation', header: 'Operation', phone: 'line', phoneLabel: false, cell: (j) => <EntityLink kind="operation" name={j.operation} variant="tag" /> },
    { key: 'done', header: 'Done', phone: 'line', cell: (j) => <DoneBar job={j} /> },
    { key: 'lanes', header: 'Lanes', phone: 'hide', cell: (j) => (lanesOf(j).length ? <Lanes job={j} /> : null) },
    { key: 'cost', header: 'Cost', phone: 'end', phoneLabel: false, cell: (j) => <CostChip usd={j.cost_usd} /> },
    { key: 'savings', header: 'Savings', align: 'right', phone: 'hide', cell: (j) => money(j.savings_usd) },
    { key: 'hedge', header: <span title={HEDGE}>Hedge tax</span>, label: 'Hedge tax', align: 'right', phone: 'hide', cell: (j) => money(j.superseded_usd) },
    // A phone row holds six columns, counted as the table lists them, so the ninth says it stays.
    { key: 'deadline', header: 'Deadline', phone: 'line', cell: (j) => (j.deadline_at ? when(j.deadline_at, now) : null) },
    { key: 'eta', header: <span title={ETA}>ETA</span>, label: 'ETA', phone: 'hide', cell: (j) => etaOf(j, now, 'short') ?? null },
  ];
}

interface Pages { key: string; jobs: Job[]; next: string; error?: unknown; more?: unknown }

export function BatchJobs({ query }: { query: URLSearchParams }) {
  // What the route is asked: the address's exact state and operation, under the keys useListTools writes. A
  // state the route does not know is left out, as before: the list shows every job.
  const asked = filtersFrom(query, JOB_FIELDS);
  if (asked.state && !STATES.includes(asked.state)) delete asked.state;
  // What a page of jobs belongs to.
  const key = filterHref('batch', asked);
  const [pages, setPages] = useState<Pages | null>(null);
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let live = true;
    api.get<JobPage>(LIST, asked).then(
      (p) => live && setPages({ key, jobs: p.jobs ?? [], next: p.next_cursor ?? '' }),
      (error: unknown) => live && setPages({ key, jobs: [], next: '', error }),
    );
    return () => {
      live = false;
    };
    // key holds the filters, so the effect runs again only when they change.
  }, [key, tick]);

  const current = pages?.key === key ? pages : null;
  const more = async () => {
    if (!current?.next) return;
    setBusy(true);
    try {
      const p = await api.get<JobPage>(LIST, { ...asked, cursor: current.next });
      setPages((s) => (s && s.key === key ? { ...s, jobs: [...s.jobs, ...(p.jobs ?? [])], next: p.next_cursor ?? '', more: undefined } : s));
    } catch (e) {
      setPages((s) => (s && s.key === key ? { ...s, more: e } : s));
    } finally {
      setBusy(false);
    }
  };
  const again = () => {
    setPages(null);
    setTick((t) => t + 1);
  };

  // The toolbar reads the jobs loaded so far: the server already applied the state and the operation, so those
  // terms pass every row, and the plain words narrow what is here.
  const tools = useListTools({ path: 'batch', rows: current?.jobs, fields: JOB_FIELDS, text: jobText, noun: NOUN });
  const [density, setDensity] = useDensity('batch-jobs');
  const cols = useColumns('batch-jobs', columnsAt(new Date()));
  const next = !!current?.next;
  // The words hide every loaded job while older ones wait on the server. That is not "nothing matches": the
  // table says so itself and offers the next page.
  const waiting = next && tools.filtered && tools.count === 0;

  return (
    <div className="bj">
      <SectionHeader tab="batch" />
      <Toolbar label="Batch jobs" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <BatchScope on="jobs" />
        <SearchField {...tools.search} placeholder="Search jobs" help />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      <ListBody label="Batch jobs" density={density} loading={!current}
        error={current?.error ?? current?.more} onRetry={current?.error !== undefined ? again : () => void more()}
        {...tools.body} noun={next ? LOADED : tools.body.noun}
        filtered={tools.filtered && !next} empty={tools.filtered ? undefined : EMPTY}
        onMore={next ? () => void more() : undefined} busy={busy}>
        <DataTable label="Batch jobs" rows={tools.rows} columns={cols.columns} rowKey={(j) => j.id} rowHref={(j) => href('batch', j.id)}
          stickyHeader density={density}
          empty={waiting ? (
            <EmptyState className="sm" icon="filter" title="No job matches yet" link={{ label: 'Clear filters', href: tools.clearHref }}
              action={<Button size="sm" held={busy} onClick={() => void more()}>{busy ? 'Loading' : 'Load more'}</Button>}>
              {`Only the newest ${count(current?.jobs.length ?? 0)} are loaded, so an older job may still match.`}
            </EmptyState>
          ) : undefined} />
      </ListBody>
    </div>
  );
}
