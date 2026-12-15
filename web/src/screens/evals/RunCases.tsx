// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's cases: every case with each candidate's score, the flipped ones first, shown all or by flips,
// grader errors or errors; and at ?case=<id> that case's panel. The panel is positioned against
// .ev-page, not this card, so it sits beside the page as it always has.
import { type ReactElement, useEffect, useState } from 'react';
import { api } from '../../api/client';
import { count } from '../../lib/format';
import { navigate } from '../../shell/route';
import { useSession } from '../../session/session';
import { Card, CardHeader, ErrorState, Pill, Segmented } from '../../ui/kit';
import { CasePanel } from './CasePanel';
import {
  type CaseRow,
  candidatesOf,
  caseRows,
  cellText,
  type EvalResult,
  type EvalRun,
  type EvalRunDetail,
  type GateDecision,
  type PairedDiff,
  type ResultList,
  seesHoldout,
} from './evals';
import { runHref } from './RunState';

const PAGE = 1000;
const MAX = 2000;

interface Loaded { results: EvalResult[]; done: boolean; capped: boolean; error?: unknown }

// useResults reads a run's results, a page of 1,000 at a time, until the last page or 2,000.
function useResults(runId: string) {
  const [state, setState] = useState<Loaded>({ results: [], done: false, capped: false });
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let live = true;
    setState({ results: [], done: false, capped: false });
    (async () => {
      const out: EvalResult[] = [];
      let cursor: string | undefined;
      try {
        do {
          const page = await api.get<ResultList>(`/admin/v1/eval/runs/${encodeURIComponent(runId)}/results`, { limit: PAGE, cursor });
          if (!live) return;
          out.push(...(page.results ?? []));
          cursor = page.next_cursor || undefined;
        } while (cursor && out.length < MAX);
        setState({ results: out.slice(0, MAX), done: true, capped: out.length > MAX || !!cursor });
      } catch (error) {
        if (live) setState({ results: [], done: true, capped: false, error });
      }
    })();
    return () => {
      live = false;
    };
  }, [runId, tick]);
  return { ...state, retry: () => setTick((t) => t + 1) };
}

type Show = 'all' | 'flips' | 'grader' | 'errors';

const SHOWS: { value: Show; label: string; keep(r: CaseRow): boolean }[] = [
  { value: 'all', label: 'All', keep: () => true },
  { value: 'flips', label: 'Flips', keep: (r) => !!r.flip },
  { value: 'grader', label: 'Grader errors', keep: (r) => r.graderError },
  { value: 'errors', label: 'Errors', keep: (r) => r.error },
];

function Cases({ run, diffs, openCase }: { run: EvalRun; diffs: PairedDiff[]; openCase?: string }) {
  const loaded = useResults(run.id);
  const { principal } = useSession();
  const [show, setShow] = useState<Show>('all');
  const cands = candidatesOf(run);
  const rows = caseRows(loaded.results, diffs);
  const filter = SHOWS.find((s) => s.value === show)!;
  const shown = rows.filter(filter.keep);
  const hidesHoldout = !seesHoldout(principal) && (run.split === 'holdout' || run.split === 'all');
  const cols = { gridTemplateColumns: `minmax(120px,1fr) repeat(${cands.length}, minmax(84px,140px))` };

  let body;
  if (loaded.error) body = <ErrorState error={loaded.error} onRetry={loaded.retry} />;
  else if (!loaded.done) body = null;
  else if (!rows.length) body = <p className="ev-none muted">No results yet.</p>;
  else {
    body = (
      <>
        <div className="ev-case th" style={cols}>
          <span>Case</span>
          {cands.map((c) => <span key={c} className="mono ev-ell ev-r">{c}</span>)}
        </div>
        {shown.map((r) => (
          <a
            key={r.id}
            className={r.id === openCase ? 'ev-case sel' : 'ev-case'}
            style={cols}
            href={runHref(run.id, r.id)}
            aria-current={r.id === openCase ? 'true' : undefined}
          >
            <span className="ev-cid">
              <span className="mono">{r.id}</span>
              {r.holdout && <Pill tone="outline">holdout</Pill>}
              {r.flip && <Pill tone="violet" className="ev-flip" title={`Flip: ${r.flip.passes} passes`}>flip</Pill>}
            </span>
            {cands.map((c) => {
              const cell = r.cells[c];
              return (
                <span key={c} className={`ev-cell ev-r ${cell?.kind ?? ''}`}>
                  <span className="ev-clab mono">{c}</span>
                  {cellText(cell)}
                </span>
              );
            })}
          </a>
        ))}
        {loaded.capped && <p className="ev-none muted">Showing the first 2,000 results</p>}
      </>
    );
  }

  return (
    <Card className="ev-card ev-cases">
      <CardHeader title="Cases">
        {loaded.done && rows.length > 0 && (
          <Segmented<Show>
            label="Show cases"
            value={show}
            onChange={setShow}
            options={SHOWS.map((s) => ({ value: s.value, label: <>{s.label} <span className="ev-n">{count(rows.filter(s.keep).length)}</span></> }))}
          />
        )}
      </CardHeader>
      {hidesHoldout && (
        <p className="ev-hold muted">Held-out cases are left out: their ids and detail are for people signed in and admin keys.</p>
      )}
      {body}
    </Card>
  );
}

export function RunCases({ run, diffs, gate, openCase }: { run: EvalRunDetail; diffs: PairedDiff[]; gate?: GateDecision; openCase?: string }): ReactElement {
  return (
    <>
      <Cases run={run} diffs={diffs} openCase={openCase} />
      {openCase && <CasePanel key={openCase} run={run} gate={gate} caseId={openCase} onClose={() => navigate(runHref(run.id))} />}
    </>
  );
}
