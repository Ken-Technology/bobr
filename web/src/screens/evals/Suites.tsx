// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Suites tab at #/suites: every suite in one table with its dataset, its checks in words, its last result
// (the newest done run's verdict), the trend of its runs and the status of its judges. A suite's name opens the
// runs list filtered to it. New suite and Edit come from SuiteEditor.tsx, Start a run from StartRun.tsx; until
// those are built they draw nothing, and suites are applied and run from the CLI and MCP. A filter in the address
// narrows the table by operation, dataset or text.
import { type ReactElement, type ReactNode, useEffect, useState } from 'react';
import { api } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { count, dateShort, NONE } from '../../lib/format';
import { useObjects, useSharedGet } from '../../lib/objects';
import { useSelection } from '../../lib/selection';
import { can, useSession } from '../../session/session';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { type Facet, filterHref, type Filters } from '../../ui/filter';
import { FilterBar } from '../../ui/FilterBar';
import { Card, EmptyState, ErrorState, Pill } from '../../ui/kit';
import { matchesText, useListFilter } from '../../ui/listFilter';
import {
  type CalibrationAnswer,
  codeChecksWords,
  fmtInterval,
  fmtScore,
  headline,
  judgesOf,
  lastDone,
  type RunList,
  type SuiteSpec,
  type TrendPoint,
  trendPoints,
  trendText,
} from './evals';
import { ResultPill } from './RunResult';
import type { RunListItem } from './runs';
import { runHref } from './RunState';
import { StartRunButton } from './StartRun';
import { EditSuiteButton, NewSuiteButton } from './SuiteEditor';
import { suiteActions } from './SuitesBulk';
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

// ChecksCell is checksWords as the table draws it: a line breaks only after the count ("2 checks:" over "1 code,
// 1 judge"), never inside either part, so the column can narrow without a phrase broken word by word.
function ChecksCell({ spec }: { spec: Partial<SuiteSpec> | undefined }) {
  const [n, kinds] = checksWords(spec).split(': ');
  return kinds === undefined ? <span className="su-nw">{n}</span> : <><span className="su-nw">{n}:</span> <span className="su-nw">{kinds}</span></>;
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
// then the latest score, with the range over the runs in the title. One run shows only its score. Each score is
// the one its result reads, as Last result does, and the title and each point say when it is the code checks'.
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
      <svg className="ev-trend" width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`Trend of ${points.length} runs${codeChecksWords(points)}`}>
        <polyline className="ev-tl" points={points.map((p, i) => `${x(i)},${y(p.score)}`).join(' ')} />
        {points.map((p, i) => (
          <g key={p.id} className="ev-tp">
            <title>{`${p.id} · ${dateShort(p.at)} · ${fmtScore(p.score)}${p.codeChecks ? ' on the code checks' : ''}`}</title>
            {p.low !== null && p.high !== null && <line className="ev-ti" x1={x(i)} x2={x(i)} y1={y(p.low)} y2={y(p.high)} />}
            <circle cx={x(i)} cy={y(p.score)} r={2.5} />
          </g>
        ))}
      </svg>
      {latest}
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

// LastResult is a done run's result: its verdict's words, the score and interval it read (with "on the code checks"
// under it when that score is the code checks', as the Trend beside it says too), and the candidate it is about,
// linking the run, with the verdict's sentence in the title. The words sit on a line of their own, so the column
// stays as narrow as the score. A run an older server lists has no verdict: then the headline candidate's score
// alone, as before.
function LastResult({ run }: { run: RunListItem }) {
  const v = run.verdict;
  const c = headline(run);
  return (
    <a className="ev-ls su-res" href={runHref(run.id)} title={v?.sentence ?? `Run ${run.id}`}>
      {v && <ResultPill verdict={v} />}
      <span className="ev-lsv">
        <b>{fmtScore(v ? v.score : c?.score)}</b>
        <span className="muted">{v ? fmtInterval(v.low, v.high) : fmtInterval(c?.low, c?.high)}</span>
      </span>
      {v?.measure === 'code_score' && <span className="muted ev-lsm">on the code checks</span>}
      <span className="mono muted ev-ell ev-lsc">{v?.candidate ?? c?.candidate}</span>
    </a>
  );
}

// SuiteLast is the suite's newest done run's result, from the row's one read of its runs.
function SuiteLast({ suite }: { suite: string }) {
  const { data, error } = useSuiteRuns(suite);
  if (error) return <Unread />;
  if (!data) return null;
  const last = lastDone(data.runs) as RunListItem | undefined;
  return last ? <LastResult run={last} /> : <span className="muted">No runs yet</span>;
}

function SuiteTrend({ suite }: { suite: string }) {
  const { data, error } = useSuiteRuns(suite);
  if (error) return <Unread />;
  return data ? <Trend points={trendPoints(data.runs)} /> : null;
}

// NoSuites is the tab with no suite: for a person who may write suites, New suite in the header; for one who may
// only read, how to apply one and run it from the CLI.
function NoSuites() {
  if (can(useSession(), 'change')) {
    return (
      <EmptyState title="No suites yet">
        <p>A suite says what good means for an operation: the cases it runs and the checks each answer must pass. Add one with New suite, then start a run on it from its row.</p>
      </EmptyState>
    );
  }
  return (
    <EmptyState title="No suites yet">
      <p>A suite says what good means for an operation. A person with the change role adds one with New suite. From the CLI:</p>
      <div className="ev-cmd">
        <code>bobr apply &lt;file&gt;</code> <span className="muted">with</span>{' '}
        <code>{'kind: suite, spec: {operation, dataset, scorers: [{name, type: regex, pattern}]}'}</code>
      </div>
      <div className="ev-cmd"><code>bobr eval run --suite &lt;name&gt; --candidate variant:default</code></div>
    </EmptyState>
  );
}

// SuitesTable is the suites by name in their card, or how to start with none. Each drawn row reads its suite's newest
// runs once, for its Last result and Trend cells, and nothing else; each judge's calibration is read once for the
// whole table. A person who can change suites ticks rows: the bar above the table holds Edit settings, Rename and
// Delete (SuitesBulk.tsx), and the line above the card says what an apply did, kept when a delete leaves no suite.
// scope is the list's filter as text: a new filter clears the ticks. empty is what the card says when no suite is
// left to show (a filter that matches none); with no empty and no suite, how to start in place of the card.
export function SuitesTable({ suites, onChanged, scope = 'all', empty }: {
  suites: ApiObject[]; onChanged(): void; scope?: string; empty?: ReactNode;
}): ReactElement {
  const changer = can(useSession(), 'change');
  const sel = useSelection(scope, suites.map((o) => o.name));
  const bulk = useBulk({ noun: 'suites', actions: suiteActions(), picked: suites.filter((o) => sel.selected.has(o.name)), onClear: sel.clear, reload: onChanged });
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
    { key: 'checks', header: 'Checks', cell: (o) => <ChecksCell spec={specOf(o)} /> },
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
  return (
    <>
      {changer && bulk.banner}
      {suites.length || empty ? (
        <Card className="ev-card su-card">
          {changer && bulk.bar}
          <DataTable rows={suites} columns={columns} rowKey={(o) => o.name} label="Suites" sort={{ key: 'suite', dir: 'asc' }}
            selected={changer ? sel.selected : undefined} onSelect={changer ? sel.onSelect : undefined} empty={empty} />
        </Card>
      ) : <NoSuites />}
      {bulk.drawer}
    </>
  );
}

const uniq = (xs: (string | undefined)[]) => [...new Set(xs.filter((x): x is string => !!x))].sort();

// suiteMatches says whether a suite passes the tab's filter: its operation, its dataset, and the text in its name,
// operation, dataset or a judge it names.
function suiteMatches(o: ApiObject, f: Filters, q: string): boolean {
  const s = specOf(o);
  if (f.operation && s.operation !== f.operation) return false;
  if (f.dataset && s.dataset !== f.dataset) return false;
  return matchesText(q, o.name, s.operation, s.dataset, ...judgesOf(s));
}

// SuitesPage is the Suites tab, with a filter in the address by operation, dataset and text.
export function SuitesPage(): ReactElement {
  const suites = useObjects('suite');
  const all = suites.data ?? [];
  const facets: Facet[] = [
    { key: 'operation', label: 'operation', values: uniq(all.map((o) => specOf(o).operation)) },
    { key: 'dataset', label: 'dataset', values: uniq(all.map((o) => specOf(o).dataset)) },
  ];
  const filter = useListFilter('suites', facets);
  let body: ReactNode = null;
  if (suites.error) {
    body = <ErrorState error={suites.error} onRetry={suites.reload} />;
  } else if (suites.data) {
    body = (
      <>
        {all.length > 0 && (
          <FilterBar facets={facets} value={filter.filters} free={filter.q} placeholder="Filter suites" onChange={filter.onChange} />
        )}
        <SuitesTable suites={all.filter((o) => suiteMatches(o, filter.filters, filter.q))} onChanged={suites.reload} scope={filter.scope}
          empty={filter.filtering ? <EmptyState title="No suites match." action={<a className="link" href={filter.clear}>Clear the filter</a>} /> : undefined} />
      </>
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
