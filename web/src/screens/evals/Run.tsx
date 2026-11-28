// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One run at #/evals/runs/<id>: its facts, its candidates' numbers, the paired diff with its
// flips, its cases with the flipped ones first, and the case panel at ?case=<id>.
import { useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { count, dateShort, duration, money, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { navigate } from '../../shell/route';
import { useSession } from '../../session/session';
import { Card, CardHeader, EmptyState, ErrorState, Icon, PageHeader, Pill, Segmented, Status } from '../../ui/kit';
import { CasePanel } from './CasePanel';
import {
  type CandidateSummary,
  type CaseRow,
  candidatesOf,
  caseRows,
  cellText,
  codeDiffOf,
  diffTone,
  type EvalResult,
  type EvalRun,
  fmtDiff,
  fmtInterval,
  fmtScore,
  type GateDecision,
  importOf,
  type PairedDiff,
  type PairwiseSummary,
  recorded,
  type ResultList,
  type RunDiff,
  seesHoldout,
} from './evals';
import { GATE_TONE, RunState, runHref } from './Evals';

const PAGE = 1000;
const MAX = 2000;
const CRUMBS = [{ label: 'Evals', href: '#/evals' }];

const plural = (n: number, one: string, many = `${one}s`) => `${count(n)} ${n === 1 ? one : many}`;

function Facts({ run }: { run: EvalRun }) {
  const facts: string[] = [run.kind, `split ${run.split}`];
  if (run.dataset) facts.push(`dataset ${run.dataset}${run.dataset_as_of ? ` as of ${dateShort(run.dataset_as_of)}` : ''}`);
  facts.push(plural(run.repeats, 'repeat'), `executor ${run.executor}`);
  if (run.cap_usd > 0) facts.push(`${money(run.spent_usd)} of ${money(run.cap_usd)}`);
  facts.push(`created ${dateShort(run.created_at)}`);
  if (run.finished_at) facts.push(`finished ${dateShort(run.finished_at)}`);
  return <div className="ev-facts">{facts.map((f) => <span key={f}>{f}</span>)}</div>;
}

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

function Diff({ run, diff }: { run: EvalRun; diff: { data?: RunDiff; error?: unknown; reload(): void } }) {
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

function Title({ run, id }: { run?: EvalRun; id: string }) {
  return (
    <>
      {run?.suite && (
        <>
          <span className="ev-hs mono">{run.suite}</span>
          <Icon name="chevr" size={12} className="ev-hsep" />
        </>
      )}
      <span className="mono">{id}</span>
    </>
  );
}

export function RunPage({ id, openCase }: { id: string; openCase?: string }) {
  const runAnswer = useApi<EvalRun>(`/admin/v1/eval/runs/${encodeURIComponent(id)}`);
  const diff = useApi<RunDiff>(runAnswer.data ? `/admin/v1/eval/runs/${encodeURIComponent(id)}/diff` : null);
  const run = runAnswer.data;
  // A run with a baseline has a gate; an imported one never decides it.
  const gated = !!run?.baseline && run.kind !== 'import';
  const gate = useApi<GateDecision>(gated ? `/admin/v1/eval/runs/${encodeURIComponent(id)}/gate` : null);
  const imp = run && importOf(run);

  let body;
  if (runAnswer.error instanceof ApiError && runAnswer.error.status === 404) {
    body = <EmptyState title={`No run ${id}`} action={<a className="link" href="#/evals">All evals</a>} />;
  } else if (runAnswer.error) {
    body = <ErrorState error={runAnswer.error} onRetry={runAnswer.reload} />;
  } else if (run) {
    body = (
      <div className="content ev-content">
        <Facts run={run} />
        {imp && (
          <p className="ev-imp">
            {`Imported from ${imp.format} (${imp.source}). Imported runs show in history and never decide a gate.`}
          </p>
        )}
        <Candidates run={run} />
        {gate.data && <Gate gate={gate.data} />}
        <Diff run={run} diff={diff} />
        <Cases run={run} diffs={diff.data?.diffs ?? run.summary?.diffs ?? []} openCase={openCase} />
      </div>
    );
  }

  return (
    <div className="ev-page">
      <PageHeader
        icon="eval"
        crumbs={CRUMBS}
        title={<Title run={run} id={id} />}
        actions={run && <RunState run={run} />}
      />
      <div className="scroll">{body}</div>
      {run && openCase && <CasePanel key={openCase} run={run} gate={gate.data} caseId={openCase} onClose={() => navigate(runHref(id))} />}
    </div>
  );
}
