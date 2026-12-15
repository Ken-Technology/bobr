// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Suites tab at #/suites: every suite in one table with its dataset, its checks in words, its last result
// and gate answer, the trend of its runs and the status of its judges. A suite's name opens the runs list
// filtered to it. New suite and Edit come from SuiteEditor.tsx, Start a run from StartRun.tsx; until those are
// built they draw nothing, and suites are applied and run from the CLI and MCP.
import { type ReactElement, type ReactNode, useEffect, useState } from 'react';
import { api } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { count, dateShort, NONE } from '../../lib/format';
import { useObjects, useSharedGet } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { SectionHeader } from '../../shell/SectionHeader';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { filterHref } from '../../ui/filter';
import { Card, EmptyState, ErrorState, Pill, Status } from '../../ui/kit';
import {
  type CalibrationAnswer,
  type EvalRun,
  type GateDecision,
  fmtInterval,
  fmtScore,
  gateCandidate,
  headline,
  judgesOf,
  lastDone,
  type RunList,
  type SuiteSpec,
  type TrendPoint,
  trendPoints,
  trendText,
} from './evals';
import { GATE_TONE, runHref } from './RunState';
import { StartRunButton } from './StartRun';
import { EditSuiteButton, NewSuiteButton } from './SuiteEditor';
import './suites.css';

const RUNS = '/admin/v1/eval/runs';
// TREND_RUNS is how many of a suite's newest runs its row reads: the trend draws up to 20.
const TREND_RUNS = 20;

const JUDGE_TONE = { gate: 'green', advisory: 'amber', uncalibrated: 'outline' } as const;

const specOf = (o: ApiObject) => (o.spec ?? {}) as unknown as Partial<SuiteSpec>;
const byName = (a: ApiObject, b: ApiObject) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);

// suiteRunsHref is the runs list filtered to a suite: "#/evals?suite=support-quality".
export function suiteRunsHref(suite: string): string {
  return filterHref('evals', { suite });
}

// checksWords is a suite's checks in words, counted by kind: a judge or pairwise scorer is a judge check, every
// other scorer a code check. "3 checks: 2 code, 1 judge", "1 check: code", "No checks".
export function checksWords(spec: Partial<SuiteSpec> | undefined): string {
  const scorers = spec?.scorers ?? [];
  if (!scorers.length) return 'No checks';
  const judge = scorers.filter((s) => s.type === 'judge' || s.type === 'pairwise').length;
  const code = scorers.length - judge;
  if (scorers.length === 1) return `1 check: ${judge ? 'judge' : 'code'}`;
  const parts = [code > 0 && `${count(code)} code`, judge > 0 && `${count(judge)} judge`].filter(Boolean);
  return `${count(scorers.length)} checks: ${parts.join(', ')}`;
}

// Unread is a cell whose read failed: the faint dash every empty cell shows, with why in its title.
function Unread() {
  return <span className="none" title="Could not be read">{NONE}</span>;
}

// useSuiteRuns is a suite's newest runs. A row's Last result and Trend cells share the one request.
function useSuiteRuns(suite: string) {
  return useSharedGet<RunList>(RUNS, { suite, limit: TREND_RUNS });
}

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

// SuiteName is the suite's name, a link to its runs, with the operation it tests under it.
function SuiteName({ obj }: { obj: ApiObject }) {
  const op = specOf(obj).operation;
  return (
    <span className="su-name">
      <a className="mono su-link" href={suiteRunsHref(obj.name)} title={obj.name}>{obj.name}</a>
      {op && <span className="muted su-op"><EntityLink kind="operation" name={op} /></span>}
    </span>
  );
}

// SuiteLast is the suite's newest done run's headline score with the last gate answer under it.
function SuiteLast({ suite }: { suite: string }) {
  const { data, error } = useSuiteRuns(suite);
  if (error) return <Unread />;
  if (!data) return null;
  const last = lastDone(data.runs);
  if (!last) return <span className="muted">No runs yet</span>;
  const gate = gateCandidate(data.runs);
  return (
    <span className="su-last">
      <LastScore run={last} />
      {gate ? <Gate run={gate} /> : <span className="muted su-sub">No gate yet</span>}
    </span>
  );
}

function SuiteTrend({ suite }: { suite: string }) {
  const { data, error } = useSuiteRuns(suite);
  if (error) return <Unread />;
  return data ? <Trend points={trendPoints(data.runs)} /> : null;
}

// SuitesTable is the suites by name. Each drawn row reads its suite's newest runs once (for its Last result and
// Trend cells) and its last gate; each judge's calibration is read once for the whole table.
export function SuitesTable({ suites, onChanged }: { suites: ApiObject[]; onChanged(): void }): ReactElement {
  const judges = useCalibrations([...new Set(suites.flatMap((o) => judgesOf(specOf(o))))]);
  const columns: Column<ApiObject>[] = [
    { key: 'suite', header: 'Suite', sort: byName, cell: (o) => <SuiteName obj={o} /> },
    {
      key: 'dataset',
      header: 'Dataset',
      cell: (o) => {
        const d = specOf(o).dataset;
        return d ? <EntityLink kind="dataset" name={d} className="su-nw" /> : null;
      },
    },
    { key: 'checks', header: 'Checks', cell: (o) => <span className="su-nw">{checksWords(specOf(o))}</span> },
    { key: 'last', header: 'Last result', cell: (o) => <SuiteLast suite={o.name} /> },
    { key: 'trend', header: 'Trend', hidePhone: true, cell: (o) => <SuiteTrend suite={o.name} /> },
    {
      key: 'judges',
      header: 'Judges',
      cell: (o) => {
        const names = judgesOf(specOf(o));
        return names.length ? <span className="ev-sj">{names.map((j) => <JudgeChip key={j} name={j} read={judges[j]} />)}</span> : null;
      },
    },
    {
      key: 'actions',
      header: '',
      align: 'right',
      cell: (o) => (
        <span className="su-acts">
          <StartRunButton suite={o.name} variant="outline" />
          <EditSuiteButton suite={o} onSaved={onChanged} />
        </span>
      ),
    },
  ];
  return <DataTable rows={suites} columns={columns} rowKey={(o) => o.name} label="Suites" sort={{ key: 'suite', dir: 'asc' }} />;
}

// SuitesPage is the Suites tab.
export function SuitesPage(): ReactElement {
  const suites = useObjects('suite');
  let body: ReactNode = null;
  if (suites.error) {
    body = <ErrorState error={suites.error} onRetry={suites.reload} />;
  } else if (suites.data && !suites.data.length) {
    body = (
      <EmptyState title="No suites yet">
        <p>A suite says what good means for an operation. Apply one, then run it:</p>
        <div className="ev-cmd">
          <code>bobr apply &lt;file&gt;</code> <span className="muted">with</span>{' '}
          <code>{'kind: suite, spec: {operation, dataset, scorers: [{name, type: regex, pattern}]}'}</code>
        </div>
        <div className="ev-cmd"><code>bobr eval run --suite &lt;name&gt; --candidate variant:default</code></div>
      </EmptyState>
    );
  } else if (suites.data) {
    body = (
      <Card className="ev-card su-card">
        <SuitesTable suites={suites.data} onChanged={suites.reload} />
      </Card>
    );
  }
  return (
    <div className="ev-page">
      <SectionHeader tab="suites" actions={<NewSuiteButton onSaved={suites.reload} />} />
      <div className="scroll">
        <div className="content ev-content">{body}</div>
      </div>
    </div>
  );
}
