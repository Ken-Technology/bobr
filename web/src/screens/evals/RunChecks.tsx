// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's results by check: for each check and each candidate, the cases that passed of the cases it
// scored, the difference for a run of two, then the score of all checks. The rows and sides come in the
// server's order; the page counts nothing. A server without the route (404) and a run with no check
// draw nothing.
import type { ReactElement, ReactNode } from 'react';
import { ApiError } from '../../api/client';
import { decimal, NONE } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { Card, ErrorState, Pill, Status } from '../../ui/kit';
import {
  checkName,
  differenceWords,
  KIND_WORDS,
  notCounted,
  passedText,
  type RunCheckResults,
  type RunCheckRow,
  type RunCheckSide,
  saysOf,
} from './checks';
import { type EvalRunDetail, fmtDiff, fmtScore, plural } from './evals';
import '../../styles/datatable.css';
import { useLastData, useWhileRunning } from './useWhileRunning';
import './run-checks.css';

const HEADING = 'Results by check';

// Each cell starts with its label, which only a phone shows (datatable.css): there each row is a card and each
// cell a labelled line.
const Lbl = ({ label }: { label: ReactNode }) => <span className="dtbl-lbl">{label}</span>;

function SideCell({ side, judge, label }: { side: RunCheckSide | undefined; judge: boolean; label: ReactNode }) {
  const n = side && passedText(side);
  if (!side || (!n && side.errors === 0)) {
    return <td className="rc-side"><Lbl label={label} /><div className="dtbl-v"><span className="faint">{NONE}</span></div></td>;
  }
  const mean = judge && side.mean !== null ? `mean ${fmtScore(side.mean)}` : undefined;
  return (
    <td className="rc-side">
      <Lbl label={label} />
      <div className="dtbl-v">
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
      </div>
    </td>
  );
}

function Difference({ words }: { words: string | undefined }) {
  // rc-up, not up: the upstream screen styles a bare .up.
  const tone = !words ? '' : words === 'Same' ? ' rc-same' : words.startsWith('+') ? ' rc-up' : ' rc-down';
  return (
    <td className={`rc-d${tone}`}>
      <Lbl label="Difference" />
      <div className="dtbl-v">{words ?? <span className="faint">{NONE}</span>}</div>
    </td>
  );
}

export function RunChecks({ run }: { run: EvalRunDetail }): ReactElement | null {
  const path = `/admin/v1/eval/runs/${encodeURIComponent(run.id)}/checks`;
  const answer = useApi<RunCheckResults>(path);
  // What it read last stays while a read again fails, as the run page keeps the run.
  const data = useLastData(path, answer.data);
  useWhileRunning(run, answer.reload);
  if (answer.error instanceof ApiError && answer.error.status === 404) return null;
  if (answer.error && !data) {
    return (
      <>
        <h2 className="ev-h2">{HEADING}</h2>
        <Card><ErrorState error={answer.error} onRetry={answer.reload} /></Card>
      </>
    );
  }
  const rows: RunCheckRow[] = data?.checks ?? [];
  if (rows.length === 0) return null;

  // Every row has a side per candidate in the run's order; the first row names the columns.
  const cols = rows[0].sides.map((s) => s.candidate);
  const two = cols.length === 2;
  const base = two ? (cols.find((c) => c === run.baseline) ?? cols[0]) : undefined;
  const other = two ? cols.find((c) => c !== base) : undefined;
  const sideOf = (row: RunCheckRow, c: string | undefined) => row.sides.find((s) => s.candidate === c);
  const role = (c: string) => (c === run.baseline ? 'Baseline' : 'Candidate');
  const roles = !!run.baseline && cols.length > 1;
  // A side's label on a phone card is its column header in one line, its candidate in mono: "Candidate variant:concise".
  const sideLabel = (c: string) => <>{roles && `${role(c)} `}<span className="mono">{c}</span></>;

  const sum = run.summary;
  const scoreOf = (c: string) => sum?.candidates.find((x) => x.candidate === c)?.score ?? null;
  const showScore = !!sum && cols.some((c) => scoreOf(c) !== null);
  const scoreDiff = sum?.diffs?.find((d) => d.candidate === other && d.baseline === base)?.diff;

  return (
    <>
      <h2 className="ev-h2">{HEADING}</h2>
      <Card>
        <div className="rc-wrap">
          <table className="dtbl nohd rc-tbl" aria-label={HEADING}>
            <thead>
              <tr>
                <th scope="col">Check</th>
                <th scope="col">Kind</th>
                {cols.map((c) => (
                  <th key={c} scope="col" className="rc-sh">
                    {roles && <span className="rc-role">{role(c)}</span>}
                    <span className="rc-col mono">{c}</span>
                  </th>
                ))}
                {two && <th scope="col">Difference</th>}
              </tr>
            </thead>
            <tbody>
              {rows.map((row, i) => {
                const says = saysOf(row, run.tested?.checks);
                const off = notCounted(row, run.tested?.checks);
                // A judge whose scores do not count: its row is grey, and "not counted" opens the judge.
                const pill = off && (
                  <a className="rc-nc" href={href('judges', off)} aria-label={`Not counted: open judge ${off}`}>
                    <Pill tone="neutral">not counted</Pill>
                  </a>
                );
                return (
                  <tr key={`${row.kind}/${row.name}/${row.criterion ?? ''}/${i}`} className={off ? 'dtbl-row rc-off' : 'dtbl-row'}>
                    <th scope="row" className="rc-check dtbl-title">
                      <span className="rc-name mono">{checkName(row)}</span>
                      {says && <span className="rc-says">{says}</span>}
                      {!two && pill}
                    </th>
                    <td className="rc-kind"><Lbl label="Kind" /><span className="dtbl-v">{KIND_WORDS[row.kind] ?? row.kind}</span></td>
                    {cols.map((c) => <SideCell key={c} side={sideOf(row, c)} judge={row.kind === 'judge'} label={sideLabel(c)} />)}
                    {two && (off
                      ? <td className="rc-d"><Lbl label="Difference" /><div className="dtbl-v">{pill}</div></td>
                      : <Difference words={differenceWords(sideOf(row, base), sideOf(row, other))} />)}
                  </tr>
                );
              })}
              {showScore && (
                <tr className="dtbl-row rc-tot">
                  <th scope="row" className="dtbl-title">Score <span className="muted">all checks</span></th>
                  <td className="rc-none" />
                  {cols.map((c) => (
                    <td key={c} className="rc-side rc-score">
                      <Lbl label={sideLabel(c)} />
                      <div className="dtbl-v">{scoreOf(c) === null ? <span className="faint">{NONE}</span> : fmtScore(scoreOf(c))}</div>
                    </td>
                  ))}
                  {two && (
                    <td className="rc-d">
                      <Lbl label="Difference" />
                      <div className="dtbl-v">{scoreDiff === undefined || scoreDiff === null ? <span className="faint">{NONE}</span> : fmtDiff(scoreDiff)}</div>
                    </td>
                  )}
                </tr>
              )}
            </tbody>
          </table>
        </div>
        <p className="rc-note">
          {`Cases that passed, of the cases each check scored. A case passes a check when its value is ${decimal(data!.item_pass)} or more.`}
        </p>
      </Card>
    </>
  );
}
