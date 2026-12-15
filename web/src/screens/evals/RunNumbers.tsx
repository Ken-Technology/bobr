// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's numbers, under the page's "The numbers" heading: each candidate's score, interval, passes,
// cost and latency; the gate's answer for a run with a baseline; the paired diff with its flips.
import type { ReactElement } from 'react';
import { count, duration, money, percent } from '../../lib/format';
import { Card, CardHeader, ErrorState, Status } from '../../ui/kit';
import {
  type CandidateSummary,
  codeDiffOf,
  diffTone,
  type EvalRun,
  type EvalRunDetail,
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
import { GATE_TONE, runHref } from './RunState';

// RunDiffRead is the run page's read of GET /admin/v1/eval/runs/{id}/diff.
export interface RunDiffRead { data?: RunDiff; error?: unknown; reload(): void }

// Bar is an interval on [0, 1] with the score as a dot.
function Bar({ c }: { c: CandidateSummary }) {
  if (c.score === null) return <span className="ev-bar" />;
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

// NotRecorded stands for a cost or a latency the run did not record.
function NotRecorded({ className }: { className?: string }) {
  return <span className={`${className} ev-nr`} title="Not recorded">-</span>;
}

function CandidateRow({ c, imported }: { c: CandidateSummary; imported: boolean }) {
  const extra: string[] = [];
  if (c.errors > 0) extra.push(plural(c.errors, 'error'));
  if (c.unscored > 0) extra.push(`${count(c.unscored)} unscored`);
  if (c.skipped > 0) extra.push(`${count(c.skipped)} skipped`);
  if (c.reused > 0) extra.push(`${count(c.reused)} reused`);
  if (c.noise !== null && c.noise !== undefined) extra.push(`noise ${fmtScore(c.noise)}`);
  return (
    <div className="ev-cr">
      <span className="mono ev-cn">{c.candidate}</span>
      <span className="ev-cs">
        <b>{fmtScore(c.score)}</b>
        <span className="muted">{fmtInterval(c.low, c.high)}</span>
        <Bar c={c} />
      </span>
      <span className="ev-cp">
        <span>{`${count(c.passed)} of ${count(c.scored)} passed`}</span>
        {c.code_scored > 0 && <span className="muted">{`code ${fmtScore(c.code_score)} ${fmtInterval(c.code_low, c.code_high)}`}</span>}
      </span>
      <span className="ev-cx">
        {c.grader_errors > 0 && <Status tone="warn">{plural(c.grader_errors, 'grader error')}</Status>}
        {extra.map((e) => <span key={e} className="muted">{e}</span>)}
      </span>
      {recorded(c.cost_usd, imported) ? <span className="ev-cc">{money(c.cost_usd)}</span> : <NotRecorded className="ev-cc muted" />}
      {recorded(c.latency_p50_ms, imported) || recorded(c.latency_p95_ms, imported)
        ? <span className="ev-cl muted">{`p50 ${duration(c.latency_p50_ms)} · p95 ${duration(c.latency_p95_ms)}`}</span>
        : <NotRecorded className="ev-cl muted" />}
    </div>
  );
}

function Candidates({ run }: { run: EvalRun }) {
  const cs = run.summary?.candidates ?? [];
  return (
    <Card className="ev-card">
      <CardHeader title="Candidates" />
      {cs.length ? (
        <>
          <div className="ev-cr th">
            <span>Candidate</span><span>Score</span><span>Passed</span><span /><span className="ev-cc">Cost</span><span className="ev-cl">Latency</span>
          </div>
          {cs.map((c) => <CandidateRow key={c.candidate} c={c} imported={run.kind === 'import'} />)}
        </>
      ) : (
        <p className="ev-none muted">{`No summary yet: the run is ${run.status}.`}</p>
      )}
    </Card>
  );
}

// Flips lists a diff's flips, each a link to its case, then how many held-out flips it has when it does not
// list them all.
function Flips({ run, d, what }: { run: EvalRun; d: PairedDiff; what: 'flip' | 'code flip' }) {
  const flips = d.flips ?? [];
  const listedHoldout = flips.filter((f) => f.split === 'holdout').length;
  return (
    <>
      {flips.length > 0 && (
        <div className="ev-flips">
          <span className="muted">{what === 'flip' ? 'Flips' : 'Code flips'}</span>
          {flips.map((f) => (
            <span key={f.case_id} className="ev-fl">
              <a className="mono" href={runHref(run.id, f.case_id)}>{f.case_id}</a>
              <span className="muted">{`${f.passes} passes`}</span>
            </span>
          ))}
        </div>
      )}
      {(d.holdout_flips ?? 0) > listedHoldout && <div className="muted ev-hf">{plural(d.holdout_flips ?? 0, `held-out ${what}`)}</div>}
    </>
  );
}

// DiffBlock is one pair's diff, then its diff on the code score, which the gate reads while a judge is
// below gate, each with its flips.
function DiffBlock({ run, d, code }: { run: EvalRun; d: PairedDiff; code?: PairedDiff }) {
  const tone = diffTone(d);
  const codeTone = code && diffTone(code);
  return (
    <div className="ev-db">
      <div className="ev-dl">
        <span className="mono">{`${d.candidate} vs ${d.baseline}`}</span>
        <b>{fmtDiff(d.diff)}</b>
        <span className="muted">{fmtInterval(d.low, d.high)}</span>
        <span className="muted">{`on ${plural(d.n, 'case')}`}</span>
        <Status tone={tone.tone}>{tone.text}</Status>
      </div>
      <Flips run={run} d={d} what="flip" />
      {code && codeTone && (
        <>
          <div className="ev-dl ev-dc">
            <span>{`Code score ${fmtDiff(code.diff)} ${fmtInterval(code.low, code.high)} on ${plural(code.n, 'case')}`}</span>
            <Status tone={codeTone.tone}>{codeTone.text}</Status>
          </div>
          <Flips run={run} d={code} what="code flip" />
        </>
      )}
    </div>
  );
}

// Gate is the gate's answer for the run's candidate against its baseline, with every reason.
function Gate({ gate }: { gate: GateDecision }) {
  return (
    <Card className="ev-card">
      <CardHeader title="Gate">
        <Status tone={GATE_TONE[gate.answer]}>{gate.answer}</Status>
      </CardHeader>
      <ul className="ev-reasons">
        {(gate.reasons ?? []).map((r) => <li key={r}>{r}</li>)}
        {(gate.need_more ?? 0) > 0 && <li className="muted">{`About ${plural(gate.need_more ?? 0, 'more scored case')} would settle it`}</li>}
      </ul>
    </Card>
  );
}

function PairwiseLine({ p }: { p: PairwiseSummary }) {
  return (
    <div className="ev-pw">
      <span className="mono">{p.judge}</span>
      <span className="mono">{`${p.candidate} vs ${p.baseline}`}</span>
      <span>{plural(p.wins, 'win')}</span>
      <span>{plural(p.losses, 'loss', 'losses')}</span>
      <span>{plural(p.ties, 'tie')}</span>
      <span className="muted">flips when swapped <b>{p.flip_rate === null ? '-' : percent(p.flip_rate)}</b></span>
      <span className="muted">{plural(p.grader_errors, 'grader error')}</span>
    </div>
  );
}

function Diff({ run, diff }: { run: EvalRun; diff: RunDiffRead }) {
  if (diff.error) {
    return <Card className="ev-card"><CardHeader title="Diff" /><ErrorState error={diff.error} onRetry={diff.reload} /></Card>;
  }
  const ds = diff.data?.diffs ?? [];
  const ps = diff.data?.pairwise ?? [];
  if (!ds.length && !ps.length) return null;
  return (
    <Card className="ev-card">
      <CardHeader title="Diff" />
      {ds.map((d) => <DiffBlock key={`${d.candidate} ${d.baseline}`} run={run} d={d} code={codeDiffOf(diff.data, d)} />)}
      {ps.map((p) => <PairwiseLine key={`${p.judge} ${p.candidate} ${p.baseline}`} p={p} />)}
    </Card>
  );
}

export function RunNumbers({ run, gate, diff }: { run: EvalRunDetail; gate?: GateDecision; diff: RunDiffRead }): ReactElement {
  return (
    <>
      <Candidates run={run} />
      {gate && <Gate gate={gate} />}
      <Diff run={run} diff={diff} />
    </>
  );
}
