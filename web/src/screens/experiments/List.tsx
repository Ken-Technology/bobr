// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The experiment list: every experiment of the project, newest started first and drafts last, with
// its current phase and the summary of its newest stored report. Filters by state and operation sit
// in the hash query and go to the API as the same queries. New experiment, for the change role, opens
// the experiment form (ExperimentForm.tsx) over the list, on the operation the list is filtered by; a
// created draft opens its page.
import { Fragment, useEffect, useState } from 'react';
import type { components } from '../../api/schema';
import { delta, sig4 } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { FilterBar } from '../../ui/FilterBar';
import { type Facet, filterHref, type Filters, filtersFrom } from '../../ui/filter';
import { Button, Card, EmptyState, ErrorState, Pill } from '../../ui/kit';
import { ExperimentForm } from './ExperimentForm';
import './list.css';

type S = components['schemas'];
type Summary = S['ExperimentSummary'];
type Comparison = S['Comparison'];
type Tone = 'outline' | 'amber' | 'green' | 'neutral' | 'red';

const PATH = '/admin/v1/experiments';
const STATES: S['ExperimentState'][] = ['draft', 'running', 'stopped', 'concluded'];
const DAY = 86400e3;
// FILTER_KEYS are the hash query keys the list reads; the bar's facets add their values.
const FILTER_KEYS: Facet[] = [{ key: 'state', label: 'state' }, { key: 'operation', label: 'operation' }];

// A state's tone: green while it runs, amber once stopped, neutral for a draft, outline once concluded, as a finished
// experiment asks nothing of anyone. Violet is only for selection, focus and the active tab.
const STATE_TONE: Record<string, Tone> = { running: 'green', draft: 'neutral', stopped: 'amber', concluded: 'outline' };
const SPLIT: Record<string, { tone: Tone; word: string; title: string }> = {
  ok: { tone: 'green', word: 'ok', title: 'Units per arm match the weights' },
  too_few: { tone: 'neutral', word: 'too few', title: 'Too few units to check the split yet' },
  mismatch: { tone: 'red', word: 'split mismatch', title: 'Units per arm do not match the weights' },
  leak: { tone: 'red', word: 'split leak', title: 'Some units reached more than one arm' },
};
const VERDICT_TONE: Record<string, Tone> = {
  better: 'green', worse: 'red', equivalent: 'neutral', undecided: 'neutral', untrustworthy: 'red', guardrail: 'red',
};
const VERDICT_TITLE: Record<string, string> = {
  untrustworthy: 'The split check failed, so no result is trusted',
  guardrail: 'An arm broke a guardrail',
};

// Chip is a word on a pill. The kit has no red pill, so red is the kit's outline pill under exl-red.
function Chip({ tone, title, children }: { tone: Tone; title?: string; children: string }) {
  return tone === 'red' ? <Pill className="exl-red" title={title}>{children}</Pill> : <Pill tone={tone} title={title}>{children}</Pill>;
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

// change is a comparison as the report gives it: the relative change and interval, else the
// absolute ones, else the change with no interval.
function change(c: Comparison): { value: string; interval: string } {
  if (c.relative !== undefined && c.relative_low !== undefined && c.relative_high !== undefined) {
    return { value: delta(c.relative), interval: `[${delta(c.relative_low)}, ${delta(c.relative_high)}]` };
  }
  if (c.change !== undefined && c.low !== undefined && c.high !== undefined) {
    return { value: sig4(c.change, true), interval: `[${sig4(c.low, true)}, ${sig4(c.high, true)}]` };
  }
  const value = c.relative !== undefined ? delta(c.relative) : c.change !== undefined ? sig4(c.change, true) : '';
  return { value, interval: 'no interval' };
}

// Primary is the primary metric's change for each treatment arm. An untrustworthy or guardrail
// verdict of the experiment replaces each arm's own verdict.
function Primary({ e }: { e: Summary }) {
  const status = e.verdict?.status;
  const over = status === 'untrustworthy' || status === 'guardrail' ? status : undefined;
  const comparisons = e.primary?.comparisons ?? [];
  return (
    <>
      <span className="mono exl-metric-name">{e.primary?.metric ?? e.spec.primary.metric}</span>
      <span className="exl-cmp">
        <span className="exl-lines">
          {comparisons.length === 0 && <span className="faint">No comparison yet</span>}
          {comparisons.map((c) => {
            const { value, interval } = change(c);
            return (
              <span key={c.variant} className="exl-line">
                {comparisons.length > 1 && <span className="mono exl-arm">{c.variant}</span>}
                <span className="exl-chg">{value}</span>
                <span className="exl-ci">{interval}</span>
                {!over && <Chip tone={VERDICT_TONE[c.verdict] ?? 'neutral'}>{c.verdict}</Chip>}
              </span>
            );
          })}
        </span>
        {over && <Chip tone={VERDICT_TONE[over]} title={VERDICT_TITLE[over]}>{over}</Chip>}
      </span>
      {e.phase && e.report_phase !== undefined && e.report_phase !== e.phase.number && (
        <span className="exl-sub">{`Report of phase ${e.report_phase}`}</span>
      )}
    </>
  );
}

function Row({ e, now }: { e: Summary; now: number }) {
  const state = stateOf(e);
  const reported = e.computed_at !== undefined || e.split !== undefined || e.verdict !== undefined;
  const split = e.split ? (SPLIT[e.split] ?? { tone: 'neutral' as const, word: e.split, title: '' }) : undefined;
  return (
    <div className="exl-tr">
      <span className="exl-name">
        <a className="ent mono exl-link" href={href('experiments', e.name)}>{e.name}</a>
        <span className="mono exl-sub">{e.spec.operation}</span>
      </span>
      <span className="exl-state">
        <Chip tone={STATE_TONE[state] ?? 'neutral'}>{state}</Chip>
      </span>
      <span className="exl-phase">
        {e.phase ? (
          <>
            <span>{`Phase ${e.phase.number}`}</span>
            {/* Each arm and its weight stay on one line; a long list wraps between arms. */}
            <span className="mono exl-sub exl-w">
              {e.phase.arms.map((a, i) => (
                <Fragment key={a}>
                  {i > 0 && ' / '}
                  <span className="exl-nw">{`${a} ${e.phase!.weights[a] ?? 0}`}</span>
                </Fragment>
              ))}
            </span>
          </>
        ) : (
          <span className="faint">Not started</span>
        )}
      </span>
      <span className="exl-days">{daysRunning(e, now)}</span>
      <span className="exl-split">
        <span className="exl-lab">Split</span>
        {!reported ? <span className="faint">No report yet</span> : split && <Chip tone={split.tone} title={split.title}>{split.word}</Chip>}
      </span>
      <span className="exl-metric">{reported ? <Primary e={e} /> : <span className="faint">No report yet</span>}</span>
    </div>
  );
}

// useOperations is the operations of every experiment, read once from the unfiltered list: the
// list's own answer when no filter is set, else one more request without filters.
function useOperations(filtered: boolean, own: S['ExperimentList'] | undefined): string[] | undefined {
  const [ops, setOps] = useState<string[]>();
  const all = useApi<S['ExperimentList']>(filtered && !ops ? PATH : null);
  const source = filtered ? all.data : own;
  useEffect(() => {
    if (!ops && source) setOps([...new Set(source.experiments.map((e) => e.spec.operation))].sort());
  }, [ops, source]);
  return ops;
}

export function List({ query }: { query: URLSearchParams }) {
  const filters = filtersFrom(query, FILTER_KEYS);
  const filtered = Object.keys(filters).length > 0;
  // A state that is not one of STATES matches no experiment. It is not sent: the API refuses it, and asking
  // again would never help.
  const unknownState = filters.state !== undefined && !(STATES as string[]).includes(filters.state);
  const list = useApi<S['ExperimentList']>(unknownState ? null : PATH, filters);
  const ops = useOperations(filtered, list.data);
  const facets: Facet[] = [
    { key: 'state', label: 'state', values: STATES },
    { key: 'operation', label: 'operation', values: ops },
  ];
  const rows = [...(list.data?.experiments ?? [])].sort(newestFirst);
  const now = Date.now();
  // New experiment is for the change role and up; the form opens over the list, and a created draft opens its page.
  const creator = can(useSession(), 'change');
  const [creating, setCreating] = useState(false);

  // Free text is an operation's name, as on the calls screen.
  const onFilter = (typed: Filters, free: string) => {
    const text = free.trim();
    navigate(filterHref('experiments', text && !typed.operation ? { ...typed, operation: text } : typed));
  };

  const noMatch = <EmptyState title="No experiments match these filters." action={<a className="link" href={href('experiments')}>Clear the filters</a>} />;
  let body;
  if (unknownState) {
    body = noMatch;
  } else if (list.error) {
    body = <ErrorState error={list.error} onRetry={list.reload} />;
  } else if (!list.data) {
    body = null;
  } else if (!rows.length && !filtered) {
    body = (
      <EmptyState title="No experiments yet">
        {creator
          ? 'An experiment compares the variants of one operation on live calls. Create one with New experiment.'
          : 'An experiment compares the variants of one operation on live calls. Someone with the change role creates one here.'}
      </EmptyState>
    );
  } else if (!rows.length) {
    body = noMatch;
  } else {
    body = (
      <Card className="exl-list">
        <div className="exl-tr th">
          <span>Experiment</span><span>State</span><span>Phase</span><span>Running</span><span>Split</span><span>Primary metric</span>
        </div>
        {rows.map((e) => <Row key={e.name} e={e} now={now} />)}
      </Card>
    );
  }

  const empty = list.data && !rows.length && !filtered;
  return (
    <div className="exl">
      <SectionHeader tab="experiments"
        actions={creator ? <Button variant="primary" icon="plus" onClick={() => setCreating(true)}>New experiment</Button> : undefined} />
      <div className="scroll">
        <div className="content exl-stack">
          {!empty && <FilterBar facets={facets} value={filters} placeholder="Filter experiments" onChange={onFilter} />}
          {body}
        </div>
      </div>
      {creating && (
        <ExperimentForm operation={filters.operation} onClose={() => setCreating(false)}
          onSaved={(o) => {
            setCreating(false);
            navigate(href('experiments', o.name));
          }} />
      )}
    </div>
  );
}
