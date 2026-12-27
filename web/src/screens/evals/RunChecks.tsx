// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's results by check, as the kit's table (ui/DataTable.tsx): for each check and each candidate, the cases
// that passed of the cases it scored, the difference for a run of two, then the score of all checks as a last,
// tinted row. A side's column is headed by its candidate, under its role. The rows and sides come in the server's
// order; the page counts nothing. A server without the route (404) and a run with no check draw nothing.
import type { ReactElement, ReactNode } from 'react';
import { ApiError } from '../../api/client';
import { decimal } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { type Column, DataTable } from '../../ui/DataTable';
import { Card, ErrorState, Pill } from '../../ui/kit';
import { StatusMark } from '../../ui/StatusIcon';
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
import { useLastData, useWhileRunning } from './useWhileRunning';
import './run-checks.css';

const HEADING = 'Results by check';

// Line is a row of the table: a check, or with none the last row, the score of all checks.
interface Line { key: string; check?: RunCheckRow }

const lineKey = (l: Line) => l.key;

// sideCell is one side of a check: the cases that passed with a thin bar of their share, then a judge's mean and
// the grader errors. A side that scored nothing and had no error is nothing: the table draws its dash.
function sideCell(side: RunCheckSide | undefined, judge: boolean): ReactNode {
  const n = side && passedText(side);
  if (!side || (!n && side.errors === 0)) return null;
  const mean = judge && side.mean !== null ? `mean ${fmtScore(side.mean)}` : undefined;
  return (
    <>
      {n && (
        <div className="rc-top">
          <span className="rc-n">{n}</span>
          <span className="rc-trk" aria-hidden="true"><i style={{ width: `${(side.passed / side.cases) * 100}%` }} /></span>
        </div>
      )}
      {(mean || side.errors > 0) && (
        <div className="rc-sub">
          {mean && <span className="rc-mean">{mean}</span>}
          {side.errors > 0 && <StatusMark tone="warn" size={14} word={plural(side.errors, 'grader error')} />}
        </div>
      )}
    </>
  );
}

// difference is how the other side did against the baseline, in words; nothing when either side scored no case.
function difference(words: string | undefined): ReactNode {
  if (!words) return null;
  // rc-up, not up: the upstream screen styles a bare .up.
  const tone = words === 'Same' ? ' rc-same' : words.startsWith('+') ? ' rc-up' : ' rc-down';
  return <span className={`rc-d${tone}`}>{words}</span>;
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

  const sum = run.summary;
  const scoreOf = (c: string) => sum?.candidates.find((x) => x.candidate === c)?.score ?? null;
  const showScore = !!sum && cols.some((c) => scoreOf(c) !== null);
  const scoreDiff = sum?.diffs?.find((d) => d.candidate === other && d.baseline === base)?.diff;
  const lines: Line[] = rows.map((check, i) => ({ key: `${check.kind}/${check.name}/${check.criterion ?? ''}/${i}`, check }));
  if (showScore) lines.push({ key: 'score' });

  // A judge whose scores do not count: its row is dimmed, and "not counted" opens the judge.
  const off = (row: RunCheckRow) => notCounted(row, run.tested?.checks);
  const notCountedPill = (judge: string) => (
    <a className="rc-nc" href={href('judges', judge)} aria-label={`Not counted: open judge ${judge}`}>
      <Pill tone="neutral">not counted</Pill>
    </a>
  );

  const columns: Column<Line>[] = [
    {
      key: 'check', header: 'Check',
      cell: ({ check }) => {
        if (!check) return <>Score <span className="muted">all checks</span></>;
        const says = saysOf(check, run.tested?.checks);
        const judge = off(check);
        return (
          <div className="rc-check">
            <span className="rc-name mono">{checkName(check)}</span>
            {says && <span className="rc-says">{says}</span>}
            {!two && judge && notCountedPill(judge)}
          </div>
        );
      },
    },
    // The score has no kind: its cell holds nothing, which is not the dash of a value that is missing.
    { key: 'kind', header: 'Kind', cell: ({ check }) => (check ? KIND_WORDS[check.kind] ?? check.kind : <></>) },
    // A side's header is its candidate, in the code font, under its role (the header row over it). The role is in
    // the header too, for a phone card's label, which reads "Candidate variant:concise"; the wide table hides it.
    ...cols.map((c): Column<Line> => ({
      key: `side:${c}`, label: c, group: roles ? role(c) : undefined,
      header: <>{roles && <span className="rc-role">{`${role(c)} `}</span>}<span className="rc-col mono">{c}</span></>,
      cell: ({ check }) => {
        if (check) return sideCell(sideOf(check, c), check.kind === 'judge');
        return scoreOf(c) === null ? null : fmtScore(scoreOf(c));
      },
    })),
    ...(two ? [{
      key: 'difference', header: 'Difference',
      cell: ({ check }) => {
        if (!check) return scoreDiff === undefined || scoreDiff === null ? null : <span className="rc-d">{fmtDiff(scoreDiff)}</span>;
        const judge = off(check);
        return judge ? notCountedPill(judge) : difference(differenceWords(sideOf(check, base), sideOf(check, other)));
      },
    } satisfies Column<Line>] : []),
  ];

  return (
    <>
      <h2 className="ev-h2">{HEADING}</h2>
      <Card className="rc-card">
        <DataTable label={HEADING} rows={lines} columns={columns} rowKey={lineKey}
          rowClass={({ check }) => (!check ? 'rc-tot' : off(check) ? 'dtbl-dim' : undefined)}
          footer={`Cases that passed, of the cases each check scored. A case passes a check when its value is ${decimal(data!.item_pass)} or more.`} />
      </Card>
    </>
  );
}
