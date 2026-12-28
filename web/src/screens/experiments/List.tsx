// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The experiment list, built as every list of the app is: the section header, one toolbar (the search, the filters,
// the columns and the row height), then the table in the box it scrolls in. Every experiment of the project is a
// row, newest started first and drafts last, with its current phase and the summary of its newest stored report:
// the split check, the primary metric's change and the verdict, a column each. The row's first mark carries the
// worst thing the row says, once: a broken guardrail or a split that went wrong is the red cross there, and else
// the mark is the experiment's own state. The split check and the verdict are then plain words (ResultWord, the
// part the runs and the suites lists draw their results with): no second mark, so a row never opens green and ends
// red. A cell is one line, so every row is the table's own height: what would take a second line (the arms' names,
// an interval beside several arms) is on a tooltip and on the experiment's page. The eight columns need more room
// than a 1280px window has: under 1380px the table gives up columns in steps instead of scrolling sideways in its
// box (STEPS). The list asks once, for every experiment, and filters in the browser (useListTools): the state and
// the operation sit in the address under their keys, the plain words of the search under q. New experiment, for the
// change role, opens the experiment form (ExperimentForm.tsx) over the list, on the operation the address names; a
// created draft opens its page.
import { useCallback, useMemo, useState, useSyncExternalStore } from 'react';
import type { components } from '../../api/schema';
import { delta } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { useColumns, useDensity } from '../../ui/columns';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { ResultWord } from '../evals/ResultWord';
import { ExperimentForm } from './ExperimentForm';
import { sig4Change } from './units';
import './list.css';

type S = components['schemas'];
type Summary = S['ExperimentSummary'];
type Comparison = S['Comparison'];
const PATH = '/admin/v1/experiments';
const STATES: S['ExperimentState'][] = ['draft', 'running', 'stopped', 'concluded'];
const DAY = 86400e3;

// What the split check and a verdict mean, on their words' tooltips. Their words and tones are not here, nor the
// experiment's state: ui/status.ts reads them, the split check as a split's and an arm's verdict as a comparison's.
const SPLIT_TITLE: Record<string, string> = {
  ok: 'Units per arm match the weights',
  too_few: 'Too few units to check the split yet',
  mismatch: 'Units per arm do not match the weights',
  leak: 'Some units reached more than one arm',
};
const VERDICT_TITLE: Record<string, string> = {
  untrustworthy: 'The split check failed, so no result is trusted',
  guardrail: 'An arm broke a guardrail',
};

// weights is the arms of a phase with their weights: "default 90 / low-thinking 10".
const weights = (p: NonNullable<Summary['phase']>) => p.arms.map((a) => `${a} ${lookup(p.weights, a) ?? 0}`).join(' / ');
// shares is the weights alone, in the arms' order: "90 / 10", what a row has room for beside its phase.
const shares = (p: NonNullable<Summary['phase']>) => p.arms.map((a) => lookup(p.weights, a) ?? 0).join(' / ');

// Weights is a phase's split after its number, on the phase's line: the shares, with the arms they belong to on
// the tooltip and for a screen reader. brief leaves the shares to the tooltip, where the row has no room for them.
function Weights({ p, brief }: { p: NonNullable<Summary['phase']>; brief?: boolean }) {
  if (brief) return <span className="sr exl-w">{`, ${weights(p)}`}</span>;
  // A phone row has no room for the shares beside the phase either: they are on the experiment's page.
  return (
    <span className="exl-sub exl-w hide-phone" title={weights(p)}>
      <span aria-hidden="true">{shares(p)}</span>
      <span className="sr">{weights(p)}</span>
    </span>
  );
}

const stateOf = (e: Summary) => e.spec.state ?? 'draft';

// newestFirst puts the latest start first and drafts last, then sorts by name.
function newestFirst(a: Summary, b: Summary): number {
  const da = stateOf(a) === 'draft';
  const db = stateOf(b) === 'draft';
  if (da !== db) return da ? 1 : -1;
  const ta = a.spec.started_at ? Date.parse(a.spec.started_at) : 0;
  const tb = b.spec.started_at ? Date.parse(b.spec.started_at) : 0;
  if (ta !== tb) return tb - ta;
  return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
}

// daysRunning counts whole days from the start to the end, or to now while it runs. A draft has none.
function daysRunning(e: Summary, now: number): string {
  if (stateOf(e) === 'draft' || !e.spec.started_at) return '';
  const end = e.spec.ended_at ? Date.parse(e.spec.ended_at) : now;
  const days = Math.floor((end - Date.parse(e.spec.started_at)) / DAY);
  if (days < 1) return 'under a day';
  return days === 1 ? '1 day' : `${days} days`;
}

// change is a comparison as the report gives it: the relative change and interval, else the absolute ones, else
// the change with no interval. The interval is its two ends in words, "−8.1% to +2.7%", as the experiment's page
// says it; raw is the bracket form a report prints, for the tooltip.
function change(c: Comparison): { value: string; interval: string; raw?: string } {
  const between = (low: string, high: string) => ({ interval: `${low} to ${high}`, raw: `[${low}, ${high}]` });
  if (c.relative !== undefined && c.relative_low !== undefined && c.relative_high !== undefined) {
    return { value: delta(c.relative), ...between(delta(c.relative_low), delta(c.relative_high)) };
  }
  if (c.change !== undefined && c.low !== undefined && c.high !== undefined) {
    return { value: sig4Change(c.change), ...between(sig4Change(c.low), sig4Change(c.high)) };
  }
  const value = c.relative !== undefined ? delta(c.relative) : c.change !== undefined ? sig4Change(c.change) : '';
  return { value, interval: 'no interval' };
}

// overruled is the experiment's verdict that replaces each arm's own: an untrustworthy split or a broken guardrail.
function overruled(e: Summary): string | undefined {
  const status = e.verdict?.status;
  return status === 'untrustworthy' || status === 'guardrail' ? status : undefined;
}

// Primary is the primary metric's name and after it its change with the interval, on one line. Several treatment
// arms follow one another on that line, each named, and their intervals are on the changes' tooltips (many): the
// line has no room for them. An experiment with no report yet names the metric it will be read by all the same.
function Primary({ e }: { e: Summary }) {
  const comparisons = e.primary?.comparisons ?? [];
  const old = e.phase && e.report_phase !== undefined && e.report_phase !== e.phase.number;
  return (
    <span className={comparisons.length > 1 ? 'exl-metric many' : 'exl-metric'}>
      <span>
        <span className="mono exl-metric-name">{e.primary?.metric ?? e.spec.primary.metric}</span>
        {old && <span className="exl-sub">{` Report of phase ${e.report_phase}`}</span>}
      </span>
      {!reported(e) && <span className="muted">No report yet</span>}
      {reported(e) && comparisons.length === 0 && <span className="muted">No comparison yet</span>}
      {reported(e) && comparisons.map((c) => {
        const { value, interval, raw } = change(c);
        return (
          <span key={c.variant} className="exl-line">
            {comparisons.length > 1 && <span className="exl-arm">{c.variant}</span>}
            <span className="exl-chg" title={raw && `Interval ${raw}`}>{value}</span>
            <span className="exl-ci" title={raw && `Interval ${raw}`}>{interval}</span>
          </span>
        );
      })}
    </span>
  );
}

// splitOff says the split check found the split wrong, which no result survives: red, where "too few units yet"
// is only early.
const splitOff = (e: Summary): boolean => !!e.split && statusOf(e.split, { of: 'split' }).tone === 'fail';

// Split is the split check in plain words, with what it means on hover. A split that is as planned, or too young
// to check, stands back in the secondary tone; one that is off is in the text's own, and the row's mark is red.
function Split({ e }: { e: Summary }) {
  if (!e.split) return null;
  return <ResultWord word={statusOf(e.split, { of: 'split' }).word} quiet={!splitOff(e)} title={lookup(SPLIT_TITLE, e.split)} />;
}

// Verdict is what the report concludes: the word per treatment arm, each named when there are several, or the one
// verdict that overrules them. Plain words: the row's first mark holds the color. A folded table has no Split
// column: there (split) a split that is not as planned is said after the verdict, and one as planned says nothing.
function Verdict({ e, split }: { e: Summary; split?: boolean }) {
  const over = overruled(e);
  const comparisons = e.primary?.comparisons ?? [];
  const many = !over && comparisons.length > 1;
  const off = split && e.split && e.split !== 'ok' ? <Split e={e} /> : null;
  const overWord = over && <ResultWord word={statusOf(over).word} title={lookup(VERDICT_TITLE, over)} />;
  if (over && !off) return overWord;
  return (
    <span className={many ? 'exl-res many' : 'exl-res'}>
      {over ? overWord : comparisons.map((c) => (
        <span key={c.variant} className="exl-line">
          {many && <span className="exl-arm">{c.variant}</span>}
          <ResultWord word={statusOf(c.verdict, { of: 'comparison' }).word} quiet={c.verdict === 'undecided'} />
        </span>
      ))}
      {off}
    </span>
  );
}

// worst is what a row's first mark says: the worst of the row. What overrules the report leads (a guardrail an
// arm broke, a split check that failed), then a split that is off, and else the experiment's own state. own says
// the mark is the state's: when it is not, the row says the state in words after the name (stateWord).
function worst(e: Summary): { value: string; of?: 'split'; own: boolean } {
  const over = overruled(e);
  if (over) return { value: over, own: false };
  if (splitOff(e)) return { value: e.split!, of: 'split', own: false };
  return { value: stateOf(e), own: true };
}

// Lead is the row's first mark, named by what it says: "Guardrail broken", or the state's word.
function Lead({ e }: { e: Summary }) {
  const w = worst(e);
  return <StatusMark value={w.value} of={w.of} />;
}

// stateWord is the experiment's state in plain words after its name, where the row's mark says something worse
// than the state: "Concluded" beside the red cross of a broken guardrail. A row whose mark is the state's own
// says it there, and draws nothing here.
function stateWord(e: Summary) {
  return worst(e).own ? null : <span className="exl-state">{statusOf(stateOf(e)).word}</span>;
}

// reported says whether an experiment has a report to show: a draft, and a phase too young, have none.
const reported = (e: Summary) => e.computed_at !== undefined || e.split !== undefined || e.verdict !== undefined;

// What the toolbar filters by. The state's words are the status mark's own; the operations are read off the rows.
const STATE_FIELD: ListField<Summary> = {
  key: 'state', label: 'State', values: STATES, words: Object.fromEntries(STATES.map((s) => [s, statusOf(s).word])),
  first: 'running', negatable: true, many: true, get: stateOf,
};
// What the plain words of the search look in: an experiment's name and its operation.
const searched = (e: Summary) => [e.name, e.spec.operation];

// The list's columns. The first mark is the worst the row says (Lead), named by its word. An empty cell
// answers nothing and the table draws its dash. Each column says where its cell goes in a phone's card:
// the short values ride in the lines under the name, and the metric and the result have a line each after them.
const COLUMNS: Column<Summary>[] = [
  {
    key: 'state', header: <span className="sr">State</span>, label: 'State', icon: true, hideable: false,
    cell: (e) => <Lead e={e} />,
  },
  { key: 'name', header: 'Experiment', cell: (e) => e.name, after: stateWord },
  {
    key: 'operation', header: 'Operation', phone: 'line', phoneLabel: true, phoneInline: true,
    cell: (e) => <EntityLink kind="operation" name={e.spec.operation} variant="tag" />,
  },
  {
    key: 'phase', header: 'Phase', phone: 'line', phoneLabel: true, phoneInline: true, nowrap: true,
    cell: (e) => (e.phase ? (
      <span className="exl-phase">
        <span>{`Phase ${e.phase.number}`}</span>
        <Weights p={e.phase} />
      </span>
    ) : <span className="muted">Not started</span>),
  },
  { key: 'days', header: 'Running', phone: 'end', align: 'right', nowrap: true, cell: (e) => daysRunning(e, Date.now()) },
  {
    key: 'split', header: 'Split', phone: 'line', phoneLabel: true, phoneInline: true, nowrap: true,
    cell: (e) => (e.split ? <Split e={e} /> : null),
  },
  {
    key: 'metric', header: 'Primary metric', phone: 'line', phoneLabel: true, nowrap: true,
    cell: (e) => <Primary e={e} />,
  },
  {
    key: 'result', header: 'Result', phone: 'line', phoneLabel: true, nowrap: true,
    cell: (e) => (overruled(e) || e.primary?.comparisons?.length ? <Verdict e={e} /> : null),
  },
];

// WORD is the state in words: a phone card's values start with it, since a phone has no tooltip to read the
// status mark with. It is no column of the wide table and not in the columns menu.
const WORD: Column<Summary> = {
  key: 'word', header: 'State', phone: 'line', phoneLabel: true, phoneInline: true, hideable: false,
  cell: (e) => <span className="exl-word">{statusOf(stateOf(e)).word}</span>,
};

// The table's box is the window less the sidebar, and no cell of the eight columns breaks its line: with the demo's
// rows they need 1,125px, which a 1280px window does not have. So the table gives up columns before it would scroll
// sideways in its box, in three steps, and a phone draws its own rows from all eight:
//   - under 1380px (NO_SPLIT) the Split column goes: a split as planned takes no room, and one that is not is said
//     after the verdict (Verdict);
//   - under 1280px (FOLDED) the operation's tag goes after the name, in the name's cell, how long it runs goes on
//     the phase's line, and the weights and a change's interval are on their tooltips (list.css draws no interval
//     in a row with the class exl-fold);
//   - under 1024px (NARROW), in a box of 532px and up, the phase is left to the experiment's page, and no cell holds
//     its line by force: a long metric name or verdict wraps inside its cell.
const STEPS = ['(max-width: 1379px)', '(max-width: 1279px)', '(max-width: 1023px)'] as const;
const by = (key: string) => COLUMNS.find((c) => c.key === key)!;
const RESULT: Column<Summary> = {
  ...by('result'), cell: (e) => (overruled(e) || e.primary?.comparisons?.length || (e.split && e.split !== 'ok') ? <Verdict e={e} split /> : null),
};
const NO_SPLIT: Column<Summary>[] = COLUMNS.filter((c) => c.key !== 'split').map((c) => (c.key === 'result' ? RESULT : c));
const FOLDED: Column<Summary>[] = [
  by('state'),
  { ...by('name'), after: (e) => <>{stateWord(e)}<EntityLink kind="operation" name={e.spec.operation} variant="tag" /></> },
  {
    ...by('phase'),
    cell: (e) => (e.phase ? (
      <span className="exl-phase" title={weights(e.phase)}>
        <span>{[`Phase ${e.phase.number}`, daysRunning(e, Date.now())].filter(Boolean).join(', ')}</span>
        <Weights p={e.phase} brief />
      </span>
    ) : <span className="muted">Not started</span>),
  },
  by('metric'),
  RESULT,
];
const NARROW: Column<Summary>[] = FOLDED.filter((c) => c.key !== 'phase').map((c) => ({ ...c, nowrap: false }));
// The table of each step, the widest first: all eight columns where none of the steps applies.
const TABLES = [COLUMNS, NO_SPLIT, FOLDED, NARROW];

// useMedia says whether the window matches query, and follows it across the breakpoint, as usePhone does.
function useMedia(query: string): boolean {
  const subscribe = useCallback((fn: () => void) => {
    const m = window.matchMedia?.(query);
    m?.addEventListener('change', fn);
    return () => m?.removeEventListener('change', fn);
  }, [query]);
  return useSyncExternalStore(subscribe, () => window.matchMedia?.(query).matches ?? false);
}

export function List({ query }: { query: URLSearchParams }) {
  // One request answers every experiment; the toolbar filters them in the browser.
  const list = useApi<S['ExperimentList']>(PATH);
  const all = useMemo(() => list.data && [...list.data.experiments].sort(newestFirst), [list.data]);
  const fields = useMemo<ListField<Summary>[]>(() => {
    const ops = [...new Set((all ?? []).map((e) => e.spec.operation))].sort();
    return [STATE_FIELD, { key: 'operation', label: 'Operation', values: ops.length ? ops : undefined, negatable: true, get: (e) => e.spec.operation }];
  }, [all]);
  const tools = useListTools({ path: 'experiments', rows: all, fields, text: searched, noun: ['experiment', 'experiments'] });
  const phone = usePhone();
  // How many of the steps the window is under: 0 on a window that holds all eight columns, and on a phone, which
  // draws rows of its own from them.
  const under = [useMedia(STEPS[0]), useMedia(STEPS[1]), useMedia(STEPS[2])].filter(Boolean).length;
  const step = phone ? 0 : under;
  const folded = step >= 2;
  const cols = useColumns('experiments', TABLES[step]);
  const shown = useMemo(() => {
    if (!phone) return cols.columns;
    // The card says the state in words on its own line, so the name has none after it.
    return cols.columns.flatMap((c) => (c.key === 'name' ? [{ ...c, after: undefined }, WORD] : [c]));
  }, [phone, cols.columns]);
  const [density, setDensity] = useDensity('experiments');
  // Creating an experiment takes the change role, as the server asks for the write.
  const creator = can(useSession(), 'change');
  const [creating, setCreating] = useState(false);
  // No experiment at all yet: the page is its empty state, which holds the one filled button, under no toolbar.
  // It says so whatever filter the address holds: nothing is there to match.
  const none = all !== undefined && all.length === 0;

  return (
    <div className="exl">
      <SectionHeader tab="experiments" counts={{ experiments: all?.length }}
        actions={creator && !none ? <Button variant="primary" size="sm" icon="plus" onClick={() => setCreating(true)}>New experiment</Button> : undefined} />
      {!none && (
        <Toolbar label="Experiments" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
          <SearchField {...tools.search} placeholder="Search experiments" help />
          <FilterBuilder {...tools.builder} />
        </Toolbar>
      )}
      <ListBody label="Experiments" density={density} loading={!list.data && !list.error} error={list.error} onRetry={list.reload} {...tools.body}
        filtered={tools.body.filtered && !none}
        empty={{
          icon: 'experiment', title: 'No experiments yet',
          body: `An experiment compares the variants of one operation on live calls.${creator ? '' : ' A person with the change role creates one here.'}`,
          action: creator ? <Button variant="primary" icon="plus" onClick={() => setCreating(true)}>New experiment</Button> : undefined,
        }}>
        <DataTable label="Experiments" rows={tools.rows} columns={shown} rowKey={(e) => e.name}
          rowHref={(e) => href('experiments', e.name)} rowClass={folded ? () => 'exl-fold' : undefined} stickyHeader density={density} />
      </ListBody>
      {creating && (
        // The form starts on the operation the address filters by.
        <ExperimentForm operation={query.get('operation') ?? undefined} onClose={() => setCreating(false)}
          onSaved={(o) => {
            setCreating(false);
            navigate(href('experiments', o.name));
          }} />
      )}
    </div>
  );
}
