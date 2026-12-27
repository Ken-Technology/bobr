// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Batch targets screen: what bobr has measured about each route entry a batch job can go to, or the priors it
// plans with until it has 10 samples. It reads GET /admin/v1/batch/targets once, whole, and the browser filters
// it: one toolbar (Jobs or Targets, the search, the filters, the columns and the row height) over ListBody and the
// kit's table, as the Traces list is built.
import { type ReactNode, useMemo } from 'react';
import { ApiError } from '../../api/client';
import { count, NONE, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, EmptyState } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { Toolbar } from '../../ui/Toolbar';
import { BatchScope } from '../batch-jobs/BatchJobs';
import {
  busyRate, cancelMs, failRate, inFlight, num, sortTargets, sourceOf, span, TARGET_FIELDS, type Target, type TargetList, TARGETS_PATH,
  targetName, targetText, times,
} from './targets';

const TURNAROUND = 'Batch: from submit to end. Sync and flex: call latency.';
const FOOT = 'p50 and p95 are the turnaround from submit to end on the batch lane and the call latency on sync and flex. '
  + 'A target plans with its priors until it has 10 samples.';
const NOUN = ['target', 'targets'] as const;

const EMPTY: ListEmpty = {
  icon: 'gauge',
  title: 'No targets yet',
  body: 'Targets come from models whose route has flex or batch entries.',
  action: <Button href={href('models')}>Open models</Button>,
};

// notBuilt reports the answer of a server whose target stats are not built yet.
function notBuilt(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && e.message.endsWith('is not built yet');
}

const key = (t: Target) => `${t.model} ${t.target.vendor} ${t.target.lane} ${t.target.vendor_model} ${t.tier}`;
// or is a number in words, or nothing, which the table draws as its dash.
const or = (v: number | undefined, f: (n: number) => string): ReactNode => (v === undefined ? null : f(v));
// tip is a header with its explanation as a tooltip.
const tip = (head: string, title: string) => <span title={title}>{head}</span>;

function InFlight({ t }: { t: Target }) {
  const f = inFlight(t);
  if (!f) return null;
  return (
    <span className="bt-fl">
      {f.text}
      <span className="bt-bar" aria-hidden="true"><i style={{ width: `${Math.round(f.fraction * 100)}%` }} /></span>
    </span>
  );
}

// A column shows when some target in the answer carries its number (carries unset: always).
type Col = Column<Target> & { carries?: (t: Target) => unknown };

// A phone row is the name and the source, then Model, p50, p95 and Row failures. It holds six columns, counted
// as the table lists them, so each of its columns says where it goes.
const COLUMNS: Col[] = [
  // "fake-a@batch" is the handle the CLI takes, so it is in the code font; it opens nothing.
  { key: 'target', header: 'Target', mono: true, cell: (t) => targetName(t) },
  { key: 'model', header: 'Model', phone: 'line', phoneLabel: false, cell: (t) => <EntityLink kind="model" name={t.model} variant="tag" /> },
  { key: 'vendor_model', header: 'Vendor model', mono: true, maxWidth: '180px', phone: 'hide', cell: (t) => t.target.vendor_model },
  // The name holds the lane, so a phone leaves this out.
  { key: 'lane', header: 'Lane', phone: 'hide', phoneLabel: false, cell: (t) => <Chip><i className={`bt-dot lane-${t.target.lane}`} aria-hidden="true" />{t.target.lane}</Chip> },
  { key: 'p50', header: tip('p50', `Turnaround p50. ${TURNAROUND}`), label: 'p50', align: 'right', phone: 'line', carries: (t) => times(t).p50, cell: (t) => or(times(t).p50, span) },
  { key: 'p95', header: tip('p95', `Turnaround p95. ${TURNAROUND}`), label: 'p95', align: 'right', phone: 'line', carries: (t) => times(t).p95, cell: (t) => or(times(t).p95, span) },
  { key: 'cancel', header: tip('Cancel', 'How long a cancel takes. Batch only.'), label: 'Cancel', align: 'right', phone: 'hide', carries: (t) => t.stats.cancel_s, cell: (t) => or(cancelMs(t), span) },
  {
    key: 'fail',
    header: tip('Row failures', 'Rows expired or errored over rows submitted. Flex also shows how often the vendor was busy.'),
    label: 'Row failures',
    align: 'right',
    phone: 'line',
    // The column shows when the answer carries the rate, measured or not: before a first sample it reads as nothing.
    carries: (t) => t.stats.row_fail_rate,
    cell: (t) => {
      const fail = failRate(t);
      const busy = busyRate(t);
      if (fail === undefined && busy === undefined) return null;
      return <>{fail === undefined ? NONE : percent(fail)}{busy !== undefined && <small className="bt-sub">busy {percent(busy)}</small>}</>;
    },
  },
  {
    key: 'flight',
    header: tip('In flight', 'Vendor batches in flight against max_active. Batch only.'),
    label: 'In flight',
    phone: 'hide',
    carries: (t) => t.max_active,
    cell: (t) => (inFlight(t) ? <InFlight t={t} /> : null),
  },
  { key: 'samples', header: tip('Samples', 'Ended batches or calls the numbers come from.'), label: 'Samples', align: 'right', phone: 'hide', carries: (t) => t.stats.samples, cell: (t) => or(num(t.stats.samples), count) },
  // Where the numbers come from is a tag, not a status: a target has none.
  { key: 'source', header: 'Source', phone: 'end', phoneLabel: false, cell: (t) => <Chip outline>{sourceOf(t) === 'measured' ? 'Measured' : 'Prior'}</Chip> },
];

// The address is read by useListTools, so the route's query is not used here.
export function BatchTargets(_: { query: URLSearchParams }) {
  // The whole list, once: the browser filters it, so the route is asked with no parameter.
  const res = useApi<TargetList>(TARGETS_PATH);
  const all = useMemo(() => (res.data ? sortTargets(res.data.targets ?? []) : undefined), [res.data]);
  const tools = useListTools({ path: 'batch-targets', rows: all, fields: TARGET_FIELDS, text: targetText, noun: NOUN });
  const [density, setDensity] = useDensity('batch-targets');
  const shown = useMemo(() => COLUMNS.filter((c) => !c.carries || (all ?? []).some((t) => num(c.carries!(t)) !== undefined)), [all]);
  const cols = useColumns('batch-targets', shown);

  return (
    <div className="bt">
      <SectionHeader tab="batch" />
      <Toolbar label="Batch targets" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <BatchScope on="targets" />
        <SearchField {...tools.search} placeholder="Search targets" help />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      {notBuilt(res.error) ? (
        <EmptyState icon="gauge" title="This server does not measure batch targets yet." />
      ) : (
        <ListBody label="Targets" density={density} loading={res.loading && !res.data} error={res.error} onRetry={res.reload}
          {...tools.body} empty={EMPTY}>
          <DataTable label="Targets" rows={tools.rows} columns={cols.columns} rowKey={key} stickyHeader density={density} footer={FOOT} />
        </ListBody>
      )}
    </div>
  );
}
