// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The batch jobs, newest first, built like the Traces list: one toolbar (Jobs or Targets, the search, the State
// and Operation filters, the columns and the row height, each handed to the kit, which places them; on a phone
// the search and Filters, with the switch in the Filters sheet) over ListBody and the kit's table. The server pages the
// jobs and applies the address's exact state and operation; the plain words narrow the jobs loaded so far.
// Read only: jobs are made by the CLI, the API and the SDKs.
import { useEffect, useRef, useState } from 'react';
import { api } from '../../api/client';
import { costDecimals, count } from '../../lib/format';
import { usePhone } from '../../lib/usePhone';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { filterHref, filtersFrom } from '../../ui/filter';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, Segmented } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { Progress } from '../../ui/Progress';
import { type ListField, useListTools } from '../../ui/listTools';
import { SEARCH_FORMS, SearchField } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { CostCell, costFact, costText } from '../calls/CallCost';
import { SendCall } from '../calls/SendCall';
import { deadline, doneOf, etaOf, type Job, type JobPage, lanesOf, shortId } from './batch';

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
// The route takes one exact value per key, so that is the one typed form the help offers.
const HELP = [SEARCH_FORMS.exact];
// What the plain words search; the id holds the short id.
const jobText = (j: Job) => [j.id, j.operation, j.created_by];
const NOUN = ['batch job', 'batch jobs'] as const;
// The count's word while older jobs wait on the server, "2 loaded", as every list of this section says it.
const LOADED: [string, string] = ['loaded', 'loaded'];

const EMPTY: ListEmpty = {
  icon: 'stack',
  title: 'No batch jobs yet',
  body: <>Jobs are created with <span className="mono">bobr batch submit</span>, the API or an SDK.</>,
  action: <Button variant="primary" href={GUIDE} newTab icon="ext">Read how to send a batch</Button>,
};

const SCOPES = [
  { value: 'jobs', label: 'Jobs', href: href('batch') },
  { value: 'targets', label: 'Targets', href: href('batch-targets') },
];

// BatchScope is the two parts of Calls > Batch as the toolbar's scope: the jobs and the targets. The kit places
// it, first in the row, and on a phone in the Filters sheet under "Show", as every list's scope is.
export function BatchScope({ on }: { on: 'jobs' | 'targets' }) {
  return (
    <Segmented<string> className="pk-hide" label="Scope" value={on} options={SCOPES}
      onChange={(v) => navigate(SCOPES.find((s) => s.value === v)!.href)} />
  );
}

// DoneBar is the rows done over all rows, as the kit's Progress and "38 of 100". words adds what the numbers
// count, "38 of 100 rows done", where no header says it.
export function DoneBar({ job, words }: { job: Job; words?: string }) {
  const { done, total } = doneOf(job);
  return (
    <div className="bj-done">
      <Progress className="bj-prog" value={done} max={total} label="Rows done" />
      <span className="bj-done-t num">{`${count(done)} of ${count(total)}${words ? ` ${words}` : ''}`}</span>
    </div>
  );
}

// Lane is a lane as every batch screen writes it: its name, as the CLI and a route write it, in the secondary tone,
// with the rows it ran when rows is given, "batch 70". It is a kind of target, so it is no chip and has no colour of
// its own: its word tells it.
export function Lane({ lane, rows }: { lane: string; rows?: number }) {
  return <span className="muted">{rows === undefined ? lane : `${lane} ${count(rows)}`}</span>;
}

// Lanes is the rows per lane, "sync 30 · batch 70"; nothing for a job that has run no row.
export function Lanes({ job }: { job: Job }) {
  const lanes = lanesOf(job);
  if (!lanes.length) return null;
  return <span className="bj-lanes">{lanes.map((l) => `${l.lane} ${count(l.rows)}`).join(' · ')}</span>;
}

// savingText is what a job saved against sync, "$0.8400", written as what it cost is (costText); one that cost more
// than sync has a loss, "−$0.1100", with a true minus sign, which is as wide as a digit and does not read as a dash.
// digits is for a column of savings, which share one precision (the kit's costDecimals over them).
export const savingText = (usd: number, digits?: number): string => (usd < 0 ? `−${costText(-usd, digits)}` : costText(usd, digits));

// Saving is that amount in a row, as the cost chip its cost is; a loss is the same chip in the failing tone.
function Saving({ usd, digits }: { usd: number; digits?: number }) {
  if (usd >= 0) return <CostCell usd={usd} digits={digits} />;
  const text = savingText(usd, digits);
  const whole = `−${costFact(-usd, digits)}`;
  return <Chip icon="coin" tone="fail" className="nums" title={whole === text ? undefined : whole}>{text}</Chip>;
}

// Digits are the decimals each column of amounts shares: the kit's costDecimals over that column's amounts in
// the jobs shown, so every row of a column has the same precision.
type Digits = { cost: number; savings: number; hedge: number };
const digitsOf = (jobs: readonly Job[]): Digits => ({
  cost: costDecimals(jobs.map((j) => j.cost_usd)),
  savings: costDecimals(jobs.map((j) => j.savings_usd)),
  hedge: costDecimals(jobs.map((j) => j.superseded_usd)),
});

// columnsAt are the table's columns; now is what the ETA is read against, and digits the decimals every amount
// of a column has (digitsOf the jobs shown). A cell with nothing answers null, which the
// table draws as its dash. On a phone a column's header is the label before its value in the row, so the
// deadline's is the word alone and the list's footer says the zone: the row keeps two lines.
function columnsAt(now: Date, phone: boolean, digits: Digits): Column<Job>[] {
  const columns: Column<Job>[] = [
    // The icon column is as narrow as its mark, so its header is for a screen reader and the columns menu.
    { key: 'state', header: <span role="img" aria-label="State" />, label: 'State', icon: true, hideable: false, cell: (j) => <StatusMark value={j.state} /> },
    { key: 'job', header: 'Job', mono: true, cell: (j) => shortId(j.id) },
    { key: 'operation', header: 'Operation', phone: 'line', phoneLabel: false, cell: (j) => <EntityLink kind="operation" name={j.operation} /> },
    { key: 'done', header: 'Done', phone: 'line', cell: (j) => <DoneBar job={j} /> },
    // Under 1280px the job's page says the hedge tax and the ETA, and under 1152px its lanes too, so the list does
    // not scroll sideways (Column.from).
    { key: 'lanes', header: 'Lanes', phone: 'hide', from: 1152, cell: (j) => (lanesOf(j).length ? <Lanes job={j} /> : null) },
    // What the job cost, what it saved and its hedge tax are one job's amounts: each is the kit's cost chip at the
    // right of its column, as a call's cost is on Calls, with the decimals of its own column.
    { key: 'cost', header: 'Cost', align: 'right', phone: 'end', phoneLabel: false, cell: (j) => <CostCell usd={j.cost_usd} digits={digits.cost} /> },
    { key: 'savings', header: 'Savings', align: 'right', phone: 'hide', cell: (j) => <Saving usd={j.savings_usd} digits={digits.savings} /> },
    // What a short header means is the kit's help mark after it (Column.help), as on Calls.
    { key: 'hedge', header: 'Hedge tax', help: HEDGE, align: 'right', phone: 'hide', from: 1280, cell: (j) => <CostCell usd={j.superseded_usd} digits={digits.hedge} /> },
    // A phone row holds six columns, counted as the table lists them, so the ninth says it stays. The time is UTC,
    // as on Calls and Traces, and the header says so. Every deadline is the day and the time, today's too.
    { key: 'deadline', header: phone ? 'Deadline' : 'Deadline (UTC)', label: 'Deadline', phone: 'line', cell: (j) => (j.deadline_at ? deadline(j.deadline_at) : null) },
    { key: 'eta', header: 'ETA', help: ETA, phone: 'hide', from: 1280, cell: (j) => etaOf(j, now, 'short') ?? null },
  ];
  // Above a phone's width a job stays on one line: every column says so (the kit's nowrap), and the table
  // scrolls sideways when the columns need more than the page.
  return columns.map((c) => ({ ...c, nowrap: true }));
}

interface Pages { key: string; jobs: Job[]; next: string; error?: unknown; more?: unknown }

export function BatchJobs({ query }: { query: URLSearchParams }) {
  // What the route is asked: the address's exact state and operation, under the keys useListTools writes. A
  // state the route does not know (an old link, one written by hand) is not asked for: no job is in it, and the
  // list says that nothing matches (none).
  const asked = filtersFrom(query, JOB_FIELDS);
  const none = !!asked.state && !STATES.includes(asked.state);
  if (none) delete asked.state;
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
  // The next page asked from the empty state: when a job of it matches, the state and its button are gone, and the
  // focus goes to the first job's link instead of falling to the page's body.
  const root = useRef<HTMLDivElement>(null);
  const moreFromEmpty = async () => {
    await more();
    window.setTimeout(() => {
      const at = document.activeElement;
      if (!at || at === document.body) root.current?.querySelector<HTMLElement>('tr.dtbl-row a[href]')?.focus();
    });
  };

  // The toolbar reads the jobs loaded so far: the server already applied the state and the operation, so those
  // terms pass every row, and the plain words narrow what is here.
  const tools = useListTools({ path: 'batch', rows: current?.jobs, fields: JOB_FIELDS, text: jobText, noun: NOUN });
  const [density, setDensity] = useDensity('batch-jobs');
  const phone = usePhone();
  const cols = useColumns('batch-jobs', columnsAt(new Date(), phone, digitsOf(tools.rows)));
  const next = !!current?.next;
  // The words hide every loaded job while older ones wait on the server. That is not "nothing matches": the
  // list says so and offers the next page. A state no job can be in is: an older job would not match.
  const waiting = next && tools.filtered && tools.count === 0 && !none;
  // It stands where the list's other empty states do, with the next page as its one button, outlined as theirs are:
  // the page's filled one is the header's.
  const older: ListEmpty = {
    icon: 'filter',
    title: 'No job matches yet',
    body: `Only the newest ${count(current?.jobs.length ?? 0)} are loaded, so an older job may still match.`,
    action: <Button held={busy} aria-busy={busy || undefined} onClick={() => void moreFromEmpty()}>{busy ? 'Loading' : 'Search older rows'}</Button>,
    link: { label: 'Clear filters', href: tools.clearHref },
  };

  // The header's "Send a call", as Calls and Traces have it: not while the first page loads or when it failed, and
  // not beside the first-run state, which has a filled button of its own.
  const send = !!current && current.error === undefined && (current.jobs.length > 0 || tools.filtered);

  return (
    <div className="bj" ref={root}>
      <SectionHeader tab="batch" actions={send ? <SendCall header /> : undefined} />
      <Toolbar label="Batch jobs" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <BatchScope on="jobs" />
        <SearchField {...tools.search} keyMenu={JOB_FIELDS} placeholder="Search jobs" help={HELP} />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      <ListBody label="Batch jobs" density={density} loading={!current}
        error={current?.error ?? current?.more} onRetry={current?.error !== undefined ? again : () => void more()}
        {...tools.body} noun={next ? LOADED : tools.body.noun}
        filtered={tools.filtered && (!next || none)} empty={waiting ? older : tools.filtered ? undefined : EMPTY}
        onMore={next ? () => void more() : undefined} busy={busy} footer={phone ? 'Times in UTC' : undefined}>
        <DataTable label="Batch jobs" rows={tools.rows} columns={cols.columns} rowKey={(j) => j.id} rowHref={(j) => href('batch', j.id)}
          stickyHeader density={density} />
      </ListBody>
    </div>
  );
}
