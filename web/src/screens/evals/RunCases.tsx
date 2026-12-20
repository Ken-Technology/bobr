// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's cases as a table: each case's question and expected answer on one line, and for each candidate the
// first line of its answer, its score and the checks it did not pass. A filter keeps the cases that changed,
// failed or errored; the table reads 50 cases at a time. Pass and fail read the score the result read: while a
// judge does not count, the code checks alone, which the heading says. A row opens in place to the whole case
// (CaseDetail); ?case=<id> is the open row, and a case the list does not hold opens pinned above the table.
// With the role change, on a suite of calls, a checkbox in each row's first cell ticks the case for the bulk
// actions in RunCasesBulk.tsx; the header's ticks every row loaded, and a new filter clears the ticks.
import { type CSSProperties, Fragment, type ReactElement, useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../../api/client';
import { count, NONE } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { can, useSession } from '../../session/session';
import { replaceHash } from '../../shell/route';
import { useBulk } from '../../ui/BulkBar';
import { Button, Card, ErrorState, Icon, Pill, Segmented, Status } from '../../ui/kit';
import { CaseDetail } from './CaseDetail';
import { type CaseAnswer, candidatesOf, type EvalRunDetail, fmtScore, type GateDecision, type PairedDiff, type RunCaseCounts, type RunCasePage, type RunCaseRow } from './evals';
import { runCaseActions } from './RunCasesBulk';
import { runHref } from './RunState';
import { useWhileRunning } from './useWhileRunning';
import './run-cases.css';

const PAGE = 50;
// MAX_PAGE is the most cases the route answers at once: a refresh reads again up to this many of the cases that show.
const MAX_PAGE = 200;

type Show = 'all' | 'changed' | 'failed' | 'errors';

const SHOWS: { value: Show; label: string; none: string }[] = [
  { value: 'all', label: 'All', none: 'No results yet.' },
  { value: 'changed', label: 'Changed', none: 'No case changed against the baseline.' },
  { value: 'failed', label: 'Failed', none: 'No case failed.' },
  { value: 'errors', label: 'Errors', none: 'No case had an error.' },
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
    // so the pages a person loaded stay loaded. One that fails keeps what shows, and ends a Show more it replaced,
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

// Mark is an answer's dot and words: its error, its score, or that nothing scored it.
function Mark({ a }: { a: CaseAnswer }) {
  if (a.status === 'error') return <Status tone="fail">{a.error ? `error: ${a.error}` : 'error'}</Status>;
  if (a.score === null || a.score === undefined) return <Status tone="warn">no score</Status>;
  return <Status tone={a.passed ? 'ok' : 'fail'}><b>{fmtScore(a.score)}</b></Status>;
}

function AnswerCell({ candidate, a }: { candidate: string; a?: CaseAnswer }) {
  return (
    <td>
      <span className="dtbl-lbl mono">{candidate}</span>
      {a ? (
        <span className="dtbl-v">
          <span className={a.first_line ? 'cs-1' : 'cs-1 muted'}>{a.first_line || (a.status === 'error' ? 'No answer' : 'Answer not stored')}</span>
          <span className="cs-sc">
            <Mark a={a} />
            {a.failed?.length ? (
              <span className="cs-fl">did not pass <span className="mono">{a.failed.join(', ')}</span></span>
            ) : null}
            {a.grader_errors?.length ? (
              <span className="cs-fl">could not grade <span className="mono">{a.grader_errors.join(', ')}</span></span>
            ) : null}
          </span>
        </span>
      ) : <span className="dtbl-v faint">{NONE}</span>}
    </td>
  );
}

export function RunCases({ run, gate, openCase }: { run: EvalRunDetail; diffs: PairedDiff[]; gate?: GateDecision; openCase?: string }): ReactElement {
  const [show, setShow] = useState<Show>('all');
  const pages = useCasePages(run.id, show);
  useWhileRunning(run, pages.refresh);
  const cands = candidatesOf(run);
  const rowEls = useRef(new Map<string, HTMLElement>());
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
  const bulk = useBulk({ noun: 'cases', actions: runCaseActions(run), picked: ticked, onClear: sel.clear });
  const allShown = cases.length > 0 && ticked.length === cases.length;
  const someShown = !allShown && ticked.length > 0;
  const allBox = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (allBox.current) allBox.current.indeterminate = someShown;
  });
  const tickOne = (id: string) => {
    const next = new Set(sel.selected);
    if (!next.delete(id)) next.add(id);
    sel.onSelect(next);
  };
  const tickAll = () => sel.onSelect(allShown ? new Set() : new Set(cases.map((c) => c.case)));
  const onPage = !!openCase && cases.some((c) => c.case === openCase);
  // A case the loaded rows do not hold opens above the table once an answer is in and no new filter is being read.
  const pinned = !!openCase && !onPage && (counts !== undefined || pages.error !== undefined) && !(pages.loading && cases.length === 0);

  useEffect(() => {
    if (!openCase || shown.current === openCase) return;
    const el = onPage ? rowEls.current.get(openCase) : pinned ? pinEl.current : undefined;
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
  const cols = 4 + cands.length;

  let list: ReactElement | null = null;
  if (pages.error !== undefined && !cases.length) {
    list = <ErrorState error={pages.error} onRetry={pages.retry} />;
  } else if (counts && !pages.loading && !cases.length) {
    list = <p className="cs-none muted">{SHOWS.find((s) => s.value === show)!.none}</p>;
  } else if (cases.length) {
    list = (
      <div className="dtbl-wrap x">
        <table className={pick ? 'dtbl click nohd cs-table pick' : 'dtbl click nohd cs-table'} aria-label="Cases" style={{ '--cs-n': cands.length } as CSSProperties}>
          <colgroup>
            <col className="cs-c-tw" />
            <col className="cs-c-id" />
            <col />
            <col className="cs-c-exp" />
            {cands.map((c) => <col key={c} className="cs-c-ans" />)}
          </colgroup>
          <thead>
            <tr>
              <td className="cs-twc">
                {pick && <input ref={allBox} type="checkbox" className="cs-ck" aria-label="Select every case shown" checked={allShown} onChange={tickAll} />}
              </td>
              <th scope="col">Case</th>
              <th scope="col">Input</th>
              <th scope="col">Expected</th>
              {cands.map((c) => <th key={c} scope="col" className="mono">{c}</th>)}
            </tr>
          </thead>
          <tbody>
            {cases.map((r) => {
              const isOpen = r.case === openCase;
              return (
                <Fragment key={r.case}>
                  <tr
                    ref={(el) => {
                      if (el) rowEls.current.set(r.case, el);
                      else rowEls.current.delete(r.case);
                    }}
                    className={['dtbl-row', isOpen && 'on', pick && sel.selected.has(r.case) && 'sel'].filter(Boolean).join(' ')}
                    onClick={(e) => {
                      // A link, a button or a checkbox does its own thing, and a click that ends a text selection selects.
                      if ((e.target as Element).closest('a, button, input')) return;
                      if (window.getSelection()?.toString()) return;
                      toggle(r.case);
                    }}
                  >
                    <td className="cs-twc">
                      <span className="cs-tws">
                        {pick && (
                          <input type="checkbox" className="cs-ck" aria-label={`Select case ${r.case}`} checked={sel.selected.has(r.case)}
                            onChange={() => tickOne(r.case)} />
                        )}
                        <button type="button" className="cs-tw" aria-label={`Show case ${r.case}`} aria-expanded={isOpen} onClick={() => toggle(r.case)}>
                          <Icon name="chevr" size={14} />
                        </button>
                      </span>
                    </td>
                    <th scope="row" className="dtbl-title">
                      <span className="cs-id mono" title={r.case}>{r.case}</span>
                      {r.changed && <Pill tone="neutral">Changed</Pill>}
                      {r.split === 'holdout' && <Pill>Held out</Pill>}
                    </th>
                    <td><span className="dtbl-lbl">Input</span><span className="dtbl-v cs-2">{r.input || NONE}</span></td>
                    <td><span className="dtbl-lbl">Expected</span><span className="dtbl-v cs-2">{r.expected || NONE}</span></td>
                    {cands.map((c) => <AnswerCell key={c} candidate={c} a={r.answers.find((x) => x.candidate === c)} />)}
                  </tr>
                  {isOpen && (
                    <tr className="cs-x">
                      <td colSpan={cols}><CaseDetail run={run} caseId={r.case} gate={gate} /></td>
                    </tr>
                  )}
                </Fragment>
              );
            })}
          </tbody>
        </table>
      </div>
    );
  }

  return (
    <>
      <div className="cs-head">
        <h2 className="ev-h2">Cases</h2>
        {measure === 'code_score' && <span className="cs-measure muted">Pass and fail on the code checks</span>}
        {counts && counts.all > 0 && (
          <Segmented<Show>
            label="Show cases"
            value={show}
            onChange={setShow}
            options={SHOWS.map((s) => ({ value: s.value, label: <>{s.label} <span className="ev-n">{count(counts[s.value])}</span></> }))}
          />
        )}
      </div>
      <Card className="cs-card">
        {pick && bulk.banner}
        {pick && bulk.bar}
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
            <CaseDetail key={openCase} run={run} caseId={openCase} gate={gate} />
          </div>
        )}
        {list}
        {cases.length > 0 && pages.next && left > 0 && (
          <div className="cs-foot">
            <span>{`Showing ${count(cases.length)} of ${count(total)}`}</span>
            <Button size="sm" held={pages.loading} onClick={pages.more}>{`Show ${count(Math.min(PAGE, left))} more`}</Button>
          </div>
        )}
        {pages.error !== undefined && cases.length > 0 && <ErrorState error={pages.error} onRetry={pages.more} />}
      </Card>
      {bulk.drawer}
    </>
  );
}
