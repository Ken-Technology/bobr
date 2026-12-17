// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The batch jobs, newest first, with a state filter kept in the hash query and Load more while the
// answer has a next page. A phone shows each job as a card row in place of the table. Read only: jobs
// are made by the CLI, the API and the SDKs.
import { useEffect, useState } from 'react';
import { api } from '../../api/client';
import { count, moneyShort } from '../../lib/format';
import { usePhone } from '../../lib/usePhone';
import { href, navigate } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { Button, Card, EmptyState, ErrorState, Segmented, Status } from '../../ui/kit';
import { doneOf, etaOf, type Job, type JobPage, lanesOf, shortId, when } from './batch';

const LIST = '/admin/v1/batch/jobs';
const STATES = ['all', 'running', 'completed', 'canceled', 'draft'] as const;
type StateFilter = (typeof STATES)[number];
const STATE_LABEL: Record<StateFilter, string> = { all: 'All', running: 'Running', completed: 'Completed', canceled: 'Canceled', draft: 'Draft' };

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

const TONE: Record<string, 'ok' | 'fail' | 'warn' | 'none'> = { running: 'warn', canceling: 'warn', completed: 'ok', canceled: 'none', draft: 'none' };

// JobState is a job's state as a dot and its word.
export function JobState({ state }: { state: string }) {
  return <Status tone={TONE[state] ?? 'none'}>{state}</Status>;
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
      <span className="bj-done-t">{`${count(done)} of ${count(total)}`}</span>
    </div>
  );
}

// Lanes is the rows per lane, "sync 30 batch 70".
export function Lanes({ job }: { job: Job }) {
  const lanes = lanesOf(job);
  if (!lanes.length) return <span className="faint">-</span>;
  return (
    <span className="bj-lanes">
      {lanes.map((l) => (
        <span key={l.lane} className={`bj-lane lane-${l.lane}`}>{`${l.lane} ${count(l.rows)}`}</span>
      ))}
    </span>
  );
}

function Row({ job, now }: { job: Job; now: Date }) {
  return (
    <tr>
      <td><a className="ent mono" href={href('batch', job.id)}>{shortId(job.id)}</a></td>
      <td className="mono bj-op">{job.operation}</td>
      <td><JobState state={job.state} /></td>
      <td><DoneBar job={job} /></td>
      <td><Lanes job={job} /></td>
      <td className="r">{moneyShort(job.cost_usd)}</td>
      <td className="r">{moneyShort(job.savings_usd)}</td>
      <td className="r">{moneyShort(job.superseded_usd)}</td>
      <td>{job.deadline_at ? when(job.deadline_at, now) : <span className="faint">-</span>}</td>
      <td className="muted">{etaOf(job, now) ?? ''}</td>
    </tr>
  );
}

// Item is a job on a phone: its id and state, its operation, then "12 of 40 done · $0.84 · due 17:13".
function Item({ job, now }: { job: Job; now: Date }) {
  const { done, total } = doneOf(job);
  const facts = [`${count(done)} of ${count(total)} done`, moneyShort(job.cost_usd)];
  if (job.deadline_at) facts.push(`due ${when(job.deadline_at, now)}`);
  return (
    <li>
      <a className="bj-item" href={href('batch', job.id)}>
        <span className="bj-l1">
          <span className="mono bj-id">{shortId(job.id)}</span>
          <JobState state={job.state} />
        </span>
        <span className="bj-l2 mono">{job.operation}</span>
        <span className="bj-l3">{facts.join(' · ')}</span>
      </a>
    </li>
  );
}

interface Pages { key: string; jobs: Job[]; next: string; error?: unknown; more?: unknown }

export function BatchJobs({ query }: { query: URLSearchParams }) {
  const raw = query.get('state') ?? '';
  const state: StateFilter = (STATES as readonly string[]).includes(raw) ? (raw as StateFilter) : 'all';
  const filter = state === 'all' ? {} : { state };
  const key = state;
  const [pages, setPages] = useState<Pages | null>(null);
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);
  const phone = usePhone();

  useEffect(() => {
    let live = true;
    api.get<JobPage>(LIST, filter).then(
      (p) => live && setPages({ key, jobs: p.jobs ?? [], next: p.next_cursor ?? '' }),
      (error: unknown) => live && setPages({ key, jobs: [], next: '', error }),
    );
    return () => {
      live = false;
    };
    // key holds the filter, so the effect runs again only when it changes.
  }, [key, tick]);

  const current = pages?.key === key ? pages : null;
  const more = async () => {
    if (!current?.next) return;
    setBusy(true);
    try {
      const p = await api.get<JobPage>(LIST, { ...filter, cursor: current.next });
      setPages((s) => (s && s.key === key ? { ...s, jobs: [...s.jobs, ...(p.jobs ?? [])], next: p.next_cursor ?? '', more: undefined } : s));
    } catch (e) {
      setPages((s) => (s && s.key === key ? { ...s, more: e } : s));
    } finally {
      setBusy(false);
    }
  };

  const now = new Date();
  let body;
  if (!current) body = null;
  else if (current.error) body = <ErrorState error={current.error} onRetry={() => setTick((t) => t + 1)} />;
  else if (!current.jobs.length) {
    body = state === 'all' ? (
      <EmptyState title="No batch jobs yet">
        Jobs are created with <span className="mono">bobr batch submit</span>, the API or an SDK.
      </EmptyState>
    ) : (
      <EmptyState title={`No ${state} jobs`} action={<a className="link" href={href('batch')}>Show every job</a>} />
    );
  } else {
    body = (
      <>
        <Card className="bj-card">
          {phone ? (
            <ul className="bj-list" aria-label="Batch jobs">
              {current.jobs.map((j) => <Item key={j.id} job={j} now={now} />)}
            </ul>
          ) : (
            <div className="bj-wrap">
              <table className="bj-table" aria-label="Batch jobs">
                <thead>
                  <tr>
                    <th>Job</th>
                    <th>Operation</th>
                    <th>State</th>
                    <th>Done</th>
                    <th>Lanes</th>
                    <th className="r">Cost</th>
                    <th className="r">Savings</th>
                    <th className="r" title="Paid for late answers that lost to a faster lane">Hedge tax</th>
                    <th>Deadline</th>
                    <th>ETA</th>
                  </tr>
                </thead>
                <tbody>
                  {current.jobs.map((j) => <Row key={j.id} job={j} now={now} />)}
                </tbody>
              </table>
            </div>
          )}
        </Card>
        {current.more !== undefined && <ErrorState error={current.more} onRetry={() => void more()} />}
        {current.next && current.more === undefined && (
          <div className="bj-more">
            <Button size="sm" disabled={busy} onClick={() => void more()}>Load more</Button>
          </div>
        )}
      </>
    );
  }

  return (
    <div className="bj">
      <SectionHeader tab="batch" />
      <BatchTabs on="jobs" />
      <div className="scroll">
        <div className="content bj-content">
          <div className="bj-bar">
            <Segmented
              label="State"
              value={state}
              options={STATES.map((s) => ({ value: s, label: STATE_LABEL[s] }))}
              onChange={(s) => navigate(s === 'all' ? href('batch') : `${href('batch')}?state=${s}`)}
            />
          </div>
          {body}
        </div>
      </div>
    </div>
  );
}
