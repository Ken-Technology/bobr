// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One batch job: what it cost against running every row on sync, how its chunks ran against the
// deadline, its rows by state, its events, and a link to its calls. The job comes from the admin job
// read; the chunks and events from the explain route, which a server may not have built yet.
import { useState } from 'react';
import { ApiError } from '../../api/client';
import { count, oneCost, utcStamp, utcTime, utcWhen } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { ChartCard } from '../../ui/ChartCard';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { filterHref } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, Icon, PageHeader } from '../../ui/kit';
import { StatTile } from '../../ui/StatTile';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { CallerLink } from '../calls/CallerLink';
import { deadline, etaOf, eventWords, type Explain, type Job, type JobEvent, kindWords, lanesOf, shortId, timelineOf } from './batch';
import { DoneBar, Lanes, savingText } from './BatchJobs';
import { Timeline, TimelineLarge } from './Timeline';

// notBuilt is the 404 a server answers for a part it has not built: "... is not built yet".
function notBuilt(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && /is not built yet\.?$/.test(e.message);
}

// missing is the 404 for a job id the server does not have.
function missing(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && !notBuilt(e);
}

// MoneyLine is the four figures as tiles, each with what it is under its number, so the row is even. A job that cost
// more than sync has its Savings in the failing tone (the tile's tone, as the chip's in the list's row); when the hedge
// tax did it, a note says why.
function MoneyLine({ job }: { job: Job }) {
  return (
    <>
      <div className="tiles bj-money" data-testid="money-line">
        <StatTile label="Cost" value={oneCost(job.cost_usd)} hint="What the rows cost on the lanes they ran" />
        <StatTile label="Sync equivalent" value={oneCost(job.sync_equivalent_usd)} hint="What every row would have cost on sync" />
        <StatTile label="Savings" value={savingText(job.savings_usd)} tone={job.savings_usd < 0 ? 'fail' : undefined} hint="Sync equivalent minus cost" />
        <StatTile label="Hedge tax" value={oneCost(job.superseded_usd)} hint="Paid for late answers that lost to a faster lane" />
      </div>
      {job.savings_usd < 0 && job.superseded_usd > 0 && (
        <p className="note bj-says"><Icon name="info" size={14} />Escalated to sync, so the hedge tax was paid with no batch discount.</p>
      )}
    </>
  );
}

const STATES = ['queued', 'running', 'succeeded', 'failed', 'canceled'] as const;

// Counts is the rows done, said once, then the rows in each state under the kit's word for it. Rows that failed
// are red; "Failed 0" is plain.
function Counts({ job }: { job: Job }) {
  return (
    <Card className="bj-card">
      <CardHeader title="Rows" />
      <div className="bj-counts" data-testid="counts">
        <DoneBar job={job} words="rows done" />
        <div className="bj-states">
          {STATES.map((s) => {
            const n = job.counts[s] ?? 0;
            return (
              <span key={s} className={s === 'failed' && n > 0 ? 'bj-state bad' : 'bj-state'}>
                {statusOf(s).word} <b className="num">{count(n)}</b>
              </span>
            );
          })}
        </div>
      </div>
    </Card>
  );
}

// eventTime is an event's time to the second, in UTC: the time of day on now's UTC day, as utcWhen writes it, else
// the date with it.
function eventTime(iso: string, now: Date): string {
  const time = utcTime(iso);
  return utcWhen(iso, now) === time ? time : utcStamp(iso, true);
}

// Events are the job's events, oldest first, on the kit's table: a phone gets each as a two-line row, the time
// and the kind, then the chunk, the rows and the detail.
function Events({ events, now, onRefresh }: { events: JobEvent[]; now: Date; onRefresh(): void }) {
  const sorted = [...events].sort((a, b) => Date.parse(a.at) - Date.parse(b.at) || a.id - b.id);
  const columns: Column<JobEvent>[] = [
    // UTC, as the lists write a time: "14:03:12" on today's UTC day. On another day the date comes first and the
    // seconds stay, "Nov 23, 14:03:12": a job plans, submits and escalates seconds apart, on whatever day it ran.
    { key: 'time', header: 'Time (UTC)', label: 'Time', nowrap: true, cell: (e) => eventTime(e.at, now) },
    { key: 'kind', header: 'Kind', nowrap: true, phone: 'end', phoneLabel: false, cell: (e) => kindWords(e.kind) },
    { key: 'chunk', header: 'Chunk', nowrap: true, mono: true, cell: (e) => (e.chunk_id ? shortId(e.chunk_id) : null) },
    { key: 'rows', header: 'Rows', nowrap: true, align: 'right', cell: (e) => (e.rows ? count(e.rows) : null) },
    // The detail is the one cell that wraps: the others stay on one line (the kit's nowrap).
    { key: 'detail', header: 'Detail', phoneLabel: false, cell: (e) => eventWords(e, now) || null },
  ];
  return (
    <Card className="bj-card">
      <CardHeader title="Events" />
      <DataTable
        label="Events" rows={sorted} columns={columns} rowKey={(e) => String(e.id)}
        empty={(
          <EmptyState className="sm" icon="hist" title="No events yet" action={<Button variant="primary" size="sm" onClick={onRefresh}>Refresh</Button>}>
            The job writes one as it plans, submits and finishes its chunks.
          </EmptyState>
        )}
      />
    </Card>
  );
}

// Explained is the timeline and the events, or one note when the server has no explain part. The timeline is in
// the kit's chart card, which also says that a job has no chunk yet; its expand button opens it large.
function Explained({ job, explain, now }: { job: Job; explain: { data?: Explain; error?: unknown; reload(): void }; now: Date }) {
  const [large, setLarge] = useState(false);
  if (explain.error) {
    if (notBuilt(explain.error)) return <p className="note bj-says"><Icon name="info" size={14} />The timeline and the events are not on this server yet.</p>;
    return <ErrorState error={explain.error} onRetry={explain.reload} />;
  }
  if (!explain.data) return null;
  const chunks = explain.data.chunks ?? [];
  const t = timelineOf(job, explain.data, now);
  return (
    <>
      <ChartCard className="bj-card" title="Timeline" subtitle="Each chunk from submit to end, in UTC"
        onExpand={chunks.length > 0 ? () => setLarge(true) : undefined}
        empty={chunks.length === 0 && (
          <EmptyState className="sm" icon="chart" title="No chunks yet">Each chunk shows here from submit to end once the job has sent its first rows.</EmptyState>
        )}>
        <Timeline t={t} chunks={chunks} />
      </ChartCard>
      {large && <TimelineLarge t={t} chunks={chunks} onClose={() => setLarge(false)} />}
      <Events events={explain.data.events ?? []} now={now} onRefresh={explain.reload} />
    </>
  );
}

export function BatchJob({ id }: { id: string }) {
  const path = `/admin/v1/batch/jobs/${encodeURIComponent(id)}`;
  const job = useApi<Job>(path);
  const explain = useApi<Explain>(`${path}/explain`);
  const now = new Date();
  const j = job.data;
  const gone = missing(job.error);
  const reload = () => {
    job.reload();
    explain.reload();
  };

  let body;
  if (gone) {
    body = (
      <EmptyState gone icon="stack" title="No batch job with this id" action={<Button variant="primary" href={href('batch')}>Back to Batch jobs</Button>}>
        The id in the address matches no job on this server.
      </EmptyState>
    );
  } else if (job.error) body = <ErrorState error={job.error} onRetry={job.reload} />;
  else if (!j) body = null;
  else {
    const eta = etaOf(j, now);
    body = (
      <div className="content">
        <div className="bj-info">
          <EntityLink kind="operation" name={j.operation} variant="tag" />
          {lanesOf(j).length > 0 && <span>Lanes <Lanes job={j} /></span>}
          {j.deadline_at && <span>Deadline {deadline(j.deadline_at)} UTC</span>}
          {eta && <span>Done in {eta}</span>}
          {j.cancel_reason && <span>Canceled: {j.cancel_reason}</span>}
          {j.created_by && <span>By <CallerLink name={j.created_by} variant="tag" /></span>}
        </div>
        <MoneyLine job={j} />
        <Counts job={j} />
        <Explained job={j} explain={explain} now={now} />
      </div>
    );
  }

  return (
    <div className="bj">
      <PageHeader
        icon="stack"
        // A job has no name of its own: the operation it runs names the page, as its row does in the list, and the id
        // after it tells it from the others. Until the job is read the page has its short id.
        title={gone ? 'Batch job' : j?.operation || shortId(id)}
        label={gone ? 'Batch job' : shortId(id)}
        idChip={gone ? undefined : id}
        idShort={shortId(id)}
        status={j && <StatusMark value={j.state} word />}
        crumbs={[{ label: 'Batch', href: href('batch') }]}
        // The job's calls are a link a person sees as one: an outline button of the header, beside Refresh. It
        // names its range, All time: the call list's own is the last 24 hours, where an older job has no call.
        actions={(
          <>
            {!gone && <Button size="sm" icon="calls" href={filterHref('calls', { job_id: id, range: 'all' })}>Calls of this job</Button>}
            <Button size="sm" onClick={reload}>Refresh</Button>
          </>
        )}
      />
      <div className="scroll">{body}</div>
    </div>
  );
}
