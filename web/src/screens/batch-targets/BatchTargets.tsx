// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Batch targets screen: what bobr has measured about each route entry a batch job can go to, or the priors it
// plans with until it has 10 samples. It reads GET /admin/v1/batch/targets once, whole, and the browser filters
// it: one toolbar (Jobs or Targets, the search, the filters, the columns and the row height, each handed to the
// kit, which places them; on a phone the search and Filters, with the switch in the Filters sheet) over ListBody
// and the kit's table, as the Traces list is built. A target opens beside the list (?peek=, its key), with every number
// it has: a phone's row keeps two lines and leaves five columns to it.
import { type ReactNode, useMemo } from 'react';
import { ApiError } from '../../api/client';
import { count, NONE, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, EmptyState } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { useListTools } from '../../ui/listTools';
import { PeekLayout } from '../../ui/Peek';
import { SearchField } from '../../ui/SearchField';
import { Toolbar } from '../../ui/Toolbar';
import { BatchScope, Lane } from '../batch-jobs/BatchJobs';
import { footOf } from '../calls/ListKeys';
import { SendCall } from '../calls/SendCall';
import { InFlight, PRIORS, Source, SpanChip, TargetPeek } from './TargetPeek';
import {
  busyRate, cancelMs, failRate, inFlight, num, sortTargets, TARGET_FIELDS, type Target, targetKey as key, type TargetList, TARGETS_PATH,
  targetName, targetText, times,
} from './targets';

const TURNAROUND = 'Batch: from submit to end. Sync and flex: call latency.';
const FOOT = `p50 and p95 are the turnaround from submit to end on the batch lane and the call latency on sync and flex. ${PRIORS}`;
const NOUN = ['target', 'targets'] as const;
// The open target is no part of the filter: it stays in the address through a change of it.
const PEEK = 'peek';
const KEEP = [PEEK];

const EMPTY: ListEmpty = {
  icon: 'gauge',
  title: 'No targets yet',
  body: 'Targets come from models whose route has flex or batch entries.',
  action: <Button variant="primary" href={href('models')}>Open Models</Button>,
};

// notBuilt reports the answer of a server whose target stats are not built yet.
function notBuilt(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && e.message.endsWith('is not built yet');
}

// or is a number in words, or nothing, which the table draws as its dash.
const or = (v: number | undefined, f: (n: number) => string): ReactNode => (v === undefined ? null : f(v));
// timed is a time as the kit's measure chip, or nothing.
const timed = (v: number | undefined): ReactNode => (v === undefined ? null : <SpanChip ms={v} />);

// A column shows when some target in the answer carries its number (carries unset: always).
type Col = Column<Target> & { carries?: (t: Target) => unknown };

// What a short header means is the kit's help mark after it (Column.help), as on Calls and Batch jobs. A time
// (p50, p95, how long a cancel takes) is the kit's measure chip at the right of its column, neutral: no target's
// state is about it. A rate and a count are plain numbers.
// A phone row is the name and the source, then Model, p50, p95 and Row failures. It holds six columns, counted
// as the table lists them, so each of its columns says where it goes; what it leaves out is in the target's peek.
// Beside an open peek the table keeps the name, the model, the two times and the source.
const COLUMNS: Col[] = ([
  // "fake-a@batch" is the handle the CLI takes, so it is in the code font; it opens the target beside the list.
  { key: 'target', header: 'Target', mono: true, keep: true, cell: (t) => targetName(t) },
  { key: 'model', header: 'Model', phone: 'line', phoneLabel: false, keep: true, cell: (t) => <EntityLink kind="model" name={t.model} variant="tag" /> },
  { key: 'vendor_model', header: 'Vendor model', mono: true, maxWidth: '180px', phone: 'hide', cell: (t) => t.target.vendor_model },
  // The name holds the lane, so a phone leaves this out. A lane is its word, as on the jobs.
  { key: 'lane', header: 'Lane', phone: 'hide', phoneLabel: false, cell: (t) => <Lane lane={t.target.lane} /> },
  { key: 'p50', header: 'p50', help: `Turnaround p50. ${TURNAROUND}`, align: 'right', phone: 'line', keep: true, carries: (t) => times(t).p50, cell: (t) => timed(times(t).p50) },
  { key: 'p95', header: 'p95', help: `Turnaround p95. ${TURNAROUND}`, align: 'right', phone: 'line', keep: true, carries: (t) => times(t).p95, cell: (t) => timed(times(t).p95) },
  { key: 'cancel', header: 'Cancel', help: 'How long a cancel takes. Batch only.', align: 'right', phone: 'hide', carries: (t) => t.stats.cancel_s, cell: (t) => timed(cancelMs(t)) },
  {
    key: 'fail',
    header: 'Row failures',
    help: 'Rows expired or errored over rows submitted. Flex also shows how often the vendor was busy.',
    align: 'right',
    phone: 'line',
    // The column shows when the answer carries the rate, measured or not: before a first sample it reads as nothing.
    carries: (t) => t.stats.row_fail_rate,
    cell: (t) => {
      const fail = failRate(t);
      const busy = busyRate(t);
      if (fail === undefined && busy === undefined) return null;
      // How often the vendor was busy is a quiet suffix on the rate's own line, never a line under it.
      return <>{fail === undefined ? NONE : percent(fail)}{busy !== undefined && <small className="bt-sub"> · busy {percent(busy)}</small>}</>;
    },
  },
  {
    key: 'flight',
    header: 'In flight',
    help: 'Vendor batches in flight against max_active. Batch only.',
    phone: 'hide',
    carries: (t) => t.max_active,
    cell: (t) => (inFlight(t) ? <InFlight t={t} /> : null),
  },
  { key: 'samples', header: 'Samples', help: 'Ended batches or calls the numbers come from.', align: 'right', phone: 'hide', carries: (t) => t.stats.samples, cell: (t) => or(num(t.stats.samples), count) },
  { key: 'source', header: 'Source', phone: 'end', phoneLabel: false, keep: true, cell: (t) => <Source t={t} /> },
  // Above a phone's width a target stays on one line: every column says so (the kit's nowrap).
] as Col[]).map((c) => ({ ...c, nowrap: true }));

// The filter's address is read by useListTools; the route's query gives the open target.
export function BatchTargets({ query }: { query: URLSearchParams }) {
  // The whole list, once: the browser filters it, so the route is asked with no parameter.
  const res = useApi<TargetList>(TARGETS_PATH);
  const all = useMemo(() => (res.data ? sortTargets(res.data.targets ?? []) : undefined), [res.data]);
  const tools = useListTools({ path: 'batch-targets', rows: all, fields: TARGET_FIELDS, text: targetText, noun: NOUN, keep: KEEP });
  const [density, setDensity] = useDensity('batch-targets');
  const shown = useMemo(() => COLUMNS.filter((c) => !c.carries || (all ?? []).some((t) => num(c.carries!(t)) !== undefined)), [all]);
  const cols = useColumns('batch-targets', shown);

  // The target open beside the list, by its key in the address. Opening one is a step of the history; Previous and
  // Next replace the address, so one Back closes the peek. They walk the targets the filter shows; a target the
  // filter hides stays open, with no place among them.
  const open = query.get(PEEK) ?? '';
  const to = (k?: string) => {
    const q = new URLSearchParams(query);
    if (k) q.set(PEEK, k);
    else q.delete(PEEK);
    const text = q.toString();
    return text ? `${href('batch-targets')}?${text}` : href('batch-targets');
  };
  const at = open ? tools.rows.findIndex((t) => key(t) === open) : -1;
  const step = (i: number) => (at >= 0 && tools.rows[i] ? () => replaceHash(to(key(tools.rows[i]))) : undefined);
  const peek = open && all ? (
    <TargetPeek target={all.find((t) => key(t) === open)} listHref={to()}
      position={at >= 0 ? `${count(at + 1)} of ${count(tools.rows.length)}` : undefined}
      onPrev={step(at - 1)} onNext={step(at + 1)} onClose={() => navigate(to())} />
  ) : undefined;

  const toolbar = (
    <Toolbar label="Batch targets" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
      <BatchScope on="targets" />
      <SearchField {...tools.search} placeholder="Search targets" help />
      <FilterBuilder {...tools.builder} />
    </Toolbar>
  );

  return (
    <div className="bt">
      {/* The header's "Send a call", as on Calls: not beside an empty state, which has a filled button of its own. */}
      <SectionHeader tab="batch" actions={all?.length ? <SendCall header /> : undefined} />
      <PeekLayout toolbar={toolbar} peek={peek}>
        {notBuilt(res.error) ? (
          <EmptyState icon="gauge" title="Batch targets are not on this server yet" action={<Button variant="primary" href={href('batch')}>Open Batch jobs</Button>}>
            This server does not measure its batch targets yet. The page fills in once it does.
          </EmptyState>
        ) : (
          <ListBody label="Targets" density={density} loading={res.loading && !res.data} error={res.error} onRetry={res.reload}
            {...tools.body} empty={EMPTY} footer={footOf(undefined, at >= 0)}>
            <DataTable label="Targets" rows={tools.rows} columns={cols.columns} rowKey={key} stickyHeader density={density} footer={FOOT}
              onRowClick={(t) => navigate(to(key(t)))} rowHref={(t) => to(key(t))} activeKey={at >= 0 ? open : undefined} />
          </ListBody>
        )}
      </PeekLayout>
    </div>
  );
}
