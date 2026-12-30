// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Runs tab at #/evals: every run, newest first, 50 at a time, with the operation it tested, its result, what
// it cost and its status. It is a list of things in time, built as the Traces list is: one toolbar (the range, the
// search, Add filter, the columns menu and the row height), the kit's table with the status mark first and the
// runs under their day, and ListBody for loading, error, empty and the count.
//
// The address is the state. The four filters the server takes (suite, operation, kind, status) are under their
// keys and are sent as they are: #/evals?operation=support.reply. The server takes no text, no dates and no
// order, so the page does those three itself, over the runs it has loaded:
//   range   ?range=7d. The list is newest first, so the runs of a range are the first of it: the rows stop at the
//           range's start, and so does Load more.
//   search  ?q=smoke. The words are looked for in a loaded run's id, suite, operation, kind, result, status and stop
//           reason. While older runs are not loaded the footer says so ("3 of 50 runs loaded") and keeps Load more.
//   order   ?order=cost.desc. A press on Started or Cost orders the loaded runs; out of the order of time the
//           rows are not under their day, and each says its date.
// The server pages the list: Load more adds the next 50, and a new filter starts over. A row's first mark is the
// run's state said once: a finished run's is its verdict, as a suite's row draws it (the green check passed, the
// red cross failed, the empty ring undecided), and a run that is not done has its status's (the spinning ring
// while it runs). Nothing follows a run's id on its line. Result answers "did it pass" in plain words, the part
// the suites and the experiments lists draw too (ResultWord): a finished run's outcome with the score its verdict
// read and how many cases failed ("Passed 1.000", "Failed 0.412 · 3 cases failed"), and Undecided in the secondary
// tone, still with its score and then why nothing decided it, in a few words ("Undecided 1.000 · no baseline"),
// for a run that ended with nothing deciding it. A run that is not done is none of
// the three: a running one says how far it is ("12 of 40", useRunProgress), and one that stopped, failed or waits
// says so with why; on a phone those words are the card's Status. The mark holds the color. What a run cost and
// how long it took are the kit's measure chips, at the right of their columns, neutral unless the run stopped on
// its spend. A phone's card has fixed lines (phoneColumns): the suite and the result; the operation and the start;
// then Status or Why, Cost, Duration and the run's id, each after its label on a line of the kit's label grid.
// A line with nothing to say is left out whole.
// The Runs tab counts the runs this list has loaded, as the list's own footer does: the server pages the runs and
// gives no total (shell/counts.tsx). A filtered list is not the tab's, so the shell reads the number then.
// The suites have a tab of their own (Suites.tsx).
import { type ReactElement, useMemo, useRef, useState } from 'react';
import { api } from '../../api/client';
import { costDecimals, count, utcStamp, utcTime } from '../../lib/format';
import { useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { href, navigate, useRoute } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip, DurationChip } from '../../ui/Chip';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { useColumns, useDensity } from '../../ui/columns';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import type { Filters } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { matchesText, useListFilter } from '../../ui/listFilter';
import { fromAddress, toAddress } from '../../ui/listTools';
import { RangeChip } from '../../ui/RangeChip';
import { SearchField, type SearchForm } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusIcon } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { dayOf } from '../traces/list';
import { fmtScore, importOf, recorded, type RunList, type RunVerdict, type SuiteSpec } from './evals';
import { ResultWord } from './ResultWord';
import { failedWords, KIND_WORDS, kindWords, orderOf, RUN_FACETS, RUN_RANGES, type RunListItem, runMs, runText, sinceOf, sortOf } from './runs';
import { ResultMark } from './RunResult';
import { RunCost, RunState, RunWhy, runHref } from './RunState';
import { StartRunButton } from './StartRun';
import { type RunProgress, useRunProgress } from './useRunProgress';
import { RESULT_WORDS, undecidedWhy } from './verdicts';
import './runs.css';

const RUNS = '/admin/v1/eval/runs';
// PAGE is how many runs one read asks for.
export const PAGE = 50;

// Older is the pages read past the first for one filter (key). list numbers the list they belong to: each start
// over gets a new number, so the answer to a page asked of an earlier list is told from this one's, also when
// the filter is the same again.
interface Older { key: string; list: number; runs: RunListItem[]; next?: string; read: boolean; busy: boolean; error?: unknown }
let lists = 0;
const fresh = (key: string): Older => ({ key, list: ++lists, runs: [], read: false, busy: false });

// useRunPages reads the runs the filters match: the newest PAGE, then each older page more() asks for, appended
// in order. A new filter drops the older pages of the last one and starts over from the newest. So does coming
// back to an earlier filter: a page still being read for it then is dropped when it answers, since it follows
// pages this list does not hold.
function useRunPages(filters: Filters) {
  const key = JSON.stringify(filters);
  const first = useApi<RunList>(RUNS, { ...filters, limit: PAGE });
  const [held, setHeld] = useState<Older>(() => fresh(key));
  // Forget the older pages as soon as the filter changes, so coming back to an earlier filter starts over too.
  if (held.key !== key) setHeld(fresh(key));
  const older = held.key === key ? held : fresh(key);
  const next = older.read ? older.next : first.data?.next_cursor;
  const more = () => {
    if (!next || older.busy) return;
    const { list } = older;
    setHeld({ ...older, busy: true, error: undefined });
    api.get<RunList>(RUNS, { ...filters, limit: PAGE, cursor: next }).then(
      (page) => setHeld((h) => (h.list !== list ? h : { ...h, runs: [...h.runs, ...page.runs], next: page.next_cursor, read: true, busy: false })),
      (error: unknown) => setHeld((h) => (h.list !== list ? h : { ...h, busy: false, error })),
    );
  };
  const runs: RunListItem[] | undefined = first.data && [...first.data.runs, ...older.runs];
  return { first, runs, next, more, busy: older.busy, error: older.error };
}

// LABELS are the filters GET /admin/v1/eval/runs takes, as Add filter names them: runs.ts's facets with the labels
// a person reads. A status reads as its mark does ("Done"), and the panel starts on the failed runs.
const LABELS: Record<string, string> = { suite: 'Suite', operation: 'Operation', kind: 'Kind', status: 'Status' };
const FIELDS: FilterField[] = RUN_FACETS.map((f) => ({
  ...f,
  label: LABELS[f.key] ?? f.label,
  ...(f.key === 'status' ? { first: 'failed', format: (v: string) => statusOf(v).word } : {}),
}));
// What the address keeps through a change of the filter: the range and the order are no part of it.
const KEEP = ['range', 'order'];

const uniq = (xs: (string | undefined)[]) => [...new Set(xs.filter((x): x is string => !!x))].sort();

// useFields is FIELDS with the project's suites, and the operations they test, as the names Suite and Operation
// suggest under their box, in place of a name typed from memory. They are suggestions and no more (free): a run
// outlives its suite, and an operation may have runs no suite tests now, so the box takes any name, as the
// address does. While the suites are not read, and when they cannot be, both fields are a plain box as before.
function useFields(): FilterField[] {
  const suites = useObjects('suite').data;
  return useMemo(() => {
    if (!suites?.length) return FIELDS;
    const names = uniq(suites.map((o) => o.name));
    const operations = uniq(suites.map((o) => (o.spec as Partial<SuiteSpec> | undefined)?.operation));
    return FIELDS.map((f) => (f.key === 'suite' ? { ...f, values: names, free: true } : f.key === 'operation' && operations.length ? { ...f, values: operations, free: true } : f));
  }, [suites]);
}

// SEARCH_HELP is what the search's info button says: the search takes plain words and no typed filter, which
// Add filter is for.
const SEARCH_HELP: SearchForm[] = [
  { term: 'smoke', says: "Runs with the word in their id, suite, operation, kind, result, status or stop reason" },
];

// Search is the toolbar's search field over ?q=. Each keystroke narrows the loaded runs at once and writes the
// address in place (onType); Enter, or the focus leaving the field, makes what was typed one step of the history
// (onSettle), so one Back undoes one search. The text follows the address when that changes under the field
// (Back, a link, Clear filters); text that reads the same stays as typed.
function Search({ q, onType, onSettle }: { q: string; onType(q: string): void; onSettle(q: string): void }) {
  const [text, setText] = useState(q);
  const [seen, setSeen] = useState(q);
  if (seen !== q) {
    setSeen(q);
    if (text.trim() !== q) setText(q);
  }
  return (
    <SearchField value={text} placeholder="Search runs" help={SEARCH_HELP} onCommit={(v) => onSettle(v.trim())}
      onChange={(v) => {
        setText(v);
        onType(v.trim());
      }} />
  );
}

// Started is a run's start in its column: the time of day, after its date where the rows are not under their day.
function Started({ at, dated }: { at: string; dated: boolean }) {
  return <span className="rl-at" title={`${utcStamp(at, true)} UTC`}>{dated ? utcStamp(at) : utcTime(at, false)}</span>;
}

const byStart = (a: RunListItem, b: RunListItem) => Date.parse(a.created_at) - Date.parse(b.created_at);
// costOf is a run's cost as its cell shows it: undefined where the cell is a dash (an imported run whose tool
// wrote none), which is no $0.00.
const costOf = (r: RunListItem): number | undefined => (recorded(r.spent_usd, r.kind === 'import') ? r.spent_usd : undefined);
// byCost orders the runs by cost. A run with no recorded cost comes after every run that has one, whichever way
// the column is ordered: the table turns the answer around for highest first (desc), so it is turned here first.
const byCost = (desc: boolean) => (a: RunListItem, b: RunListItem): number => {
  const [x, y] = [costOf(a), costOf(b)];
  if (x === undefined || y === undefined) return x === y ? 0 : (x === undefined) === desc ? -1 : 1;
  return x - y;
};

// RunMark is a row's first mark. A done run's is its verdict, the mark a suite's row leads with (ResultMark): the
// list then reads passed, failed and undecided at a glance, and not every finished run as a green check. A done
// run with no verdict (a calibration, a run an older server lists) is the empty ring under its own name. A run
// that is not done has its status's mark, named with why it stopped (RunState).
function RunMark({ run }: { run: RunListItem }) {
  if (run.status !== 'done' || run.stop_reason) return <RunState run={run} />;
  return run.verdict ? <ResultMark result={run.verdict.result} /> : <StatusIcon tone="none" label="Done: no result" />;
}

// Undecided is why nothing decided a verdict, in a few words (undecidedWhy): what a row says after "Undecided" and
// its score, as a judge's row says its reason after its bar. Never empty.
function Undecided({ verdict }: { verdict: RunVerdict }) {
  return <span className="rl-und">{undecidedWhy(verdict)}</span>;
}

// kindCell is a run's kind in the secondary tone. An imported run's is the one word "Imported", as a fact chip
// with the tool it came from in its tooltip: "Imported from promptfoo" wrapped, and made its row taller than the rest.
function kindCell(run: RunListItem): ReactElement {
  if (importOf(run)) return <Chip size="sm" title={kindWords(run)}>{KIND_WORDS.import}</Chip>;
  return <span className="muted">{kindWords(run)}</span>;
}

// sourceChip is the id an imported run has in the tool it came from: the kit's code chip, since it is a raw id
// that leads nowhere here, with what it is in its tooltip. Nothing for a run that is not imported, or has none.
function sourceChip(run: RunListItem): ReactElement | null {
  const imp = importOf(run);
  return imp?.source ? <Chip mono title={`The id of this run in ${imp.format || 'the tool it came from'}`}>{imp.source}</Chip> : null;
}

// costCell is what a run cost, and nothing for a run with no recorded cost: the table draws its dash. digits is
// the precision the column's costs share. (A function and no component, here and below: the table reads an empty
// cell from what the cell answers.)
function costCell(run: RunListItem, digits: number): ReactElement | null {
  const usd = costOf(run);
  return usd === undefined ? null : <RunCost run={run} usd={usd} digits={digits} />;
}

// resultCell answers "did it pass". A run that ended says its verdict in words, as a suite's last result does:
// Passed or Failed, the score the verdict read, then how many of its cases failed where the run counts them (its
// answers, for a run with repeats: failedWords). Undecided, in the secondary tone, is for a run that ended with
// nothing deciding it (no bar, an interval that leaves it open): it still shows its score, and counts no failed
// case; after the score it says why nothing decided it, in a few words in the secondary tone (Undecided). On a
// phone the card says those words on a line of its own (WHY_OPEN), so not here. The verdict's sentence is the
// title. A done run that ended early (at the precision it was to stop at) has
// its outcome too, then why it ended. A run that is not done has no outcome, though the server lists an
// undecided verdict for it: a running one says how far it is, its cases with a result of the cases it reads
// (progress, where that is known), and any other says its status with why it stopped (RunWhy). On a phone the
// card's Status says those words, so the cell then holds the outcome or the progress alone. A cell with nothing
// to say answers nothing, and the table draws its dash.
function resultCell(run: RunListItem, progress: RunProgress | undefined, phone: boolean): ReactElement | null {
  if (run.status !== 'done') {
    if (run.status !== 'running') return phone ? null : <RunWhy run={run} />;
    if (!progress) return null;
    const said = `${count(progress.done)} of ${count(progress.total)}`;
    return <span className="rl-prog" title={`${said} cases have a result`}>{said}</span>;
  }
  const why = !phone && run.stop_reason ? <RunWhy run={run} /> : null;
  const v = run.verdict;
  if (!v) return why;
  // The count goes with a result that is decided, and the reason with one that is not.
  const failed = v.result !== 'undecided' && failedWords(run);
  const open = v.result === 'undecided' && !phone;
  const outcome = (
    <ResultWord word={RESULT_WORDS[v.result]} quiet={v.result === 'undecided'} title={v.sentence}>
      {v.score !== null && <b>{fmtScore(v.score)}</b>}
      {failed && (v.score !== null ? ` · ${failed}` : failed)}
      {open && v.score !== null && ' · '}
      {open && <Undecided verdict={v} />}
    </ResultWord>
  );
  return why ? <span className="rl-res">{outcome}{why}</span> : outcome;
}

// columnsOf are the wide table's columns. A run's id stands alone on its line: what a run that is not done has to
// say is under Result. A phone's card is made of the same columns, placed line by line (phoneColumns). dated is false while the rows sit under their day: Started is then the time alone. desc
// says the list is ordered highest first, which Cost's order reads. digits is the decimals the costs of the runs
// shown share (costDecimals over them), so their digits line up at the column's right edge, whatever filter or
// search chose the runs. progress is how far each running run is, by its id.
function columnsOf(phone: boolean, dated: boolean, desc: boolean, digits: number, progress: ReadonlyMap<string, RunProgress>): Column<RunListItem>[] {
  return [
    {
      key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (r) => <RunMark run={r} />,
    },
    { key: 'run', header: 'Run', mono: true, cell: (r) => r.id },
    {
      key: 'suite',
      header: 'Suite',
      cell: (r) => {
        // An imported run has no suite. What it has is its id in the tool it came from: a code chip, so it does
        // not read as a suite's name.
        if (importOf(r)) return sourceChip(r);
        // The suite's tag opens the list filtered to the suite: a suite has no page of its own.
        return r.suite ? <EntityLink kind="suite" name={r.suite} variant="tag" /> : null;
      },
    },
    // What a narrow window leaves out, so the list does not scroll sideways beside the sidebar (the kit's
    // Column.from): the kind under 1280px and the operation under 1152px. The run's page says both under its name.
    {
      key: 'operation', header: 'Operation', from: 1152,
      cell: (r) => (r.operation ? <EntityLink kind="operation" name={r.operation} variant="tag" /> : null),
    },
    { key: 'kind', header: 'Kind', from: 1280, cell: kindCell },
    { key: 'result', header: 'Result', cell: (r) => resultCell(r, progress.get(r.id), phone) },
    {
      key: 'cost', header: 'Cost', align: 'right', sort: byCost(desc), sortFirst: 'desc',
      cell: (r) => costCell(r, digits),
    },
    {
      // How long the run took, from its start to its end: a run that has not ended, and an imported one, has none.
      // Under 1280px the run's page says it, so the list does not scroll sideways.
      key: 'duration', header: 'Duration', align: 'right', from: 1280,
      cell: (r) => {
        const ms = runMs(r);
        return ms === undefined ? null : <DurationChip ms={ms} />;
      },
    },
    {
      key: 'started', header: 'Started (UTC)', label: 'Started', align: 'right', sort: byStart, sortFirst: 'desc',
      cell: (r) => <Started at={r.created_at} dated={dated} />,
    },
  ];
}

// WHY is a run's status in words on a phone, the first of its card's labelled values: a phone has no tooltip to
// read the status mark with, and the card's first line has no room for a sentence. A done run's mark and its
// result say it all, so it has none. It is no column of the wide table.
const WHY: Column<RunListItem> = {
  key: 'why', header: 'Status', phone: 'line', phoneLabel: true, hideable: false,
  cell: (r) => (r.status === 'done' && !r.stop_reason ? null : <RunWhy run={r} whole />),
};

// WHY_OPEN is, on a phone, why nothing decided a finished run: the words the wide table says after "Undecided" and
// its score, on a line of their own under the label Why. A run that is not done says its status there instead (WHY).
const WHY_OPEN: Column<RunListItem> = {
  key: 'open', header: 'Why', phone: 'line', phoneLabel: true, hideable: false,
  cell: (r) => (r.status === 'done' && r.verdict?.result === 'undecided' ? <Undecided verdict={r.verdict} /> : null),
};

// phoneColumns are the columns as a phone's card draws them, so every card has the same lines:
//   1  the suite, and the result at the line's end. The suite is the card's name: it says what was run, where the
//      run's id says nothing to a person. A run with no suite is named by what it is ("Calibration", "Imported
//      from promptfoo"). The name is plain text, the card's link to the run.
//   2  the operation as its tag, and the start at the line's end (runs.css).
//   3  the labelled values, each on a line of the kit's label grid: Status (a run that is not done) or Why (an
//      undecided one), Cost, Duration, the id an imported run has in its own tool, and the run's id.
// A cell with nothing to say is left out with its label (the kit's rule), so a line with nothing in it is gone
// whole. columns are the wide table's, as the columns menu left them: a column hidden there is not drawn here
// either, except the name.
function phoneColumns(columns: Column<RunListItem>[]): Column<RunListItem>[] {
  const by = new Map(columns.map((c) => [c.key, c]));
  const grid = (key: string): Column<RunListItem>[] => {
    const c = by.get(key);
    return c ? [{ ...c, phone: 'line', phoneLabel: true, phoneInline: false }] : [];
  };
  const bare = (key: string): Column<RunListItem>[] => {
    const c = by.get(key);
    return c ? [{ ...c, phone: 'line', phoneLabel: false, phoneInline: false }] : [];
  };
  const result = by.get('result');
  return [
    ...columns.filter((c) => c.icon),
    // Every column says where it goes (phone): a table that places any column leaves one past the sixth off a
    // phone unless it does (ui/DataTable.tsx, places).
    { key: 'suite', header: 'Suite', phone: 'title', cell: (r) => r.suite || kindWords(r) },
    ...(result ? [{ ...result, phone: 'end' as const, phoneLabel: false, phoneInline: false }] : []),
    ...bare('operation'),
    ...bare('started'),
    WHY,
    WHY_OPEN,
    ...grid('cost'),
    ...grid('duration'),
    ...(by.has('suite') ? [{ key: 'source', header: 'Source', phone: 'line' as const, phoneLabel: true, cell: sourceChip }] : []),
    ...grid('run'),
  ];
}

export function Evals(): ReactElement {
  // The address is the state: the four filters under their keys, sent to the server as they are, the search
  // under q, and the range and the order, which a change of the filter keeps.
  const address = useListFilter('evals', FIELDS, { keep: KEEP });
  const { query } = useRoute();
  const range = RUN_RANGES.find((r) => r.value === query.get('range')) ?? RUN_RANGES[0];
  const sort = sortOf(query.get('order'));
  const q = address.q.trim();
  const fields = useFields();
  const pages = useRunPages(address.filters);
  const mayRun = can(useSession(), 'change');
  const phone = usePhone();
  const [density, setDensity] = useDensity('eval-runs');

  // now is the time the range ends and the day rows count from: it moves only with the range and the filter,
  // so a re-render shows the same runs.
  const clockKey = `${range.value} ${JSON.stringify(address.filters)}`;
  const clock = useRef<{ key: string; now: Date } | null>(null);
  if (clock.current?.key !== clockKey) clock.current = { key: clockKey, now: new Date() };
  const now = clock.current.now;

  // loaded is every run read; inRange the ones the range holds, the first of them as the list is newest first;
  // rows the ones the search leaves.
  const loaded = useMemo(() => pages.runs ?? [], [pages.runs]);
  const since = sinceOf(range.value, now);
  const inRange = useMemo(() => (since === undefined ? loaded : loaded.filter((r) => Date.parse(r.created_at) >= since)), [loaded, since]);
  const rows = useMemo(() => (q ? inRange.filter((r) => matchesText(q, ...runText(r))) : inRange), [inRange, q]);
  // Older runs are worth asking for while the server has some and the last one read is still inside the range.
  const more = pages.next !== undefined && inRange.length === loaded.length ? pages.more : undefined;

  // go writes the range or the order, as one step of the history; the filter and the search stay.
  const go = (patch: { range?: string; order?: string }) => {
    const next = new URLSearchParams(query);
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v);
      else next.delete(k);
    }
    const text = next.toString();
    navigate(`${href('evals')}${text ? `?${text}` : ''}`);
  };
  // A search being typed replaces the address in place; when it settles, the address it started from gets its
  // entry back and the search follows it as one step.
  const typing = useRef<{ from: string; at: string } | undefined>(undefined);
  const search = (text: string, settle: boolean) => {
    const here = window.location.hash;
    const from = typing.current?.at === here ? typing.current.from : undefined;
    if (!settle) {
      if (text === q) return;
      address.onChange(address.filters, text, 'replace');
      typing.current = { from: from ?? here, at: window.location.hash };
      return;
    }
    typing.current = undefined;
    if (from === undefined) {
      if (text !== q) address.onChange(address.filters, text);
      return;
    }
    // Put the entry the typing replaced back, then add the settled search after it.
    address.onChange(address.filters, text, 'replace');
    const to = window.location.hash;
    if (to === from) return;
    history.replaceState(null, '', from || '#/evals');
    navigate(to);
  };

  const sorted = sort.key === 'started';
  const desc = sort.dir === 'desc';
  const digits = useMemo(() => costDecimals(rows.flatMap((r) => costOf(r) ?? [])), [rows]);
  const progress = useRunProgress(rows);
  const cols = useColumns('eval-runs', useMemo(() => columnsOf(phone, !sorted, desc, digits, progress), [phone, sorted, desc, digits, progress]));
  // A phone's card has its own lines, made of the same columns.
  const shown = useMemo(() => (phone ? phoneColumns(cols.columns) : cols.columns), [phone, cols.columns]);
  const filtered = Object.keys(address.filters).length > 0;
  // narrowed: a filter, a search or a range could be why the list is empty, so the toolbar stays to change it.
  const narrowed = filtered || q !== '' || range.value !== 'all';
  // A project with no run at all: the state holds the one filled button, so the header and the toolbar stand back.
  const firstUse = pages.runs !== undefined && !loaded.length && !filtered;
  // With a search the footer counts what it found of the runs it looked in: every run of the range once all are
  // read, else the ones loaded so far.
  const searching = q !== '' && rows.length < inRange.length;
  const older = q !== '' && more !== undefined && !firstUse;

  return (
    <div className="ev-page">
      <SectionHeader
        tab="evals"
        // The tab's number is the runs loaded, of every run: a filter's runs are not the tab's, and the shell then
        // reads the number itself.
        counts={filtered ? undefined : { evals: pages.runs?.length }}
        // While older runs are not loaded the number is how many there are at least: the tab says "50+".
        atLeast={filtered ? undefined : { evals: pages.next !== undefined }}
        actions={<><Button size="sm" href={href('drift')}>Verdict drift</Button>{!firstUse && <StartRunButton variant="primary" />}</>}
      />
      {!firstUse && (
        <Toolbar label="Runs" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
          <RangeChip label="Time range" value={range.value} options={RUN_RANGES}
            onChange={(v) => go({ range: v === 'all' ? undefined : v })} />
          <Search q={q} onType={(text) => search(text, false)} onSettle={(text) => search(text, true)} />
          <FilterBuilder fields={fields} value={fromAddress(address.filters, '', fields)}
            onChange={(terms) => address.onChange(toAddress(terms, '', fields).filters, q)} />
        </Toolbar>
      )}
      <ListBody
        label="Runs"
        density={density}
        loading={pages.runs === undefined && !pages.first.error}
        error={pages.first.error ?? pages.error}
        onRetry={pages.first.error ? pages.first.reload : pages.more}
        count={rows.length}
        total={searching ? inRange.length : undefined}
        noun={searching && more ? ['run loaded', 'runs loaded'] : ['run', 'runs']}
        filtered={narrowed && !firstUse && !older}
        onClear={() => navigate(href('evals'))}
        filteredHint={range.value !== 'all' ? `Nothing matches in the ${range.label.toLowerCase()}.` : undefined}
        // An older run may match a search of the ones loaded: the one button reads those, and clearing is the link.
        empty={older ? {
          icon: 'filter',
          title: `No match in the ${count(inRange.length)} runs loaded`,
          body: 'The search looks in the runs loaded so far.',
          action: <Button held={pages.busy} onClick={more}>{pages.busy ? 'Loading' : 'Search older rows'}</Button>,
          link: { label: 'Clear filters', href: href('evals') },
        } : {
          icon: 'eval',
          title: 'No runs yet',
          body: `A run tests one side of an operation on a suite's cases. ${mayRun ? 'Pick a suite, the side to test and the cases.' : 'A person with the change role starts one here.'}`,
          action: mayRun ? <StartRunButton variant="primary" size="md" /> : undefined,
        }}
        onMore={more}
        busy={pages.busy}
      >
        <DataTable rows={rows} columns={shown} rowKey={(r) => r.id} label="Runs" rowHref={(r) => runHref(r.id)}
          stickyHeader density={density} groupBy={sorted ? (r) => dayOf(r.created_at, now) : undefined}
          sort={sort} onSort={(s) => go({ order: orderOf(s) })} />
      </ListBody>
    </div>
  );
}
