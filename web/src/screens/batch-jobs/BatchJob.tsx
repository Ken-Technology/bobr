// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One batch job: what it cost against running every row on sync, how its chunks ran against the
// deadline, its rows by state, its events, and a link to its calls. The job comes from the admin job
// read; the chunks and events from the explain route, which a server may not have built yet.
import { ApiError } from '../../api/client';
import { count, dateShort, money, timeOfDay } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { href } from '../../shell/route';
import { filterHref } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import { doneOf, etaOf, eventWords, type Explain, type Job, type JobEvent, shortId, timelineOf, when } from './batch';
import { DoneBar, JobState, Lanes } from './BatchJobs';
import { Timeline } from './Timeline';

// notBuilt is the 404 a server answers for a part it has not built: "... is not built yet".
function notBuilt(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && /is not built yet\.?$/.test(e.message);
}

// missing is the 404 for a job id the server does not have.
function missing(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && !notBuilt(e);
}

function Figure({ label, value, title }: { label: string; value: string; title?: string }) {
  return (
    <div className="bj-fig" title={title}>
      <div className="bj-fig-l">{label}</div>
      <div className="bj-fig-v">{value}</div>
    </div>
  );
}

// MoneyLine is the four figures; when the hedge tax pushed savings below zero, a line says why.
function MoneyLine({ job }: { job: Job }) {
  return (
    <>
      <div className="bj-money" data-testid="money-line">
        <Figure label="Cost" value={money(job.cost_usd)} />
        <Figure label="Sync equivalent" value={money(job.sync_equivalent_usd)} title="What every row would have cost on sync" />
        <Figure label="Savings" value={money(job.savings_usd)} />
        <Figure label="Hedge tax" value={money(job.superseded_usd)} title="Paid for late answers that lost to a faster lane" />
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
              <b>{count(job.counts[s] ?? 0)}</b> {s}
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

// Event is one event on a phone: its time and kind (with its chunk and rows) on one line, its detail
// under them.
function Event({ e, now }: { e: JobEvent; now: Date }) {
  const words = eventWords(e, now);
  return (
    <li className="bj-ev">
      <div className="bj-ev1">
        <span className="bj-nowrap">{at(e.at, now)}</span>
        <span className="mono bj-strong">{e.kind}</span>
        {e.chunk_id && <span className="mono muted">{shortId(e.chunk_id)}</span>}
        {e.rows ? <span className="muted">{`${count(e.rows)} ${e.rows === 1 ? 'row' : 'rows'}`}</span> : null}
      </div>
      {words && <div className="bj-ev2">{words}</div>}
    </li>
  );
}

function Events({ events, now }: { events: JobEvent[]; now: Date }) {
  const sorted = [...events].sort((a, b) => Date.parse(a.at) - Date.parse(b.at) || a.id - b.id);
  const phone = usePhone();
  return (
    <Card className="bj-card">
      <CardHeader title="Events" />
      {sorted.length === 0 ? (
        <p className="bj-note">No events yet.</p>
      ) : phone ? (
        <ul className="bj-list" aria-label="Events">
          {sorted.map((e) => <Event key={e.id} e={e} now={now} />)}
        </ul>
      ) : (
        <div className="bj-wrap">
          <table className="bj-table bj-events" aria-label="Events">
            <thead>
              <tr>
                <th>Time</th>
                <th>Kind</th>
                <th>Chunk</th>
                <th className="r">Rows</th>
                <th>Detail</th>
              </tr>
            </thead>
            <tbody>
              {sorted.map((e) => (
                <tr key={e.id}>
                  <td className="bj-nowrap">{at(e.at, now)}</td>
                  <td className="mono">{e.kind}</td>
                  <td className="mono">{e.chunk_id ? shortId(e.chunk_id) : ''}</td>
                  <td className="r">{e.rows ? count(e.rows) : ''}</td>
                  <td className="bj-detail">{eventWords(e, now)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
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
      <Events events={explain.data.events ?? []} now={now} />
    </>
  );
}

export function BatchJob({ id }: { id: string }) {
  const path = `/admin/v1/batch/jobs/${encodeURIComponent(id)}`;
  const job = useApi<Job>(path);
  const explain = useApi<Explain>(`${path}/explain`);
  const now = new Date();
  const j = job.data;
  const reload = () => {
    job.reload();
    explain.reload();
  };

  let body;
  if (missing(job.error)) body = <EmptyState title="No batch job with this id" action={<a className="link" href={href('batch')}>All jobs</a>} />;
  else if (job.error) body = <ErrorState error={job.error} onRetry={job.reload} />;
  else if (!j) body = null;
  else {
    const eta = etaOf(j, now);
    body = (
      <div className="content bj-content">
        <div className="bj-info">
          <span className="mono bj-strong">{j.operation}</span>
          <JobState state={j.state} />
          <Lanes job={j} />
          {j.deadline_at && <span>Deadline {when(j.deadline_at, now)}</span>}
          {eta && <span>Done in {eta}</span>}
          {j.cancel_reason && <span>Canceled: {j.cancel_reason}</span>}
          <span>By {j.created_by}</span>
          <a className="link" href={filterHref('calls', { job_id: id })}>Calls of this job</a>
        </div>
        <Card className="bj-card">
          <MoneyLine job={j} />
        </Card>
        <Counts job={j} />
        <Explained job={j} explain={explain} now={now} />
      </div>
    );
  }

  return (
    <div className="bj">
      <PageHeader
        icon="stack"
        title={missing(job.error) ? 'Batch job' : shortId(id)}
        crumbs={[{ label: 'Batch', href: href('batch') }]}
        actions={<Button size="sm" onClick={reload}>Refresh</Button>}
      />
      <div className="scroll">{body}</div>
    </div>
  );
}
