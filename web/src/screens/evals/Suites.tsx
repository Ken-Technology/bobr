// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Suites tab at #/suites, built as every list page is: one toolbar (search, Add filter, the columns menu and
// the row height) over every suite in one table, in the list's own scroll box with its count. A row is one line.
// It leads with its last result as a status mark (the newest done run's verdict), then its name, the operation it
// tests, its dataset, its checks counted by kind, the last result in words with the score it read, the trend of
// its runs and its judges, each a link with the kit's word for how far it is trusted (the first, then "+N"). The
// operation and the dataset are their tags, the shape each has wherever it is named. The row's
// two actions, Start a run (StartRun.tsx) and Edit (SuiteEditor.tsx), are in its More menu. On a phone a row is
// the mark, the name and the menu, then the operation and the last result, each after its label.
// A suite has no page: its name opens the runs list filtered to it, and the row itself opens nothing.
// The filter is in the address (operation, dataset and the text), through useListTools.
import { type ReactElement, useEffect, useMemo, useState } from 'react';
import { api } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { howMany } from '../../lib/changeSets';
import { count, dateShort, NONE } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { editRole, useObjects, useSharedGet } from '../../lib/objects';
import { useSelection } from '../../lib/selection';
import { can, useSession } from '../../session/session';
import { navigate } from '../../shell/route';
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
import { type MoreItem, MoreMenu } from '../../ui/MoreMenu';
import { SearchField } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusIcon } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { Toolbar } from '../../ui/Toolbar';
import {
  type CalibrationAnswer,
  codeChecksWords,
  fmtBetween,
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
import { ResultWord } from './ResultWord';
import { ResultMark } from './RunResult';
import { runHref } from './RunState';
import { StartRun } from './StartRun';
import { NewSuiteButton, SuiteEditor } from './SuiteEditor';
import { suiteActions } from './SuitesBulk';
import './suites.css';

const RUNS = '/admin/v1/eval/runs';
// TREND_RUNS is how many of a suite's newest runs its row reads: the trend draws up to 20.
const TREND_RUNS = 20;

// JUDGES_SHOWN is how many of a suite's judges its row names before "+N".
const JUDGES_SHOWN = 1;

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

// checksShort is a suite's checks as its one-line cell says them, under the column's own head: the counts by kind
// without the total checksWords leads with, "2 code, 1 judge", "1 judge", "No checks".
export function checksShort(spec: Partial<SuiteSpec> | undefined): string {
  const words = checksWords(spec);
  const at = words.indexOf(': ');
  if (at < 0) return words;
  const kinds = words.slice(at + 2);
  // One check says its kind alone ("1 check: judge"): with its count it reads as the others do.
  return /^\d/.test(kinds) ? kinds : `1 ${kinds}`;
}

// Unread is a cell whose read failed: the faint dash every empty cell shows, with why in its title.
function Unread() {
  return <span className="none" title="Could not be read">{NONE}</span>;
}

// useSuiteRuns is a suite's newest runs. A row's status mark, Last result and Trend cells share the one request.
function useSuiteRuns(suite: string) {
  return useSharedGet<RunList>(RUNS, { suite, limit: TREND_RUNS });
}

// Trend draws up to 20 runs' scores, oldest left, as one line with a dot on the latest: the kit's look of a small
// trend, in the text's grey. Its name says how many runs and which score they read, and its title the latest
// score and the range over the runs; the score itself is in Last result, beside it. One run is its dot alone, where
// the latest run's is: a dash in its place would read as a level line.
function Trend({ points }: { points: TrendPoint[] }) {
  if (points.length < 1) return null;
  const W = 56;
  const H = 20;
  const PAD = 3;
  // One run is one point, at the trend's end where the latest run's dot is.
  const x = (i: number) => (points.length < 2 ? W - PAD : PAD + (i * (W - 2 * PAD)) / (points.length - 1));
  // The y axis spans the scores, and at least 0.05, so runs that scored the same draw a level line.
  let lo = Math.min(...points.map((p) => p.score));
  let hi = Math.max(...points.map((p) => p.score));
  if (hi - lo < 0.05) {
    lo = (lo + hi) / 2 - 0.025;
    hi = lo + 0.05;
  }
  const y = (v: number) => PAD + ((hi - v) / (hi - lo)) * (H - 2 * PAD);
  const last = points[points.length - 1];
  return (
    <span className="su-tr" title={trendText(points)}>
      <svg className="su-trend" width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`Trend of ${howMany(points.length, 'run')}${codeChecksWords(points)}`}>
        {points.length > 1 && <polyline className="su-tl" points={points.map((p, i) => `${x(i)},${y(p.score)}`).join(' ')} />}
        <circle className="su-tp" cx={x(points.length - 1)} cy={y(last.score)} r={2.25}>
          <title>{`${last.id} · ${dateShort(last.at)} · ${fmtScore(last.score)}${last.codeChecks ? ' on the code checks' : ''}`}</title>
        </circle>
      </svg>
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

// JudgeChip is one judge in a suite's row: the judge as its tag, the shape a judge has in every list's cell (the
// kind's icon and the name, the whole tag the link to its page), then the kit's word for how far it is trusted
// ("Trusted", "Not trusted yet", "Not calibrated") in plain text in the secondary tone, as the Judges tab says
// it. No mark: the row's one mark is the suite's last result, so the row says one state in color. The reason the
// calibration gave is the word's title, and the judge's own page says it whole. A calibration that could not be
// read leaves the tag alone.
function JudgeChip({ name, read }: { name: string; read?: JudgeRead }) {
  const { data } = read ?? {};
  return (
    <span className="su-jc">
      <EntityLink kind="judge" name={name} variant="tag" className="sm su-jn" />
      {data && <span className="su-jw" title={data.reason}>{statusOf(data.status).word}</span>}
    </span>
  );
}

// Judges are a suite's judges in its row: the first as a chip, the rest as "+N", named in its title.
function Judges({ names, reads }: { names: string[]; reads: Record<string, JudgeRead> }) {
  const rest = names.slice(JUDGES_SHOWN);
  return (
    <span className="su-js">
      {names.slice(0, JUDGES_SHOWN).map((j) => <JudgeChip key={j} name={j} read={lookup(reads, j)} />)}
      {rest.length > 0 && <Chip size="sm" title={rest.join(', ')} aria-label={`and ${rest.join(', ')}`}>{`+${count(rest.length)}`}</Chip>}
    </span>
  );
}

// LastResult is a done run's result on one line, a link to the run: the result as the runs list says it
// (ResultWord: Passed or Failed, Undecided in the secondary tone), then the score the verdict read, its range in
// words ("between 0.847 and 0.995", the bracket form a report prints on hover), and "code checks" when that score
// is the code checks' alone. The verdict's sentence, which names the candidate, is the link's title and the run
// page's lead. A run an older server lists has no verdict: then the headline candidate's score and range.
function LastResult({ run }: { run: RunListItem }) {
  const v = run.verdict;
  const c = headline(run);
  const [low, high] = v ? [v.low, v.high] : [c?.low, c?.high];
  const rest = (
    <>
      <b>{fmtScore(v ? v.score : c?.score)}</b>
      <span className="su-ri" title={fmtInterval(low, high)}>{fmtBetween(low, high)}</span>
      {v?.measure === 'code_score' && <span className="su-rm">code checks</span>}
    </>
  );
  return (
    <a className="su-res" href={runHref(run.id)} title={v?.sentence ?? `Run ${run.id}`}>
      {v ? <ResultWord word={statusOf(v.result).word} quiet={v.result === 'undecided'}>{rest}</ResultWord> : <span className="resw"><span className="resw-d">{rest}</span></span>}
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
// (Passed, Failed, Undecided), from the row's one read of its runs. An undecided result is the empty ring, not the
// amber dash: it is neither a warning nor stale (ResultMark). A suite with no done run, a run an older server
// lists without a verdict and a read that failed have no status to read: each draws the empty ring under its own
// name.
function SuiteStatus({ suite }: { suite: string }) {
  const { data, error } = useSuiteRuns(suite);
  if (error) return <StatusIcon tone="none" label="Could not be read" />;
  if (!data) return null;
  const last = lastDone(data.runs) as RunListItem | undefined;
  if (!last) return <StatusIcon tone="none" label="No runs yet" />;
  return last.verdict ? <ResultMark result={last.verdict.result} /> : <StatusIcon tone="none" label="No verdict" />;
}

// SuiteTrend is the trend of a suite's runs, from the row's one read of them. Fewer than two runs with a score
// have no trend: the cell then shows the table's dash, as every cell with no value does.
function SuiteTrend({ suite }: { suite: string }) {
  const { data, error } = useSuiteRuns(suite);
  if (error) return <Unread />;
  if (!data) return null;
  const points = trendPoints(data.runs);
  return points.length < 1 ? <span className="none">{NONE}</span> : <Trend points={points} />;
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
  // doing is the row action open in its sheet: a run of a suite being started, or a suite being edited. The sheets
  // are drawn by the page, not in the row's cell, so a table cell's styles never reach them.
  const [doing, setDoing] = useState<{ what: 'run' | 'edit'; suite: ApiObject } | null>(null);
  const session = useSession();
  const mayRun = can(session, 'change');
  const mayEdit = can(session, editRole('suite'));
  // actionsOf are a row's actions, in its More menu: the ones the person's role may take.
  const actionsOf = (o: ApiObject): MoreItem[] => [
    ...(mayRun ? [{ key: 'run', label: 'Start a run', icon: 'play' as const, run: () => setDoing({ what: 'run', suite: o }) }] : []),
    ...(mayEdit ? [{ key: 'edit', label: 'Edit', icon: 'settings' as const, run: () => setDoing({ what: 'edit', suite: o }) }] : []),
  ];
  const columns: Column<ApiObject>[] = [
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (o) => <SuiteStatus suite={o.name} /> },
    { key: 'suite', header: 'Suite', sort: byName, hideable: false,
      cell: (o) => <EntityLink kind="suite" name={o.name} className="su-link" title={o.name} /> },
    // A phone card is the name and its menu, then the labelled values: the operation and the last result.
    { key: 'operation', header: 'Operation', phone: 'line', phoneLabel: true, phoneInline: true,
      cell: (o) => {
        const op = specOf(o).operation;
        return op ? <EntityLink kind="operation" name={op} variant="tag" className="sm" /> : null;
      } },
    { key: 'dataset', header: 'Dataset', phone: 'hide',
      cell: (o) => {
        const d = specOf(o).dataset;
        return d ? <EntityLink kind="dataset" name={d} variant="tag" className="sm" /> : null;
      } },
    { key: 'checks', header: 'Checks', phone: 'hide', cell: (o) => <span className="su-nw" title={checksWords(specOf(o))}>{checksShort(specOf(o))}</span> },
    { key: 'last', header: 'Last result', phone: 'line', phoneLabel: true, phoneInline: true, cell: (o) => <SuiteLast suite={o.name} /> },
    { key: 'trend', header: 'Trend', phone: 'hide', cell: (o) => <SuiteTrend suite={o.name} /> },
    { key: 'judges', header: 'Judges', phone: 'hide', cell: (o) => {
        const names = judgesOf(specOf(o));
        return names.length ? <Judges names={names} reads={judges} /> : null;
      } },
    // The row's menu ends its first line on a phone.
    { key: 'actions', header: '', label: 'Actions', hideable: false, align: 'right', phone: 'end',
      cell: (o) => <MoreMenu label={`More for suite ${o.name}`} items={actionsOf(o)} /> },
  ];
  const cols = useColumns('suites', columns);
  // none: the suites were read and there is none. While they load, and when they cannot be read, nothing says so.
  const none = !!all && all.length === 0;
  // The editor's sheet is drawn where its button is, inside the empty state. A sheet starts its own text over
  // (sheet.css), so it takes none of the empty state's centered, muted text.
  const empty: ListEmpty = changer
    ? {
      icon: 'suite', title: 'No suites yet',
      body: 'A suite says what good means for an operation: the cases it runs and the checks each answer must pass.',
      action: <NewSuiteButton onSaved={suites.reload} />,
      link: HOW,
    }
    : {
      icon: 'suite', title: 'No suites yet',
      body: 'A person with the change role adds the first suite: the cases an operation runs and the checks each answer must pass.',
      action: <Button href={DOCS} newTab icon="ext">Read about suites</Button>,
    };
  return (
    <div className="ev-page">
      <SectionHeader tab="suites" counts={{ suites: all?.length }} actions={none ? undefined : <NewSuiteButton header onSaved={suites.reload} />} />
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
      {doing?.what === 'run' && (
        <StartRun suite={doing.suite.name} onClose={() => setDoing(null)}
          onStarted={(run) => {
            setDoing(null);
            // The address first: a toast belongs to the screen the address names when it is said.
            navigate(runHref(run.id));
            toast(`Started the run ${run.id}.`);
          }} />
      )}
      {doing?.what === 'edit' && (
        <SuiteEditor object={doing.suite} onClose={() => setDoing(null)}
          onSaved={() => {
            setDoing(null);
            suites.reload();
          }}
          onDeleted={() => {
            setDoing(null);
            suites.reload();
          }} />
      )}
    </div>
  );
}
