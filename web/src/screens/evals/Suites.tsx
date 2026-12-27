// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Suites tab at #/suites, built as every list page is: one toolbar (search, Add filter, the columns menu and
// the row height) over every suite in one table, in the list's own scroll box with its count. A row leads with its
// last result as a status mark (the newest done run's verdict), then its name over its operation, its dataset, its
// checks in words, the score that result read, the trend of its runs and the status of its judges. A suite's name
// opens the runs list filtered to it. New suite and Edit come from SuiteEditor.tsx, Start a run from StartRun.tsx.
// The filter is in the address (operation, dataset and the text), through useListTools.
import { type ReactElement, useEffect, useMemo, useState } from 'react';
import { api } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { count, dateShort, NONE } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { useObjects, useSharedGet } from '../../lib/objects';
import { useSelection } from '../../lib/selection';
import { can, useSession } from '../../session/session';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { filterHref } from '../../ui/filter';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusIcon, StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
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
import type { RunListItem } from './runs';
import { runHref } from './RunState';
import { StartRunButton } from './StartRun';
import { EditSuiteButton, NewSuiteButton } from './SuiteEditor';
import { suiteActions } from './SuitesBulk';
import './suites.css';

const RUNS = '/admin/v1/eval/runs';
// TREND_RUNS is how many of a suite's newest runs its row reads: the trend draws up to 20.
const TREND_RUNS = 20;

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

// useSuiteRuns is a suite's newest runs. A row's status mark, Last result and Trend cells share the one request.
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

// JudgeChip is a judge the suite names and where it stands, in the kit's words and tone (ui/status.ts): "Trusted",
// "Not trusted yet", "Not calibrated", as the Judges list says them.
function JudgeChip({ name, read }: { name: string; read?: JudgeRead }) {
  const { data, error } = read ?? {};
  const status = data && statusOf(data.status);
  return (
    <span className="ev-jc" title={data?.reason}>
      <span className="mono">{name}</span>
      {error ? <span className="muted">-</span> : status && <Chip size="sm" tone={status.tone}>{status.word}</Chip>}
    </span>
  );
}

// SuiteName is the suite's name, a plain link to its runs (the kit's link of a suite), with the operation it tests
// under it as its tag.
function SuiteName({ obj }: { obj: ApiObject }) {
  const op = specOf(obj).operation;
  return (
    <span className="su-name">
      <EntityLink kind="suite" name={obj.name} className="su-link" title={obj.name} />
      {op && <span className="su-op"><EntityLink kind="operation" name={op} variant="tag" className="sm" /></span>}
    </span>
  );
}

// LastResult is a done run's result in numbers: the score and interval its verdict read (with "on the code checks"
// under it when that score is the code checks', as the Trend beside it says too), and the candidate it is about,
// linking the run, with the verdict's sentence in the title. The verdict's word is the row's status mark
// (SuiteStatus). A run an older server lists has no verdict: then the headline candidate's score.
function LastResult({ run }: { run: RunListItem }) {
  const v = run.verdict;
  const c = headline(run);
  return (
    <a className="ev-ls su-res" href={runHref(run.id)} title={v?.sentence ?? `Run ${run.id}`}>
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

// SuiteStatus is the row's first cell: the suite's last result as the app's one status mark, named by its word
// (Passed, Failed, Undecided), from the row's one read of its runs. A suite with no done run, a run an older server
// lists without a verdict and a read that failed have no status to read: each draws the empty ring under its own
// name.
function SuiteStatus({ suite }: { suite: string }) {
  const { data, error } = useSuiteRuns(suite);
  if (error) return <StatusIcon tone="none" label="Could not be read" />;
  if (!data) return null;
  const last = lastDone(data.runs) as RunListItem | undefined;
  if (!last) return <StatusIcon tone="none" label="No runs yet" />;
  return last.verdict ? <StatusMark value={last.verdict.result} /> : <StatusIcon tone="none" label="No verdict" />;
}

function SuiteTrend({ suite }: { suite: string }) {
  const { data, error } = useSuiteRuns(suite);
  if (error) return <Unread />;
  return data ? <Trend points={trendPoints(data.runs)} /> : null;
}

const uniq = (xs: (string | undefined)[]) => [...new Set(xs.filter((x): x is string => !!x))].sort();

// suiteFields are what a person filters the list by, each with the values the project's suites have. A field's
// key is its parameter in the address: #/suites?operation=support.reply&dataset=support-gold.
function suiteFields(all: readonly ApiObject[]): ListField<ApiObject>[] {
  return [
    { key: 'operation', label: 'Operation', values: uniq(all.map((o) => specOf(o).operation)), get: (o) => specOf(o).operation },
    { key: 'dataset', label: 'Dataset', values: uniq(all.map((o) => specOf(o).dataset)), get: (o) => specOf(o).dataset },
  ];
}

// suiteText is what the search's plain words look in: a suite's name, its operation, its dataset and the judges it
// names.
function suiteText(o: ApiObject): (string | undefined)[] {
  const s = specOf(o);
  return [o.name, s.operation, s.dataset, ...judgesOf(s)];
}

const NOUN = ['suite', 'suites'] as const;
// Where the empty list sends a person to read what a suite is. The chapter is outside the app, so it opens in a
// new tab. HOW is the quiet link beside New suite (EmptyState's newTab, which ListBody hands on with the link).
const DOCS = 'https://github.com/Ken-Technology/bobr/blob/main/docs/evals.md#suites-and-scorers';
const HOW: { label: string; href: string; newTab?: boolean } = { label: 'How suites work', href: DOCS, newTab: true };

// SuitesPage is the Suites tab: the header, the toolbar, then the suites by name in the list's own scroll box.
// useListTools keeps the filter in the address and gives back the rows it leaves. Each drawn row reads its suite's
// newest runs once, for its status mark, Last result and Trend cells, and nothing else; each judge's calibration is
// read once for the page, whatever the filter shows. A person who can change suites ticks rows: the bar docked
// under the list holds Edit settings, Rename and Delete (SuitesBulk.tsx), and an apply says what it did in
// a toast, also when a delete leaves no suite. With no suite the header gives its New suite to the empty state and
// the toolbar is not drawn, so the page has one filled button and nothing to filter.
export function SuitesPage(): ReactElement {
  const suites = useObjects('suite');
  const all = suites.data;
  const changer = can(useSession(), 'change');
  const fields = useMemo(() => suiteFields(all ?? []), [all]);
  const tools = useListTools({ path: 'suites', rows: all, fields, text: suiteText, noun: NOUN });
  const [density, setDensity] = useDensity('suites');
  const sel = useSelection(tools.scope, tools.rows.map((o) => o.name));
  const bulk = useBulk({
    noun: 'suites', actions: suiteActions(), picked: tools.rows.filter((o) => sel.selected.has(o.name)), onClear: sel.clear, reload: suites.reload, dock: 'foot',
  });
  const judges = useCalibrations([...new Set((all ?? []).flatMap((o) => judgesOf(specOf(o))))]);
  const columns: Column<ApiObject>[] = [
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (o) => <SuiteStatus suite={o.name} /> },
    { key: 'suite', header: 'Suite', sort: byName, hideable: false, cell: (o) => <SuiteName obj={o} /> },
    { key: 'dataset', header: 'Dataset', phoneLabel: true,
      cell: (o) => {
        const d = specOf(o).dataset;
        return d ? <EntityLink kind="dataset" name={d} className="su-nw" /> : null;
      } },
    // "2 checks: 1 code, 1 judge" says what it is: no label before it on a phone.
    { key: 'checks', header: 'Checks', phoneLabel: false, cell: (o) => <ChecksCell spec={specOf(o)} /> },
    { key: 'last', header: 'Last result', phoneLabel: true, cell: (o) => <SuiteLast suite={o.name} /> },
    { key: 'trend', header: 'Trend', phone: 'hide', cell: (o) => <SuiteTrend suite={o.name} /> },
    // phone: 'line' keeps the judges in a phone row whatever comes before them: a table that places a column leaves
    // off the unplaced ones past its sixth.
    { key: 'judges', header: 'Judges', phone: 'line', phoneLabel: true,
      cell: (o) => {
        const names = judgesOf(specOf(o));
        return names.length ? <span className="ev-sj">{names.map((j) => <JudgeChip key={j} name={j} read={lookup(judges, j)} />)}</span> : null;
      } },
    { key: 'actions', header: '', label: 'Actions', hideable: false, align: 'right',
      cell: (o) => (
        <span className="su-acts">
          <StartRunButton suite={o.name} variant="outline" />
          <EditSuiteButton suite={o} onSaved={suites.reload} />
        </span>
      ) },
  ];
  const cols = useColumns('suites', columns);
  // none: the suites were read and there is none. While they load, and when they cannot be read, nothing says so.
  const none = !!all && all.length === 0;
  // The editor's sheet is drawn where its button is, inside the empty state. A sheet starts its own text over
  // (sheet.css), so it takes none of the empty state's centered, muted text.
  const empty: ListEmpty = changer
    ? {
      icon: 'eval', title: 'No suites yet',
      body: 'A suite says what good means for an operation: the cases it runs and the checks each answer must pass.',
      action: <NewSuiteButton onSaved={suites.reload} />,
      link: HOW,
    }
    : {
      icon: 'eval', title: 'No suites yet',
      body: 'A person with the change role adds the first suite: the cases an operation runs and the checks each answer must pass.',
      action: <Button href={DOCS} newTab icon="ext">Read about suites</Button>,
    };
  return (
    <div className="ev-page">
      <SectionHeader tab="suites" counts={{ suites: all?.length }} actions={none ? undefined : <NewSuiteButton onSaved={suites.reload} />} />
      {!none && (
        <Toolbar label="Suites" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
          <SearchField {...tools.search} placeholder="Search suites" help />
          <FilterBuilder {...tools.builder} />
        </Toolbar>
      )}
      {changer && bulk.banner}
      {/* With no suite at all a filter left in the address matches nothing because there is nothing: how to start. */}
      <ListBody className="su-list" label="Suites" density={density}
        loading={!all && !suites.error} error={suites.error} onRetry={suites.reload}
        {...tools.body} filtered={tools.filtered && !none} empty={empty}>
        <DataTable label="Suites" rows={tools.rows} columns={cols.columns} rowKey={(o) => o.name} stickyHeader density={density}
          sort={{ key: 'suite', dir: 'asc' }}
          selected={changer ? sel.selected : undefined} onSelect={changer ? sel.onSelect : undefined} />
      </ListBody>
      {/* The bar of the ticked rows is docked under the list (useBulk's dock): it stays in view while the list scrolls. */}
      {changer && bulk.bar}
      {bulk.drawer}
    </div>
  );
}
