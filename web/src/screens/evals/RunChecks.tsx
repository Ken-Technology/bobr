// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's results by check: for each check and each candidate, the cases that passed of the cases it
// scored, the difference for a run of two, then the score of all checks. The rows and sides come in the
// server's order; the page counts nothing. A server without the route (404) and a run with no check
// draw nothing.
import type { ReactElement } from 'react';
import { ApiError } from '../../api/client';
import { decimal, NONE } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { Card, ErrorState, Status } from '../../ui/kit';
import {
  checkName,
  differenceWords,
  KIND_WORDS,
  passedText,
  type RunCheckResults,
  type RunCheckRow,
  type RunCheckSide,
  saysOf,
} from './checks';
import { type EvalRunDetail, fmtDiff, fmtScore, plural } from './evals';
import '../../styles/datatable.css';
import './run-checks.css';

const HEADING = 'Results by check';

function SideCell({ side, judge }: { side: RunCheckSide | undefined; judge: boolean }) {
  const n = side && passedText(side);
  if (!side || (!n && side.errors === 0)) return <td className="rc-side"><span className="faint">{NONE}</span></td>;
  const mean = judge && side.mean !== null ? `mean ${fmtScore(side.mean)}` : undefined;
  return (
    <td className="rc-side">
      {n && (
        <div className="rc-top">
          <span className="rc-n">{n}</span>
          <span className="rc-trk" aria-hidden="true"><i style={{ width: `${(side.passed / side.cases) * 100}%` }} /></span>
        </div>
      )}
      {(mean || side.errors > 0) && (
        <div className="rc-sub">
          {mean && <span className="rc-mean">{mean}</span>}
          {side.errors > 0 && <Status tone="warn">{plural(side.errors, 'grader error')}</Status>}
        </div>
      )}
    </td>
  );
}

function Difference({ words }: { words: string | undefined }) {
  if (!words) return <td className="rc-d"><span className="faint">{NONE}</span></td>;
  const tone = words === 'Same' ? 'same' : words.startsWith('+') ? 'up' : 'down';
  return <td className={`rc-d ${tone}`}>{words}</td>;
}

export function RunChecks({ run }: { run: EvalRunDetail }): ReactElement | null {
  const answer = useApi<RunCheckResults>(`/admin/v1/eval/runs/${encodeURIComponent(run.id)}/checks`);
  if (answer.error instanceof ApiError && answer.error.status === 404) return null;
  if (answer.error) {
    return (
      <>
        <h2 className="ev-h2">{HEADING}</h2>
        <Card><ErrorState error={answer.error} onRetry={answer.reload} /></Card>
      </>
    );
  }
  const rows: RunCheckRow[] = answer.data?.checks ?? [];
  if (rows.length === 0) return null;

  // Every row has a side per candidate in the run's order; the first row names the columns.
  const cols = rows[0].sides.map((s) => s.candidate);
  const two = cols.length === 2;
  const base = two ? (cols.find((c) => c === run.baseline) ?? cols[0]) : undefined;
  const other = two ? cols.find((c) => c !== base) : undefined;
  const sideOf = (row: RunCheckRow, c: string | undefined) => row.sides.find((s) => s.candidate === c);
  const role = (c: string) => (c === run.baseline ? 'Baseline' : 'Candidate');

  const sum = run.summary;
  const scoreOf = (c: string) => sum?.candidates.find((x) => x.candidate === c)?.score ?? null;
  const showScore = !!sum && cols.some((c) => scoreOf(c) !== null);
  const scoreDiff = sum?.diffs?.find((d) => d.candidate === other && d.baseline === base)?.diff;

  return (
    <>
      <h2 className="ev-h2">{HEADING}</h2>
      <Card>
        <div className="rc-wrap">
          <table className="dtbl rc-tbl" aria-label={HEADING}>
            <thead>
              <tr>
                <th scope="col">Check</th>
                <th scope="col">Kind</th>
                {cols.map((c) => (
                  <th key={c} scope="col" className="rc-sh">
                    {run.baseline && cols.length > 1 && <span className="rc-role">{role(c)}</span>}
                    <span className="rc-col mono">{c}</span>
                  </th>
                ))}
                {two && <th scope="col">Difference</th>}
              </tr>
            </thead>
            <tbody>
              {rows.map((row, i) => {
                const says = saysOf(row, run.tested?.checks);
                return (
                  <tr key={`${row.kind}/${row.name}/${row.criterion ?? ''}/${i}`}>
                    <th scope="row" className="rc-check">
                      <span className="rc-name mono">{checkName(row)}</span>
                      {says && <span className="rc-says">{says}</span>}
                    </th>
                    <td className="rc-kind">{KIND_WORDS[row.kind] ?? row.kind}</td>
                    {cols.map((c) => <SideCell key={c} side={sideOf(row, c)} judge={row.kind === 'judge'} />)}
                    {two && <Difference words={differenceWords(sideOf(row, base), sideOf(row, other))} />}
                  </tr>
                );
              })}
              {showScore && (
                <tr className="rc-tot">
                  <th scope="row">Score <span className="muted">all checks</span></th>
                  <td />
                  {cols.map((c) => <td key={c} className="rc-side rc-score">{scoreOf(c) === null ? <span className="faint">{NONE}</span> : fmtScore(scoreOf(c))}</td>)}
                  {two && <td className="rc-d">{scoreDiff === undefined || scoreDiff === null ? <span className="faint">{NONE}</span> : fmtDiff(scoreDiff)}</td>}
                </tr>
              )}
            </tbody>
          </table>
        </div>
        <p className="rc-note">
          {`Cases that passed, of the cases each check scored. A case passes a check when its value is ${decimal(answer.data!.item_pass)} or more.`}
        </p>
      </Card>
    </>
  );
}
