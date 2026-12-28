// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's cases as the kit's table (ui/DataTable.tsx): each case's question and expected answer on two lines, and
// a column per candidate with the first line of its answer, its mark and score and the checks it did not pass. On
// a phone a row is two lines and each value has its column's name before it, so each side's answer is under its
// candidate. A filter keeps the cases that changed, failed or errored; the table reads 50 cases at a time. Pass
// and fail read the score the result read: while a judge does not count, the code checks alone, which the heading
// says. A row opens in place to the whole case (CaseDetail), on a click and on Enter or Space; ?case=<id> is the
// open row, and a case the list does not hold opens pinned above the table. With the role change, on a suite of
// calls, a row's checkbox ticks the case for the bulk actions in RunCasesBulk.tsx; the header's ticks every row
// shown, and a new filter clears the ticks. The bar of the ticked cases is docked at the foot of the card. The
// table's header stays in view while its cases scroll (stickyHeader), for a run of up to two candidates.
import { type CSSProperties, type ReactElement, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api } from '../../api/client';
import { count } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { can, useSession } from '../../session/session';
import { replaceHash } from '../../shell/route';
import { useBulk } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import { Button, Card, CardHeader, EmptyState, ErrorState, Pill, Segmented } from '../../ui/kit';
import { AnswerMark, CaseDetail } from './CaseDetail';
import { type CaseAnswer, candidatesOf, type EvalRunDetail, type GateDecision, type PairedDiff, type RunCaseCounts, type RunCasePage, type RunCaseRow } from './evals';
import { runCaseActions } from './RunCasesBulk';
import { runHref } from './RunState';
import { useWhileRunning } from './useWhileRunning';
import './run-cases.css';

const PAGE = 50;
// MAX_PAGE is the most cases the route answers at once: a refresh reads again up to this many of the cases that show.
const MAX_PAGE = 200;

// STICKY_SIDES is the most candidates whose columns fit the card at any width: the header then sticks.
const STICKY_SIDES = 2;

type Show = 'all' | 'changed' | 'failed' | 'errors';

// none is the title of the card's empty state and why its sentence: a run that has scored no case yet under All,
// and under the others a filter no case is in, which offers the way back to all of them.
const SHOWS: { value: Show; label: string; none: string; why: string }[] = [
  { value: 'all', label: 'All', none: 'No results yet', why: 'Each case shows here with its result once the run has scored it.' },
  { value: 'changed', label: 'Changed', none: 'No case changed against the baseline', why: 'A case whose pass or fail differs from the baseline shows here.' },
  { value: 'failed', label: 'Failed', none: 'No case failed', why: 'A case a candidate failed shows here.' },
  { value: 'errors', label: 'Errors', none: 'No case had an error', why: 'A case with a generation or a grader error shows here.' },
];

interface Pages { counts?: RunCaseCounts; measure?: RunCasePage['measure']; cases: RunCaseRow[]; next?: string; loading: boolean; error?: unknown }

// useCasePages reads a run's cases for one filter, a page at a time; more() adds the next page. A new filter
// reads the first page again; an answer to an older read is dropped; the counts stay while it reads.
function useCasePages(runId: string, show: Show) {
  const [state, setState] = useState<Pages>({ cases: [], loading: true });
  const seq = useRef(0);
  const load = useCallback(async (cursor: string | undefined, before: RunCaseRow[]) => {
    const mine = ++seq.current;
    setState((s) => ({ ...s, cases: before, next: cursor ? s.next : undefined, loading: true, error: undefined }));
    try {
      const page = await api.get<RunCasePage>(`/admin/v1/eval/runs/${encodeURIComponent(runId)}/cases`, { show, limit: PAGE, cursor });
      if (mine !== seq.current) return;
      setState({ counts: page.counts, measure: page.measure, cases: [...before, ...page.cases], next: page.next_cursor || undefined, loading: false });
    } catch (error) {
      if (mine === seq.current) setState((s) => ({ ...s, loading: false, error }));
    }
  }, [runId, show]);
  useEffect(() => {
    void load(undefined, []);
    return () => {
      seq.current++;
    };
  }, [load]);
  return {
    ...state,
    more: () => {
      if (state.next) void load(state.next, state.cases);
    },
    retry: () => void load(undefined, []),
    // refresh reads again as many cases as show (PAGE at least, MAX_PAGE at most) and keeps what shows until it
    // answers: a running run's new results. The rows after the last case it read stay, with the cursor after them,
    // so the pages a person loaded stay loaded. One that fails keeps what shows, and ends a Load more it replaced,
    // so its button is ready again.
    refresh: () => {
      const mine = ++seq.current;
      const limit = Math.min(MAX_PAGE, Math.max(PAGE, state.cases.length));
      void api.get<RunCasePage>(`/admin/v1/eval/runs/${encodeURIComponent(runId)}/cases`, { show, limit }).then((page) => {
        if (mine !== seq.current) return;
        const last = page.cases.at(-1)?.case;
        setState((s) => {
          // Cases come in case id order, so the rows past the last one read are the pages read before it.
          const rest = page.next_cursor && last !== undefined ? s.cases.filter((c) => c.case > last) : [];
          return {
            counts: page.counts, measure: page.measure, cases: [...page.cases, ...rest],
            next: rest.length > 0 ? s.next : page.next_cursor || undefined, loading: false,
          };
        });
      }, () => {
        if (mine === seq.current) setState((s) => ({ ...s, loading: false }));
      });
    },
  };
}

// Answer is one candidate's answer to a case: its first line, then its mark (AnswerMark, which the opened case
// draws again at the head of the side's column) and the checks it did not pass.
function Answer({ a }: { a: CaseAnswer }) {
  return (
    <>
      <span className={a.first_line ? 'cs-1' : 'cs-1 muted'}>{a.first_line || (a.status === 'error' ? 'No answer' : 'Answer not stored')}</span>
      <span className="cs-sc">
        <AnswerMark a={a} />
        {a.failed?.length ? (
          <span className="cs-fl">did not pass <span className="mono">{a.failed.join(', ')}</span></span>
        ) : null}
        {a.grader_errors?.length ? (
          <span className="cs-fl">could not grade <span className="mono">{a.grader_errors.join(', ')}</span></span>
        ) : null}
      </span>
    </>
  );
}

const caseKey = (r: RunCaseRow) => r.case;

// caseColumns are the table's columns: the case, its question and expected answer, then a column per candidate,
// headed by the candidate, a name in the text face (the case's id is the raw id of the row, in the code font). A cell with nothing to show is the table's dash.
function caseColumns(cands: string[]): Column<RunCaseRow>[] {
  return [
    {
      key: 'case', header: 'Case', mono: true, width: '150px', cell: caseKey,
      after: (r) => (r.changed || r.split === 'holdout') && (
        <>
          {r.changed && <Pill tone="neutral">Changed</Pill>}
          {r.split === 'holdout' && <Pill>Held out</Pill>}
        </>
      ),
    },
    { key: 'input', header: 'Input', cell: (r) => (r.input ? <span className="cs-2">{r.input}</span> : null) },
    { key: 'expected', header: 'Expected', width: '17%', cell: (r) => (r.expected ? <span className="cs-2">{r.expected}</span> : null) },
    ...cands.map((c): Column<RunCaseRow> => ({
      key: `answer:${c}`, header: <span className="cs-cand">{c}</span>, label: c,
      cell: (r) => {
        const a = r.answers.find((x) => x.candidate === c);
        return a ? <Answer a={a} /> : null;
      },
    })),
  ];
}

export function RunCases({ run, gate, openCase }: { run: EvalRunDetail; diffs: PairedDiff[]; gate?: GateDecision; openCase?: string }): ReactElement {
  const [show, setShow] = useState<Show>('all');
  const pages = useCasePages(run.id, show);
  useWhileRunning(run, pages.refresh);
  const cands = candidatesOf(run);
  const candKey = cands.join('\u0000');
  const columns = useMemo(() => caseColumns(candKey ? candKey.split('\u0000') : []), [candKey]);
  // openEl is what the open row draws under itself; pinEl the case pinned above the table.
  const openEl = useRef<HTMLDivElement>(null);
  const pinEl = useRef<HTMLDivElement>(null);
  // shown is the case last scrolled to, or opened or closed here: an address that names another case (on load,
  // or from a flip's link) scrolls to it once, and a person's own open or close scrolls nowhere.
  const shown = useRef<string | undefined>(undefined);
  const { counts, cases, measure } = pages;
  const session = useSession();
  // pick: the role change ticks cases for the bulk actions, on a run whose suite scores calls.
  const pick = can(session, 'change') && (run.specs.suite?.subject ?? 'call') === 'call';
  const sel = useSelection(`${run.id}:${show}`, cases.map((c) => c.case));
  // The ticked case ids in the table's order.
  const ticked = cases.filter((c) => sel.selected.has(c.case)).map((c) => c.case);
  const bulk = useBulk({ noun: 'cases', actions: runCaseActions(run), picked: ticked, onClear: sel.clear, dock: 'foot' });
  const onPage = !!openCase && cases.some((c) => c.case === openCase);
  // A case the loaded rows do not hold opens above the table once an answer is in and no new filter is being read.
  const pinned = !!openCase && !onPage && (counts !== undefined || pages.error !== undefined) && !(pages.loading && cases.length === 0);

  useEffect(() => {
    if (!openCase || shown.current === openCase) return;
    // The open case is drawn in a row of its own, right under its row.
    const el = onPage ? openEl.current?.closest('tr')?.previousElementSibling : pinned ? pinEl.current : undefined;
    if (!el) return;
    shown.current = openCase;
    el.scrollIntoView?.({ block: 'start' });
  }, [openCase, onPage, pinned]);

  const open = (id?: string) => {
    shown.current = id;
    replaceHash(runHref(run.id, id));
  };
  const toggle = (id: string) => open(id === openCase ? undefined : id);

  const total = counts ? counts[show] : 0;
  const left = total - cases.length;
  const hidden = counts?.hidden ?? 0;
  // The table's footer, while more cases can be read: how many are here of how many, and the next 50.
  const foot = cases.length > 0 && pages.next && left > 0 ? (
    <div className="cs-foot">
      <span role="status">{`${count(cases.length)} of ${count(total)} cases`}</span>
      <Button size="sm" held={pages.loading} onClick={pages.more}>Load more</Button>
    </div>
  ) : undefined;

  let list: ReactElement | null = null;
  if (pages.error !== undefined && !cases.length) {
    list = <ErrorState error={pages.error} onRetry={pages.retry} />;
  } else if (counts && !pages.loading && !cases.length) {
    const said = SHOWS.find((s) => s.value === show)!;
    list = (
      <EmptyState className="sm" icon="rows" title={said.none} action={show !== 'all' && <Button size="sm" onClick={() => setShow('all')}>Show all cases</Button>}>
        {said.why}
      </EmptyState>
    );
  } else if (cases.length) {
    list = (
      <DataTable label="Cases" rows={cases} columns={columns} rowKey={caseKey}
        selected={pick ? sel.selected : undefined} onSelect={pick ? sel.onSelect : undefined}
        onRowClick={(r) => toggle(r.case)} activeKey={onPage ? openCase : undefined}
        subRows={(r) => (r.case === openCase
          ? <div ref={openEl} className="cs-open"><CaseDetail run={run} caseId={r.case} gate={gate} answers={r.answers} measure={measure} /></div>
          : undefined)}
        // The header stays in view while the cases scroll under it, when the table fits its card: with more
        // candidates than fit it scrolls sideways in its own box, where a header cannot stick to the page's.
        stickyHeader={cands.length <= STICKY_SIDES}
        footer={foot} />
    );
  }

  return (
    <>
      <Card className="cs-card" style={{ '--cs-n': cands.length } as CSSProperties}>
        {/* The card's header: its title, what pass and fail read when that is the code checks, and the filter. */}
        <CardHeader title="Cases" className="cs-head" beside={measure === 'code_score' && <span className="cs-measure muted">Pass and fail on the code checks</span>}>
          {counts && counts.all > 0 && (
            <Segmented<Show>
              label="Show cases"
              value={show}
              onChange={setShow}
              options={SHOWS.map((s) => ({ value: s.value, label: <>{s.label} <span className="ev-n">{count(counts[s.value])}</span></> }))}
            />
          )}
        </CardHeader>
        {pick && bulk.banner}
        {hidden > 0 && (
          <p className="ev-hold muted">
            {`${count(hidden)} held-out ${hidden === 1 ? 'case is' : 'cases are'} left out: their ids and detail are for people signed in and admin keys.`}
          </p>
        )}
        {pinned && openCase && (
          <div ref={pinEl} className="cs-pin">
            <div className="cs-pinh">
              <b>Case <span className="mono">{openCase}</span></b>
              <span className="muted">Not in the list below</span>
              <Button variant="ghost" size="sm" onClick={() => open()}>Close</Button>
            </div>
            <CaseDetail key={openCase} run={run} caseId={openCase} gate={gate} measure={measure} />
          </div>
        )}
        {list}
        {pages.error !== undefined && cases.length > 0 && <ErrorState error={pages.error} onRetry={pages.more} />}
        {/* The bar of the ticked cases is the last thing in the card: it sticks to the foot of the page's scroll box
            while the cases scroll under it, and rests under the last row at the card's end. */}
        {pick && bulk.bar}
      </Card>
      {bulk.drawer}
    </>
  );
}
