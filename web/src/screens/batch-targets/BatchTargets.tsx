// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Batch targets screen: what bobr has measured about each route entry a batch job can go to,
// or the priors it plans with until it has 10 samples. It reads GET /admin/v1/batch/targets, with
// the model and vendor filters from the hash query. A phone shows each target as a card row in place
// of the table.
import { type ReactNode, useState } from 'react';
import { ApiError } from '../../api/client';
import { count, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { navigate } from '../../shell/route';
import { FilterBar } from '../../ui/FilterBar';
import { type Filters, filterHref, filtersFrom } from '../../ui/filter';
import { Card, EmptyState, ErrorState, PageHeader, Pill, Status, Tabs } from '../../ui/kit';
import {
  busyRate, cancelMs, facts, failRate, inFlight, num, sortTargets, span, TARGET_FACETS, type Target, type TargetList, TARGETS_PATH,
  targetName, times,
} from './targets';

const TABS: { value: 'jobs' | 'targets'; label: string; href: string }[] = [
  { value: 'jobs', label: 'Jobs', href: '#/batch' },
  { value: 'targets', label: 'Targets', href: '#/batch-targets' },
];
const TURNAROUND = 'Batch: from submit to end. Sync and flex: call latency.';
const FOOT = 'p50 and p95 are the turnaround from submit to end on the batch lane and the call latency on sync and flex. '
  + 'A target plans with its priors until it has 10 samples.';

// notBuilt reports the answer of a server whose target stats are not built yet.
function notBuilt(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && e.message.endsWith('is not built yet');
}

const dash = <span className="muted">-</span>;
const key = (t: Target) => `${t.model} ${t.target.vendor} ${t.target.lane} ${t.target.vendor_model} ${t.tier}`;
const source = (t: Target) => <Status tone={t.stats.source === 'measured' ? 'ok' : 'none'}>{t.stats.source || 'prior'}</Status>;
const or = (v: number | undefined, f: (n: number) => string): ReactNode => (v === undefined ? dash : f(v));

function InFlight({ t }: { t: Target }) {
  const f = inFlight(t);
  if (!f) return dash;
  return (
    <span className="bt-fl">
      {f.text}
      <span className="bt-bar" aria-hidden="true"><i style={{ width: `${Math.round(f.fraction * 100)}%` }} /></span>
    </span>
  );
}

// A column shows when some target in the answer carries its number (carries unset: always).
interface Column { head: string; title?: string; r?: boolean; carries?: (t: Target) => unknown; cell: (t: Target) => ReactNode }

const COLUMNS: Column[] = [
  {
    head: 'Target',
    cell: (t) => <><b className="mono">{targetName(t)}</b><small className="mono bt-sub">{t.target.vendor_model}</small></>,
  },
  { head: 'Model', cell: (t) => <span className="mono">{t.model}</span> },
  { head: 'Lane', cell: (t) => <Pill className={`lane-${t.target.lane}`}>{t.target.lane}</Pill> },
  { head: 'p50', title: `Turnaround p50. ${TURNAROUND}`, r: true, carries: (t) => times(t).p50, cell: (t) => or(times(t).p50, span) },
  { head: 'p95', title: `Turnaround p95. ${TURNAROUND}`, r: true, carries: (t) => times(t).p95, cell: (t) => or(times(t).p95, span) },
  { head: 'Cancel', title: 'How long a cancel takes. Batch only.', r: true, carries: (t) => t.stats.cancel_s, cell: (t) => or(cancelMs(t), span) },
  {
    head: 'Row failures',
    title: 'Rows expired or errored over rows submitted. Flex also shows how often the vendor was busy.',
    r: true,
    // The column shows when the answer carries the rate, measured or not: before a first sample it reads "-".
    carries: (t) => t.stats.row_fail_rate,
    cell: (t) => {
      const busy = busyRate(t);
      return <>{or(failRate(t), percent)}{busy !== undefined && <small className="bt-sub">busy {percent(busy)}</small>}</>;
    },
  },
  { head: 'In flight', title: 'Vendor batches in flight against max_active. Batch only.', carries: (t) => t.max_active, cell: (t) => <InFlight t={t} /> },
  { head: 'Samples', title: 'Ended batches or calls the numbers come from.', r: true, carries: (t) => t.stats.samples, cell: (t) => or(num(t.stats.samples), count) },
  { head: 'Source', cell: source },
];

// Item is a target on a phone: its name and source, its model and the vendor's id for it, then the
// numbers the answer carries. A line breaks between two numbers, after the dot, never inside one.
function Item({ t }: { t: Target }) {
  const f = facts(t);
  return (
    <li className="bt-item">
      <span className="bt-l1"><b className="mono">{targetName(t)}</b>{source(t)}</span>
      <span className="bt-l2 mono">{t.model} · {t.target.vendor_model}</span>
      {f.length > 0 && (
        <span className="bt-l3">
          {f.map((x, i) => <span key={x}>{i ? ' ' : ''}<span className="bt-f">{x}{i < f.length - 1 ? '\u00a0·' : ''}</span></span>)}
        </span>
      )}
    </li>
  );
}

function Table({ targets }: { targets: Target[] }) {
  const phone = usePhone();
  const cols = COLUMNS.filter((c) => !c.carries || targets.some((t) => num(c.carries!(t)) !== undefined));
  if (phone) {
    return (
      <Card>
        <ul className="bt-list" aria-label="Targets">
          {targets.map((t) => <Item key={key(t)} t={t} />)}
        </ul>
        <p className="bt-foot">{FOOT}</p>
      </Card>
    );
  }
  return (
    <Card>
      <div className="bt-wrap">
        <table className="bt-table" aria-label="Targets">
          <thead>
            <tr>{cols.map((c) => <th key={c.head} className={c.r ? 'r' : undefined} title={c.title}>{c.head}</th>)}</tr>
          </thead>
          <tbody>
            {targets.map((t) => (
              <tr key={key(t)}>
                {cols.map((c) => <td key={c.head} className={c.r ? 'r' : undefined}>{c.cell(t)}</td>)}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="bt-foot">{FOOT}</p>
    </Card>
  );
}

export function BatchTargets({ query }: { query: URLSearchParams }) {
  const filters = filtersFrom(query, TARGET_FACETS);
  const [free, setFree] = useState('');
  const res = useApi<TargetList>(TARGETS_PATH, filters);

  const onFilter = (next: Filters, text: string) => {
    setFree(text);
    navigate(filterHref('batch-targets', next));
  };

  let body: ReactNode = null;
  if (res.error) {
    body = notBuilt(res.error)
      ? <EmptyState title="This server does not measure batch targets yet." />
      : <ErrorState error={res.error} onRetry={res.reload} />;
  } else if (res.data && !res.data.targets?.length) {
    body = <EmptyState title="No targets yet">Targets come from models whose route has flex or batch entries.</EmptyState>;
  } else if (res.data) {
    body = <Table targets={sortTargets(res.data.targets)} />;
  } else if (res.loading) {
    body = <p className="bt-wait" aria-busy="true">Loading targets</p>;
  }

  return (
    <div className="bt">
      <PageHeader icon="stack" title="Batch" tabs={<Tabs value="targets" tabs={TABS} />} />
      <div className="scroll">
        <div className="content">
          <div className="bt-filter">
            <FilterBar facets={TARGET_FACETS} value={filters} free={free} onChange={onFilter} placeholder="Filter targets" />
            {free.trim() !== '' && <p className="bt-hint">Filter with model: or vendor:.</p>}
          </div>
          {body}
        </div>
      </div>
    </div>
  );
}
