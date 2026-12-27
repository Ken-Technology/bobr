// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The experiment list, built as every list of the app is: the section header, one toolbar (the search, the filters,
// the columns and the row height), then the table in the box it scrolls in. Every experiment of the project is a
// row, newest started first and drafts last, with its state as the status mark, its current phase and the summary
// of its newest stored report: the split check, the primary metric's change and the verdict, a column each. A cell
// holds one line per fact, two at most, so the rows share a height. The list asks once, for every experiment, and filters in the browser (useListTools):
// the state and the operation sit in the address under their keys, the plain words of the search under q. New
// experiment, for the change role, opens the experiment form (ExperimentForm.tsx) over the list, on the operation
// the address names; a created draft opens its page.
import { useMemo, useState } from 'react';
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
import { ExperimentForm } from './ExperimentForm';
import { sig4Change } from './units';
import './list.css';

type S = components['schemas'];
type Summary = S['ExperimentSummary'];
type Comparison = S['Comparison'];
const PATH = '/admin/v1/experiments';
const STATES: S['ExperimentState'][] = ['draft', 'running', 'stopped', 'concluded'];
const DAY = 86400e3;

// What the split check and a verdict mean, on their marks' tooltips. Their words and tones are not here, nor the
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

// change is a comparison as the report gives it: the relative change and interval, else the
// absolute ones, else the change with no interval.
function change(c: Comparison): { value: string; interval: string } {
  if (c.relative !== undefined && c.relative_low !== undefined && c.relative_high !== undefined) {
    return { value: delta(c.relative), interval: `[${delta(c.relative_low)}, ${delta(c.relative_high)}]` };
  }
  if (c.change !== undefined && c.low !== undefined && c.high !== undefined) {
    return { value: sig4Change(c.change), interval: `[${sig4Change(c.low)}, ${sig4Change(c.high)}]` };
  }
  const value = c.relative !== undefined ? delta(c.relative) : c.change !== undefined ? sig4Change(c.change) : '';
  return { value, interval: 'no interval' };
}

// overruled is the experiment's verdict that replaces each arm's own: an untrustworthy split or a broken guardrail.
function overruled(e: Summary): string | undefined {
  const status = e.verdict?.status;
  return status === 'untrustworthy' || status === 'guardrail' ? status : undefined;
}

// Primary is the primary metric's name over its change, one line per treatment arm. An experiment with no report
// yet names the metric it will be read by all the same.
function Primary({ e }: { e: Summary }) {
  const comparisons = e.primary?.comparisons ?? [];
  const old = e.phase && e.report_phase !== undefined && e.report_phase !== e.phase.number;
  return (
    <span className="exl-metric">
      <span>
        <span className="mono exl-metric-name">{e.primary?.metric ?? e.spec.primary.metric}</span>
        {old && <span className="exl-sub">{` Report of phase ${e.report_phase}`}</span>}
      </span>
      {!reported(e) && <span className="muted">No report yet</span>}
      {reported(e) && comparisons.length === 0 && <span className="muted">No comparison yet</span>}
      {reported(e) && comparisons.map((c) => {
        const { value, interval } = change(c);
        return (
          <span key={c.variant} className="exl-line">
            {comparisons.length > 1 && <span className="exl-arm">{c.variant}</span>}
            <span className="exl-chg">{value}</span>
            <span className="exl-ci">{interval}</span>
          </span>
        );
      })}
    </span>
  );
}

// Verdict is what the report concludes: a mark and its word per treatment arm, on the line of the arm's change, or
// the one verdict that overrules them.
function Verdict({ e }: { e: Summary }) {
  const over = overruled(e);
  if (over) return <StatusMark value={over} word title={VERDICT_TITLE[over]} />;
  const comparisons = e.primary?.comparisons ?? [];
  const many = comparisons.length > 1;
  return (
    <span className={many ? 'exl-res many' : 'exl-res'}>
      {comparisons.map((c) => (
        <span key={c.variant} className="exl-line">
          {many && <span className="exl-arm">{c.variant}</span>}
          <StatusMark value={c.verdict} of="comparison" word />
        </span>
      ))}
    </span>
  );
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

// The list's columns. The state is the status mark first in the row, its word the mark's name. An empty cell
// answers nothing and the table draws its dash. Each column says where its cell goes in a phone's two lines.
const COLUMNS: Column<Summary>[] = [
  {
    key: 'state', header: <span className="sr">State</span>, label: 'State', icon: true, hideable: false,
    cell: (e) => <StatusMark value={stateOf(e)} />,
  },
  { key: 'name', header: 'Experiment', cell: (e) => e.name },
  {
    key: 'operation', header: 'Operation', phone: 'line', phoneLabel: false,
    cell: (e) => <EntityLink kind="operation" name={e.spec.operation} variant="tag" />,
  },
  {
    key: 'phase', header: 'Phase', phone: 'line', phoneLabel: false, nowrap: true,
    cell: (e) => (e.phase ? (
      <span className="exl-phase">
        <span>{`Phase ${e.phase.number}`}</span>
        {/* The arms and their weights, in the text face, on one line, a long one cut with the whole of it on the tooltip. A phone row
            has no room for them beside the phase: they are on the experiment's page. */}
        <span className="exl-sub exl-w hide-phone" title={weights(e.phase)}>{weights(e.phase)}</span>
      </span>
    ) : <span className="muted">Not started</span>),
  },
  { key: 'days', header: 'Running', phone: 'end', align: 'right', nowrap: true, cell: (e) => daysRunning(e, Date.now()) },
  {
    key: 'split', header: 'Split', phone: 'line', phoneLabel: false, nowrap: true,
    cell: (e) => (e.split ? <StatusMark value={e.split} of="split" word title={SPLIT_TITLE[e.split]} /> : null),
  },
  {
    key: 'metric', header: 'Primary metric', phone: 'line', phoneLabel: false, nowrap: true,
    cell: (e) => <Primary e={e} />,
  },
  {
    key: 'result', header: 'Result', phone: 'line', phoneLabel: false, nowrap: true,
    cell: (e) => (overruled(e) || e.primary?.comparisons?.length ? <Verdict e={e} /> : null),
  },
];

// WORD is the state in words: a phone row's second line starts with it, since a phone has no tooltip to read the
// status mark with. It is no column of the wide table and not in the columns menu.
const WORD: Column<Summary> = {
  key: 'word', header: 'State in words', phone: 'line', phoneLabel: false, hideable: false,
  cell: (e) => <span className="exl-word">{statusOf(stateOf(e)).word}</span>,
};

export function List({ query }: { query: URLSearchParams }) {
  // One request answers every experiment; the toolbar filters them in the browser.
  const list = useApi<S['ExperimentList']>(PATH);
  const all = useMemo(() => list.data && [...list.data.experiments].sort(newestFirst), [list.data]);
  const fields = useMemo<ListField<Summary>[]>(() => {
    const ops = [...new Set((all ?? []).map((e) => e.spec.operation))].sort();
    return [STATE_FIELD, { key: 'operation', label: 'Operation', values: ops.length ? ops : undefined, negatable: true, get: (e) => e.spec.operation }];
  }, [all]);
  const tools = useListTools({ path: 'experiments', rows: all, fields, text: searched, noun: ['experiment', 'experiments'] });
  const cols = useColumns('experiments', COLUMNS);
  const phone = usePhone();
  const shown = useMemo(() => {
    if (!phone) return cols.columns;
    const at = cols.columns.findIndex((c) => c.key === 'name') + 1;
    return [...cols.columns.slice(0, at), WORD, ...cols.columns.slice(at)];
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
          icon: 'flask', title: 'No experiments yet',
          body: `An experiment compares the variants of one operation on live calls.${creator ? '' : ' A person with the change role creates one here.'}`,
          action: creator ? <Button variant="primary" icon="plus" onClick={() => setCreating(true)}>New experiment</Button> : undefined,
        }}>
        <DataTable label="Experiments" rows={tools.rows} columns={shown} rowKey={(e) => e.name}
          rowHref={(e) => href('experiments', e.name)} stickyHeader density={density} />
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
