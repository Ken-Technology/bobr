// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The evals list at #/evals: every suite with its last score, the trend of its runs, its last gate
// answer and the status of its judges, then the recent runs of every kind. It reads and writes
// nothing else: runs start, stop and gate from the CLI and MCP.
import { useEffect, useState } from 'react';
import { api } from '../../api/client';
import { ago, count, dateShort } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Card, CardHeader, EmptyState, ErrorState, Pill, Status } from '../../ui/kit';
import {
  type CalibrationAnswer,
  type EvalRun,
  type GateDecision,
  fmtInterval,
  fmtScore,
  gateCandidate,
  headline,
  importOf,
  judgesOf,
  lastDone,
  type RegistryObject,
  type RunList,
  runStatus,
  type SuiteSpec,
  type TrendPoint,
  trendPoints,
  trendText,
} from './evals';

const SUITES = 50;

// runHref is a run's page; with caseId, its case panel open.
export function runHref(id: string, caseId?: string): string {
  return href('evals', 'runs', id) + (caseId ? `?case=${encodeURIComponent(caseId)}` : '');
}

// RunState is a run's status: a pill, or a fail status for a failed run. Its text ends in an
// ellipsis when the status has less room than it needs.
export function RunState({ run }: { run: Pick<EvalRun, 'status' | 'stop_reason'> }) {
  const s = runStatus(run);
  const text = <span className="ev-ell">{s.text}</span>;
  return s.tone === 'fail' ? <Status tone="fail">{text}</Status> : <Pill tone={s.tone}>{text}</Pill>;
}

export const GATE_TONE = { pass: 'ok', regression: 'fail', undecided: 'warn' } as const;
const JUDGE_TONE = { gate: 'green', advisory: 'amber', uncalibrated: 'outline' } as const;

// Trend draws up to 20 runs' scores, oldest left: a point per run and its interval as a thin line,
// then the latest score, with the range over the runs in the title. One run shows only its score.
function Trend({ points }: { points: TrendPoint[] }) {
  if (!points.length) return null;
  const latest = <span className="ev-tv">{fmtScore(points[points.length - 1].score)}</span>;
  if (points.length === 1) return <span className="ev-tr one" title={trendText(points)}>{latest}</span>;
  const W = 92;
  const H = 34;
  const PAD = 4;
  const x = (i: number) => PAD + (i * (W - 2 * PAD)) / (points.length - 1);
  // The y axis spans the points' intervals, so a short interval still shows as a line.
  let lo = Math.min(...points.map((p) => p.low ?? p.score));
  let hi = Math.max(...points.map((p) => p.high ?? p.score));
  if (hi - lo < 0.05) {
    lo = (lo + hi) / 2 - 0.025;
    hi = lo + 0.05;
  }
  const y = (v: number) => PAD + ((hi - v) / (hi - lo)) * (H - 2 * PAD);
  return (
    <span className="ev-tr" title={trendText(points)}>
      <svg className="ev-trend" width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`Trend of ${points.length} runs`}>
        <polyline className="ev-tl" points={points.map((p, i) => `${x(i)},${y(p.score)}`).join(' ')} />
        {points.map((p, i) => (
          <g key={p.id} className="ev-tp">
            <title>{`${p.id} · ${dateShort(p.at)} · ${fmtScore(p.score)}`}</title>
            {p.low !== null && p.high !== null && <line className="ev-ti" x1={x(i)} x2={x(i)} y1={y(p.low)} y2={y(p.high)} />}
            <circle cx={x(i)} cy={y(p.score)} r={2.5} />
          </g>
        ))}
      </svg>
      {latest}
    </span>
  );
}

function LastScore({ run }: { run: EvalRun }) {
  const c = headline(run)!;
  return (
    <a className="ev-ls" href={runHref(run.id)} title={`Run ${run.id}`}>
      <span className="ev-lsv">
        <b>{fmtScore(c.score)}</b>
        <span className="muted">{fmtInterval(c.low, c.high)}</span>
      </span>
      <span className="mono muted ev-ell ev-lsc">{c.candidate}</span>
    </a>
  );
}

function Gate({ run }: { run: EvalRun }) {
  const { data, error } = useApi<GateDecision>(`/admin/v1/eval/runs/${encodeURIComponent(run.id)}/gate`);
  if (error) return <span className="muted">-</span>;
  if (!data) return null;
  const reason = data.reasons?.[0];
  return (
    <span className="ev-g">
      <Status tone={GATE_TONE[data.answer]}>{data.answer}</Status>
      {reason && <a className="ev-gr muted" href={runHref(run.id)} title={reason}>{reason}</a>}
    </span>
  );
}

interface JudgeRead { data?: CalibrationAnswer; error?: unknown }

// useCalibrations reads each judge's calibration once, however many suites name it.
function useCalibrations(judges: string[]): Record<string, JudgeRead> {
  const key = JSON.stringify(judges);
  const [reads, setReads] = useState<Record<string, JudgeRead>>({});
  useEffect(() => {
    let live = true;
    for (const name of JSON.parse(key) as string[]) {
      const done = (r: JudgeRead) => live && setReads((all) => ({ ...all, [name]: r }));
      api.get<CalibrationAnswer>(`/admin/v1/eval/judges/${encodeURIComponent(name)}/calibration`).then(
        (data) => done({ data }),
        (error: unknown) => done({ error }),
      );
    }
    return () => {
      live = false;
    };
  }, [key]);
  return reads;
}

function JudgeChip({ name, read }: { name: string; read?: JudgeRead }) {
  const { data, error } = read ?? {};
  return (
    <span className="ev-jc" title={data?.reason}>
      <span className="mono">{name}</span>
      {error ? <span className="muted">-</span> : data && <Pill tone={JUDGE_TONE[data.status]}>{data.status}</Pill>}
    </span>
  );
}

// SuiteRow reads its own runs, so a failed read shows "-" in this row and leaves the others.
function SuiteRow({ obj, judges }: { obj: RegistryObject; judges: Record<string, JudgeRead> }) {
  const spec = obj.spec as unknown as Partial<SuiteSpec>;
  const { data, error } = useApi<RunList>('/admin/v1/eval/runs', { suite: obj.name, limit: 20 });
  const runs = data?.runs ?? [];
  const last = lastDone(runs);
  const gate = gateCandidate(runs);
  const dash = <span className="muted">-</span>;
  return (
    <div className="ev-sr" data-suite={obj.name}>
      <div className="ev-sn">
        <span className="mono ev-name">{obj.name}</span>
        {spec.operation && <span className="mono muted ev-ell">{spec.operation}</span>}
      </div>
      <div className="ev-sl">{error ? dash : data && (last ? <LastScore run={last} /> : <span className="muted">No runs yet</span>)}</div>
      <div className="ev-st">{error ? dash : data && <Trend points={trendPoints(runs)} />}</div>
      <div className="ev-sg">{error ? dash : data && (gate ? <Gate run={gate} /> : <span className="muted">No gate yet</span>)}</div>
      <div className="ev-sj">{judgesOf(spec).map((j) => <JudgeChip key={j} name={j} read={judges[j]} />)}</div>
    </div>
  );
}

function Suites({ suites }: { suites: RegistryObject[] }) {
  const sorted = [...suites].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  const more = sorted.length - SUITES;
  const shown = sorted.slice(0, SUITES);
  const judges = useCalibrations([...new Set(shown.flatMap((o) => judgesOf(o.spec as unknown as Partial<SuiteSpec>)))]);
  return (
    <Card className="ev-card ev-suites">
      <CardHeader title="Suites" />
      <div className="ev-sr th">
        <span>Suite</span><span>Last score</span><span>Trend</span><span>Last gate</span><span>Judges</span>
      </div>
      {shown.map((o) => <SuiteRow key={o.name} obj={o} judges={judges} />)}
      {more > 0 && <div className="ev-more muted">{count(more)} more suites: use bobr eval list</div>}
    </Card>
  );
}

function RecentRun({ run }: { run: EvalRun }) {
  const imp = importOf(run);
  const c = headline(run);
  return (
    <div className="ev-rr">
      <a className="mono ev-rid" href={runHref(run.id)}>{run.id}</a>
      <span className="ev-rk">
        {imp ? <>imported {imp.format && <span className="muted">{imp.format}</span>}</> : run.kind}
      </span>
      <span className="mono ev-ell ev-rs">{imp ? imp.source : run.suite}</span>
      <span className="ev-rst" title={runStatus(run).text}><RunState run={run} /></span>
      <span className="ev-rsc">{c ? <><b>{fmtScore(c.score)}</b> <span className="muted ev-ell">{c.candidate}</span></> : <span className="muted">-</span>}</span>
      <span className="muted ev-ra">{ago(run.created_at)}</span>
    </div>
  );
}

function RecentRuns({ runs, error, onRetry }: { runs?: EvalRun[]; error?: unknown; onRetry(): void }) {
  return (
    <Card className="ev-card ev-recent">
      <CardHeader title="Recent runs" />
      {error ? (
        <ErrorState error={error} onRetry={onRetry} />
      ) : runs && !runs.length ? (
        <p className="ev-none muted">No runs yet.</p>
      ) : (
        runs && (
          <>
            <div className="ev-rr th">
              <span>Run</span><span>Kind</span><span>Suite</span><span>State</span><span>Score</span><span className="ev-ra">When</span>
            </div>
            {runs.map((r) => <RecentRun key={r.id} run={r} />)}
          </>
        )
      )}
    </Card>
  );
}

export function Evals() {
  const suites = useApi<RegistryObject[]>('/admin/v1/objects/suite');
  const recent = useApi<RunList>('/admin/v1/eval/runs', { limit: 20 });

  let body;
  if (suites.data && !suites.data.length && recent.data && !recent.data.runs.length) {
    body = (
      <EmptyState title="No evals yet">
        <p>Apply a suite, then run it:</p>
        <div className="ev-cmd">
          <code>bobr apply &lt;file&gt;</code> <span className="muted">with</span>{' '}
          <code>{'kind: suite, spec: {operation, dataset, scorers: [{name, type: regex, pattern}]}'}</code>
        </div>
        <div className="ev-cmd"><code>bobr eval run --suite &lt;name&gt; --candidate variant:default</code></div>
      </EmptyState>
    );
  } else if (suites.loading && recent.loading) {
    body = null;
  } else {
    body = (
      <>
        {suites.error ? (
          <Card className="ev-card"><CardHeader title="Suites" /><ErrorState error={suites.error} onRetry={suites.reload} /></Card>
        ) : suites.data && suites.data.length > 0 ? (
          <Suites suites={suites.data} />
        ) : null}
        <RecentRuns runs={recent.data?.runs} error={recent.error} onRetry={recent.reload} />
      </>
    );
  }

  return (
    <div className="ev-page">
      <SectionHeader tab="evals" actions={<a className="btn out sm" href={href('drift')}>Verdict drift</a>} />
      <div className="scroll">
        <div className="content ev-content">{body}</div>
      </div>
    </div>
  );
}
