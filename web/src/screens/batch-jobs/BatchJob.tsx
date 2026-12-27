// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One batch job: what it cost against running every row on sync, how its chunks ran against the
// deadline, its rows by state, its events, and a link to its calls. The job comes from the admin job
// read; the chunks and events from the explain route, which a server may not have built yet.
import { ApiError } from '../../api/client';
import { count, dateShort, money, timeOfDay } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { filterHref } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import { StatTile } from '../../ui/StatTile';
import { StatusMark } from '../../ui/StatusIcon';
import { doneOf, etaOf, eventWords, type Explain, type Job, type JobEvent, shortId, timelineOf, when } from './batch';
import { DoneBar, Lanes } from './BatchJobs';
import { Timeline } from './Timeline';

// notBuilt is the 404 a server answers for a part it has not built: "... is not built yet".
function notBuilt(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && /is not built yet\.?$/.test(e.message);
}

// missing is the 404 for a job id the server does not have.
function missing(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && !notBuilt(e);
}

// MoneyLine is the four figures as tiles; when the hedge tax pushed savings below zero, a line says why.
function MoneyLine({ job }: { job: Job }) {
  return (
    <>
      <div className="tiles bj-money" data-testid="money-line">
        <StatTile label="Cost" value={money(job.cost_usd)} />
        <StatTile label="Sync equivalent" value={money(job.sync_equivalent_usd)} hint="What every row would have cost on sync" />
        <StatTile label="Savings" value={money(job.savings_usd)} />
        <StatTile label="Hedge tax" value={money(job.superseded_usd)} hint="Paid for late answers that lost to a faster lane" />
      </div>
      {job.savings_usd < 0 && job.superseded_usd > 0 && (
        <p className="bj-note bj-why">Escalated to sync, so the hedge tax was paid with no batch discount.</p>
      )}
    </>
  );
}

const STATES = ['queued', 'running', 'succeeded', 'failed', 'canceled'] as const;

function Counts({ job }: { job: Job }) {
  const { done, total } = doneOf(job);
  return (
    <Card className="bj-card">
      <CardHeader title="Rows" />
      <div className="bj-counts" data-testid="counts">
        <div className="bj-counts-h">
          <DoneBar job={job} />
          <span className="muted">{`${count(done)} of ${count(total)} rows done`}</span>
        </div>
        <div className="bj-states">
          {STATES.map((s) => (
            <span key={s} className={`bj-state bj-s-${s}`}>
              <b className="num">{count(job.counts[s] ?? 0)}</b> {s}
            </span>
          ))}
        </div>
      </div>
    </Card>
  );
}

// at is an event's time: "14:03:12" today, else "Nov 23, 14:03:12".
function at(iso: string, now: Date): string {
  return new Date(iso).toDateString() === now.toDateString() ? timeOfDay(iso) : `${dateShort(iso)}, ${timeOfDay(iso)}`;
}

// Events are the job's events, oldest first, on the kit's table: a phone gets each as a two-line row, the time
// and the kind, then the chunk, the rows and the detail.
function Events({ events, now, onRefresh }: { events: JobEvent[]; now: Date; onRefresh(): void }) {
  const sorted = [...events].sort((a, b) => Date.parse(a.at) - Date.parse(b.at) || a.id - b.id);
  const columns: Column<JobEvent>[] = [
    { key: 'time', header: 'Time', cell: (e) => at(e.at, now) },
    { key: 'kind', header: 'Kind', mono: true, phone: 'end', phoneLabel: false, cell: (e) => e.kind },
    { key: 'chunk', header: 'Chunk', mono: true, cell: (e) => (e.chunk_id ? shortId(e.chunk_id) : null) },
    { key: 'rows', header: 'Rows', align: 'right', cell: (e) => (e.rows ? count(e.rows) : null) },
    { key: 'detail', header: 'Detail', phoneLabel: false, cell: (e) => eventWords(e, now) || null },
  ];
  return (
    <Card className="bj-card">
      <CardHeader title="Events" />
      <DataTable
        label="Events" rows={sorted} columns={columns} rowKey={(e) => String(e.id)}
        empty={(
          <EmptyState className="sm" icon="hist" title="No events yet" action={<Button size="sm" onClick={onRefresh}>Refresh</Button>}>
            The job writes one as it plans, submits and finishes its chunks.
          </EmptyState>
        )}
      />
    </Card>
  );
}

// Explained is the timeline and the events, or one line when the server has no explain part.
function Explained({ job, explain, now }: { job: Job; explain: { data?: Explain; error?: unknown; reload(): void }; now: Date }) {
  if (explain.error) {
    if (notBuilt(explain.error)) return <p className="bj-note bj-unbuilt">This server does not explain batch jobs yet.</p>;
    return <ErrorState error={explain.error} onRetry={explain.reload} />;
  }
  if (!explain.data) return null;
  const chunks = explain.data.chunks ?? [];
  return (
    <>
      <Card className="bj-card">
        <CardHeader title="Timeline" />
        {chunks.length === 0 ? (
          <p className="bj-note">No chunks yet: the job has not sent any rows.</p>
        ) : (
          <div className="bj-cb">
            <Timeline t={timelineOf(job, explain.data, now)} chunks={chunks} />
          </div>
        )}
      </Card>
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
      <EmptyState gone icon="stack" title="No batch job with this id" action={<Button href={href('batch')}>All jobs</Button>}>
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
          <Lanes job={j} />
          {j.deadline_at && <span>Deadline {when(j.deadline_at, now)}</span>}
          {eta && <span>Done in {eta}</span>}
          {j.cancel_reason && <span>Canceled: {j.cancel_reason}</span>}
          <span>By {j.created_by}</span>
          <a className="link" href={filterHref('calls', { job_id: id })}>Calls of this job</a>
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
        title={gone ? 'Batch job' : shortId(id)}
        label={gone ? 'Batch job' : shortId(id)}
        idChip={gone ? undefined : id}
        status={j && <StatusMark value={j.state} word />}
        crumbs={[{ label: 'Batch', href: href('batch') }]}
        actions={<Button size="sm" onClick={reload}>Refresh</Button>}
      />
      <div className="scroll">{body}</div>
    </div>
  );
}
