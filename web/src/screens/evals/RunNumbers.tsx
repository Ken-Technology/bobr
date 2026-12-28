// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's numbers, under the page's "The numbers" heading: each candidate's score, interval, passes,
// cost and latency in the kit's table (ui/DataTable.tsx), and the paired diff with its flips. The gate's
// answer is the result at the top of the page now.
import type { ReactElement, ReactNode } from 'react';
import { costDecimals, count, duration, money, NONE, percent } from '../../lib/format';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { Card, CardHeader, ErrorState } from '../../ui/kit';
import { StatusMark } from '../../ui/StatusIcon';
import {
  type CandidateSummary,
  codeDiffOf,
  diffTone,
  type EvalRun,
  type EvalRunDetail,
  fmtBetween,
  fmtDiff,
  fmtInterval,
  fmtScore,
  type GateDecision,
  type PairedDiff,
  type PairwiseSummary,
  plural,
  recorded,
  type RunDiff,
} from './evals';
import { runHref } from './RunState';

// RunDiffRead is the run page's read of GET /admin/v1/eval/runs/{id}/diff.
export interface RunDiffRead { data?: RunDiff; error?: unknown; reload(): void }

// Bar is an interval on [0, 1] with the score as a dot, in the text's grey: it measures, it is no state.
function Bar({ c }: { c: CandidateSummary }) {
  if (c.score === null) return null;
  const pct = (v: number) => `${Math.min(100, Math.max(0, v * 100))}%`;
  const low = c.low ?? c.score;
  const high = c.high ?? c.score;
  return (
    <span className="ev-bar" aria-hidden="true">
      <span className="ev-bfill" style={{ left: pct(low), width: `calc(${pct(high)} - ${pct(low)})` }} />
      <span className="ev-bdot" style={{ left: pct(c.score) }} />
    </span>
  );
}

// has says a number is there: an interval is written only with both its ends.
const has = (n: number | null | undefined): n is number => n !== null && n !== undefined;

// notes are a candidate's other counts, each on its own line: what went wrong as the kit's mark (its errors
// failing, its grader errors a warning), then what was left out and the noise in plain words. Nothing with none.
function notes(c: CandidateSummary): ReactNode {
  const plain: string[] = [];
  if (c.unscored > 0) plain.push(`${count(c.unscored)} unscored`);
  if (c.skipped > 0) plain.push(`${count(c.skipped)} skipped`);
  if (c.reused > 0) plain.push(`${count(c.reused)} reused`);
  if (c.noise !== null && c.noise !== undefined) plain.push(`noise ${fmtScore(c.noise)}`);
  if (c.errors === 0 && c.grader_errors === 0 && plain.length === 0) return null;
  return (
    <span className="ev-cx">
      {c.errors > 0 && <StatusMark tone="fail" size={14} word={plural(c.errors, 'error')} />}
      {c.grader_errors > 0 && <StatusMark tone="warn" size={14} word={plural(c.grader_errors, 'grader error')} />}
      {plain.map((e) => <span key={e} className="muted">{e}</span>)}
    </span>
  );
}

const candidateKey = (c: CandidateSummary) => c.candidate;

// candidateColumns are the Candidates table's columns. A cost or a latency the run did not record is no value:
// the table draws its dash there. digits is the decimals the candidates' costs share (costDecimals over them), so
// they read against each other down the column.
function candidateColumns(imported: boolean, digits: number): Column<CandidateSummary>[] {
  return [
    { key: 'candidate', header: 'Candidate', mono: true, cell: candidateKey },
    {
      key: 'score', header: 'Score',
      cell: (c) => (c.score === null ? null : (
        <span className="ev-cs">
          <b>{fmtScore(c.score)}</b>
          {has(c.low) && has(c.high) && <span className="muted" title={fmtInterval(c.low, c.high)}>{fmtBetween(c.low, c.high)}</span>}
          <Bar c={c} />
        </span>
      )),
    },
    {
      key: 'passed', header: 'Passed',
      cell: (c) => (
        <span className="ev-cp">
          <span>{`${count(c.passed)} of ${count(c.scored)} passed`}</span>
          {c.code_scored > 0 && (
            <span className="muted" title={`code ${fmtScore(c.code_score)} ${fmtInterval(c.code_low, c.code_high)}`}>
              {has(c.code_low) && has(c.code_high) ? `code ${fmtScore(c.code_score)}, ${fmtScore(c.code_low)} to ${fmtScore(c.code_high)}` : `code ${fmtScore(c.code_score)}`}
            </span>
          )}
        </span>
      ),
    },
    { key: 'notes', header: 'Notes', cell: notes },
    { key: 'cost', header: 'Cost', align: 'right', cell: (c) => (recorded(c.cost_usd, imported) ? money(c.cost_usd, digits) : null) },
    {
      key: 'latency', header: 'Latency', align: 'right', nowrap: true,
      cell: (c) => (recorded(c.latency_p50_ms, imported) || recorded(c.latency_p95_ms, imported)
        ? `p50 ${duration(c.latency_p50_ms)} · p95 ${duration(c.latency_p95_ms)}` : null),
    },
  ];
}

function Candidates({ run }: { run: EvalRun }) {
  const cs = run.summary?.candidates ?? [];
  const imported = run.kind === 'import';
  const digits = costDecimals(cs.filter((c) => recorded(c.cost_usd, imported)).map((c) => c.cost_usd));
  return (
    <Card className="ev-card">
      <CardHeader title="Candidates" />
      {cs.length ? (
        <DataTable label="Candidates" rows={cs} columns={candidateColumns(imported, digits)} rowKey={candidateKey} />
      ) : (
        <p className="ev-none muted">{`No summary yet: the run is ${run.status}.`}</p>
      )}
    </Card>
  );
}

// DiffRead is what a diff's interval says, as the kit's mark and word: better, worse, or no clear difference.
function DiffRead({ d }: { d: PairedDiff }) {
  const read = diffTone(d);
  return read.tone === 'none' ? <StatusMark tone="none" size={14} word="No clear difference" /> : <StatusMark value={read.text} word size={14} />;
}

// FLIP_WORDS label a diff's flips and count its held-out ones: on the score the result reads, on the code checks
// below the full diff, or on every check below the code diff the result reads.
const FLIP_WORDS = {
  flip: { label: 'Flips', one: 'held-out flip', many: 'held-out flips' },
  code: { label: 'Code flips', one: 'held-out code flip', many: 'held-out code flips' },
  all: { label: 'Flips on all checks', one: 'held-out flip on all checks', many: 'held-out flips on all checks' },
} as const;

// Flips lists a diff's flips, each a link to its case, then how many held-out flips it has when it does not
// list them all.
function Flips({ run, d, what }: { run: EvalRun; d: PairedDiff; what: keyof typeof FLIP_WORDS }) {
  const flips = d.flips ?? [];
  const listedHoldout = flips.filter((f) => f.split === 'holdout').length;
  const w = FLIP_WORDS[what];
  return (
    <>
      {flips.length > 0 && (
        <div className="ev-flips">
          <span className="muted">{w.label}</span>
          {flips.map((f) => (
            <span key={f.case_id} className="ev-fl">
              <a className="ent mono" href={runHref(run.id, f.case_id)}>{f.case_id}</a>
              <span className="muted">{`${f.passes} passes`}</span>
            </span>
          ))}
        </div>
      )}
      {(d.holdout_flips ?? 0) > listedHoldout && <div className="muted ev-hf">{plural(d.holdout_flips ?? 0, w.one, w.many)}</div>}
    </>
  );
}

// DiffBlock is one pair's diff, each with its flips. When the candidate's result reads the code checks (onCode) and
// the answer has their diff, that diff leads and the diff on every check follows as not counted; else the full
// diff leads and the code diff follows. onCode with no code diff marks the full diff as not counted.
function DiffBlock({ run, d, code, onCode }: { run: EvalRun; d: PairedDiff; code?: PairedDiff; onCode: boolean }) {
  const codeLeads = onCode && !!code;
  const lead = codeLeads ? code! : d;
  const rest = codeLeads ? d : code;
  return (
    <div className="ev-db">
      <div className="ev-dl">
        <span className="mono">{`${d.candidate} vs ${d.baseline}`}</span>
        {onCode && <span className="muted">{codeLeads ? 'code checks, which the result reads' : 'all checks, not counted'}</span>}
        <b>{fmtDiff(lead.diff)}</b>
        <span className="muted" title={fmtInterval(lead.low, lead.high)}>{fmtBetween(lead.low, lead.high)}</span>
        <span className="muted">{`on ${plural(lead.n, 'case')}`}</span>
        <DiffRead d={lead} />
      </div>
      <Flips run={run} d={lead} what="flip" />
      {rest && (
        <>
          <div className="ev-dl ev-dc">
            <span title={`${fmtDiff(rest.diff)} ${fmtInterval(rest.low, rest.high)}`}>{`${codeLeads ? 'All checks, not counted:' : 'Code score'} ${fmtDiff(rest.diff)}, ${fmtBetween(rest.low, rest.high)}, on ${plural(rest.n, 'case')}`}</span>
            <DiffRead d={rest} />
          </div>
          <Flips run={run} d={rest} what={codeLeads ? 'all' : 'code'} />
        </>
      )}
    </div>
  );
}

function PairwiseLine({ p }: { p: PairwiseSummary }) {
  return (
    <div className="ev-pw">
      <EntityLink kind="judge" name={p.judge} preview={false} />
      <span className="mono">{`${p.candidate} vs ${p.baseline}`}</span>
      <span>{plural(p.wins, 'win')}</span>
      <span>{plural(p.losses, 'loss', 'losses')}</span>
      <span>{plural(p.ties, 'tie')}</span>
      <span className="muted">flips when swapped <b>{p.flip_rate === null ? NONE : percent(p.flip_rate)}</b></span>
      {p.grader_errors > 0
        ? <StatusMark tone="warn" size={14} word={plural(p.grader_errors, 'grader error')} />
        : <span className="muted">{plural(p.grader_errors, 'grader error')}</span>}
    </div>
  );
}

function Diff({ run, diff }: { run: EvalRunDetail; diff: RunDiffRead }) {
  if (diff.error) {
    return <Card className="ev-card"><CardHeader title="Diff" /><ErrorState error={diff.error} onRetry={diff.reload} /></Card>;
  }
  const ds = diff.data?.diffs ?? [];
  const ps = diff.data?.pairwise ?? [];
  if (!ds.length && !ps.length) return null;
  return (
    <Card className="ev-card">
      <CardHeader title="Diff" />
      {ds.map((d) => (
        <DiffBlock key={`${d.candidate} ${d.baseline}`} run={run} d={d} code={codeDiffOf(diff.data, d)}
          onCode={run.verdicts?.find((v) => v.candidate === d.candidate)?.measure === 'code_score'} />
      ))}
      {ps.map((p) => <PairwiseLine key={`${p.judge} ${p.candidate} ${p.baseline}`} p={p} />)}
    </Card>
  );
}

// RunNumbers takes the page's gate answer, which it no longer draws: the result at the top says it for
// every candidate.
export function RunNumbers({ run, diff }: { run: EvalRunDetail; gate?: GateDecision; diff: RunDiffRead }): ReactElement {
  return (
    <>
      <Candidates run={run} />
      <Diff run={run} diff={diff} />
    </>
  );
}
