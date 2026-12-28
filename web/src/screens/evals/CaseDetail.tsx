// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One case of a run, opened in place under its row (or above the table when the list leaves it out): its input
// and expected answer, a trace case's steps, each candidate's answer side by side with its checks marked passed
// or failed, then why the judge scored it so, labelled with the judge. A link opens the trace while it is kept.
// Each side says its verdict once, at the head of its column, and it is the one its row shows: the same answer
// of the cases route when the row is on the page (answers), else the same field read from the side's one result
// (measure: the code checks' score while no judge counts, else the full score). A check that is shown and not
// counted says so in words and carries no pass or fail mark, so nothing under the head contradicts it. Answers
// and reasons are sentences, in the text face; the code face is for ids.
// A message of the case and each answer is the kit's message card (ui/MessageCard.tsx), as a step's input and
// output are on the trace page; a state is the kit's status mark with the kit's word (ui/status.ts). Case text,
// answers and reasons are only ever React text, never markup; a 403 on a held-out case shows only that it is
// held out. What an answer cost and how long it took are the kit's measure chips, and a judge, where a line
// names one, is the kit's tag for a judge: the shape it has in a list's cell, a link to its page.
import { type ReactElement, useEffect, useRef } from 'react';
import { ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { costDecimals, NONE } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { Chip, CostChip, DurationChip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import { Button, EmptyState, ErrorState } from '../../ui/kit';
import { MessageCard } from '../../ui/MessageCard';
import { StatusMark } from '../../ui/StatusIcon';
import { statusOf } from '../../ui/status';
import { Transcript } from '../../ui/Transcript';
import { ValueRows } from '../../ui/ValueRows';
import {
  type CaseAnswer, type CaseExplain, candidatesOf, decidedBy, type EvalResult, type EvalRunDetail, fmtScore, type GateDecision, recorded,
  type RunCasePage, type Score,
} from './evals';
import { headlineVerdict } from './verdicts';

type Measure = NonNullable<RunCasePage['measure']>;

// AnswerMark is one side's verdict on a case as the kit's mark: its error with the kind in words, that nothing
// scored it, or the passed or failed mark before its score. A case's row and its opened panel both draw it.
export function AnswerMark({ a }: { a: Pick<CaseAnswer, 'status' | 'score' | 'passed' | 'error'> }): ReactElement {
  if (a.status === 'error') {
    return <StatusMark value="error" word size={14} label={a.error ? `${statusOf('error').word}: ${a.error.replace(/_/g, ' ')}` : undefined} />;
  }
  if (a.score === null || a.score === undefined) return <StatusMark tone="warn" word="No score" size={14} />;
  return (
    <span className="cs-n">
      <StatusMark value={a.passed ? 'passed' : 'failed'} size={14} />
      <b>{fmtScore(a.score)}</b>
    </span>
  );
}

// scoreOn is the score of one result that a case's pass or fail reads: the code checks' while no judge counts,
// else the full score once it is scored.
function scoreOn(r: EvalResult, measure: Measure): number | null {
  if (r.status === 'error' || r.status === 'skipped') return null;
  if (measure === 'code_score') return r.code_score ?? null;
  return r.state === 'scored' ? r.score ?? null : null;
}

// sideAnswer is a side's verdict for a case the list does not hold, read from the field its row would read. One
// result has one score to read; a side with repeats has no row to say their mean, so each repeat says its own.
function sideAnswer(rs: EvalResult[], measure: Measure, itemPass: number): Pick<CaseAnswer, 'status' | 'score' | 'passed' | 'error'> | undefined {
  if (rs.length !== 1) return undefined;
  const [r] = rs;
  const score = scoreOn(r, measure);
  return { status: r.status, score, passed: score === null ? null : score >= itemPass, error: r.error_kind };
}

type Part = components['schemas']['ContentPart'];
type Message = components['schemas']['Message'];

// A check's source in words: where its score came from. It is a kind and no state, so it is a neutral chip.
const SOURCE_WORDS: Record<string, string> = { code: 'Code', judge: 'Judge', human: 'Person', feedback: 'Feedback', imported: 'Imported' };

// ResultState is what a result's status adds to its side's verdict: a failure as the kit's mark and word with its
// kind, "Error: rate limit", and a skipped or reused answer in plain words. An answer that came back says
// nothing here: its verdict is at the head of its column.
function ResultState({ r }: { r: EvalResult }) {
  if (r.status === 'ok') return null;
  if (r.status !== 'error') return <span>{statusOf(r.status).word}</span>;
  const kind = r.error_kind?.replace(/_/g, ' ');
  return <StatusMark value={r.status} word size={14} label={kind ? `${statusOf(r.status).word}: ${kind}` : undefined} />;
}

// partsText is the text parts as they are, and any other part as [type].
function partsText(parts: Part[] | undefined): string {
  return (parts ?? []).map((p) => (p.type === 'text' ? p.text ?? '' : `[${p.type}]`)).join('\n');
}

// callsOf is a message's tool calls as the rows its card draws under its text; undefined with none.
function callsOf(calls: Message['tool_calls']): Record<string, unknown> | undefined {
  return calls?.length ? { tool_calls: calls } : undefined;
}

function Input({ system, messages }: { system?: Part[]; messages: Message[] }) {
  const some = Boolean(system?.length) || messages.length > 0;
  return (
    <section className="ev-sec">
      <h3>Input</h3>
      {some ? (
        <div className="ev-msgs">
          {system?.length ? <MessageCard role="system" text={partsText(system)} /> : null}
          {messages.map((m, i) => <MessageCard key={i} role={m.role} text={partsText(m.content)} extra={callsOf(m.tool_calls)} />)}
        </div>
      ) : <p className="ev-box muted">No messages</p>}
    </section>
  );
}

// Expected is what the case expects: text as the answer it is, an assistant's message; any other value as rows of
// its keys and values in a card of the same look, never as JSON.
function Expected({ value }: { value: unknown }) {
  return (
    <section className="ev-sec ev-expected">
      <h3>Expected</h3>
      {typeof value === 'string' ? <MessageCard role="assistant" text={value} /> : <div className="ev-box"><ValueRows value={value} /></div>}
    </section>
  );
}

type Mark = 'passed' | 'failed' | 'none';
// CheckMark is a check's mark, and whether the check counts for its side's verdict.
interface CheckMark { mark: Mark; counted: boolean }

// scoreMark is whether a check passed: a score at least item_pass passes, a lower one fails. A grader error, an
// unscored check and a pairwise judge's preference (which compares two answers) are neither. counted is false for
// a judge's check while the code checks alone count (measure): it is shown, with the mark of what it said, and
// does not count for the side's verdict.
function scoreMark(s: Score, itemPass: number, pairwise: ReadonlySet<string>, measure: Measure): CheckMark {
  if (s.state !== 'scored' || s.value === null || s.value === undefined || pairwise.has(s.name)) return { mark: 'none', counted: true };
  return { mark: s.value >= itemPass ? 'passed' : 'failed', counted: !(measure === 'code_score' && s.source === 'judge') };
}

// ScoreLine is one check of an answer: its mark, name, criterion (when it has another name than the check),
// source, state, choice and value, then "Not counted" for a check that does not count. Every check that passed or
// failed has its mark first, at one indent, so a judge's "no" is told from its "yes" as a code check's is; the mark
// of one that does not count is named so ("Failed, not counted"). A judge's scored reason is left to Why; a grader
// error's reason and any other source's stay under the line.
function ScoreLine({ s, mark, counted }: { s: Score } & CheckMark) {
  return (
    <li className="ev-sc">
      <div className="ev-sch">
        {mark === 'none'
          ? <span className="cs-mk" aria-hidden="true" />
          : <StatusMark value={mark} size={14} label={counted ? undefined : `${statusOf(mark).word}, not counted`} />}
        <b>{s.name}</b>
        {s.criterion && s.criterion !== s.name && <span className="muted">{s.criterion}</span>}
        <Chip size="sm">{SOURCE_WORDS[s.source] ?? s.source}</Chip>
        {s.state === 'grader_error' ? <StatusMark value="grader_error" word size={14} /> : s.state !== 'scored' && <span className="muted">{statusOf(s.state).word}</span>}
        {s.choice && <span>{s.choice}</span>}
        {s.value !== null && s.value !== undefined && <span className="cs-num">{fmtScore(s.value)}</span>}
        {!counted && <span className="muted">Not counted</span>}
      </div>
      {s.reason && (s.source !== 'judge' || s.state !== 'scored') && <div className="ev-text ev-reason">{s.reason}</div>}
    </li>
  );
}

// Why is the judges' reasons for one answer, after its checks: each labelled with the judge and its version, the
// criterion, the choice and the judge model's version.
function Why({ scores }: { scores: Score[] }) {
  const why = scores.filter((s) => s.source === 'judge' && s.state === 'scored' && s.reason);
  if (!why.length) return null;
  return (
    <div className="cs-why">
      <h4>Why the judge scored it this way</h4>
      <ul>
        {why.map((s) => (
          <li key={s.id || `${s.name} ${s.criterion ?? ''}`}>
            <div className="ev-judge muted">
              {s.judge
                ? <EntityLink kind="judge" name={s.judge} variant="tag" className="sm" version={s.judge_version || undefined} />
                : <span>{`${s.name}${s.judge_version ? ` v${s.judge_version}` : ''}`}</span>}
              {s.criterion && s.criterion !== s.name && s.criterion !== s.judge && <span>{s.criterion}</span>}
              {s.choice && <span>{s.choice}</span>}
              {s.judge_model_version ? <span>{`model v${s.judge_model_version}`}</span> : null}
            </div>
            <div className="ev-text ev-reason">{s.reason}</div>
          </li>
        ))}
      </ul>
    </div>
  );
}

// DecidedBy is who settled an answer's score: "scored by" and the judge as its tag, or "decided by" and the
// check's name, then what the gate says of the judge when it leaves it out.
function DecidedBy({ run, name, gate }: { run: EvalRunDetail; name: string; gate?: GateDecision }) {
  const d = decidedBy(run, name, gate);
  return (
    <span className="ev-by">
      {d.verb}{' '}
      {d.judge ? <EntityLink kind="judge" name={d.judge} variant="tag" className="sm">{d.name}</EntityLink> : d.name}
      {d.note && ` (${d.note})`}
    </span>
  );
}

// Output is one answer of a side: the answer, a line of what its verdict does not say (a failure, a repeat's own
// score, a state that is not scored, the judges' score while it does not count, who decided it, its cost and
// time), its checks and the judges' reasons. own is set for a side with repeats: each then says its own score.
// digits is the decimals the costs of the case's answers share, so the sides read against each other.
function Output({ r, run, gate, itemPass, pairwise, measure, own, digits }: {
  r: EvalResult; run: EvalRunDetail; gate?: GateDecision; itemPass: number; pairwise: ReadonlySet<string>; measure: Measure; own: boolean; digits: number;
}) {
  const imported = run.kind === 'import';
  const scores = r.scores ?? [];
  const mine = scoreOn(r, measure);
  // While the code checks alone count, the score the judges gave is shown beside who gave it, as not counted.
  const aside = measure === 'code_score' && r.state === 'scored' && r.score !== null && r.score !== undefined;
  return (
    <div className="ev-out">
      {r.repeat > 0 && <div className="ev-rep muted">{`Repeat ${r.repeat}`}</div>}
      {r.output
        ? <MessageCard role="assistant" text={partsText(r.output.content)} extra={callsOf(r.output.tool_calls)} />
        : <p className="ev-box muted">Output not stored</p>}
      <div className="ev-of">
        <ResultState r={r} />
        {own && r.status !== 'error' && <span>{`score ${mine === null ? NONE : fmtScore(mine)}`}</span>}
        {r.state === 'grader_error' ? <StatusMark value="grader_error" word size={14} /> : r.state && r.state !== 'scored' && <span>{statusOf(r.state).word}</span>}
        {aside && <span>{`Score with the ${scores.filter((s) => s.source === 'judge').length > 1 ? 'judges' : 'judge'} ${fmtScore(r.score)}, not counted`}</span>}
        {r.decided_by && <DecidedBy run={run} name={r.decided_by} gate={gate} />}
        {r.gen_call_id && <a className="link" href={href('calls', r.gen_call_id)}>Open call</a>}
        {(recorded(r.cost_usd, imported) || recorded(r.latency_ms, imported)) && (
          <span className="ev-ms">
            {recorded(r.cost_usd, imported) && <CostChip usd={r.cost_usd} size="sm" digits={digits} />}
            {recorded(r.latency_ms, imported) && <DurationChip ms={r.latency_ms} size="sm" />}
          </span>
        )}
      </div>
      {scores.length > 0 && (
        <ul className="cs-checks" aria-label="Checks">
          {scores.map((s) => <ScoreLine key={s.id || `${s.name} ${s.criterion ?? ''}`} s={s} {...scoreMark(s, itemPass, pairwise, measure)} />)}
        </ul>
      )}
      <Why scores={scores} />
    </div>
  );
}

// TraceLink opens the case's trace while the trace list still holds it.
function TraceLink({ id }: { id: string }) {
  const { data } = useApi<components['schemas']['TraceList']>('/admin/v1/traces', { q: `trace_id:${id}`, limit: 1 });
  if (!data) return null;
  return data.traces.some((t) => t.trace_id === id)
    ? <p><a className="link" href={href('traces', 't', id)}>Open trace</a></p>
    : <p className="muted">Trace no longer kept</p>;
}

function Explain({ run, gate, data, answers, measure }: {
  run: EvalRunDetail; gate?: GateDecision; data: CaseExplain; answers?: CaseAnswer[]; measure: Measure;
}) {
  const known = candidatesOf(run);
  const cands = [...known.filter((c) => data.results.some((r) => r.candidate === c)), ...new Set(data.results.map((r) => r.candidate).filter((c) => !known.includes(c)))];
  const c = data.case;
  const traceId = c?.meta?.trace_id || data.results.find((r) => r.trace_id)?.trace_id;
  const itemPass = run.tested?.item_pass ?? (run.specs.suite?.item_pass || 0.5);
  const pairwise = new Set((run.specs.suite?.scorers ?? []).filter((s) => s.type === 'pairwise').map((s) => s.name));
  // What the answers cost share one precision (costDecimals over the costs the run recorded).
  const digits = costDecimals(data.results.filter((r) => recorded(r.cost_usd, run.kind === 'import')).map((r) => r.cost_usd));
  const input = run.dataset && c ? <Input system={c.input?.system} messages={c.input?.messages ?? []} /> : null;
  const expected = run.dataset && c && c.expected !== undefined && c.expected !== null ? <Expected value={c.expected} /> : null;
  return (
    <>
      {traceId && <TraceLink id={traceId} />}
      {(input || expected) && <div className="cs-msg">{input}{expected}</div>}
      {c?.trace && <section className="ev-sec"><h3>Steps</h3><Transcript transcript={c.trace} /></section>}
      <section className="ev-sec">
        <h3>Answers</h3>
        <div className="ev-outs">
          {cands.map((cand) => {
            const rs = data.results.filter((r) => r.candidate === cand).sort((a, b) => a.repeat - b.repeat);
            // The side's verdict is its row's own answer when the row is on the page, so the two never differ.
            const verdict = answers?.find((a) => a.candidate === cand) ?? sideAnswer(rs, measure, itemPass);
            return (
              <div key={cand} className="ev-col">
                <div className="ev-colh">
                  <span className="ev-cand" title={cand}>{cand}</span>
                  {verdict && <AnswerMark a={verdict} />}
                  {verdict && measure === 'code_score' && verdict.status !== 'error' && <span className="muted">on the code checks</span>}
                </div>
                {rs.map((r) => <Output key={r.id} r={r} run={run} gate={gate} itemPass={itemPass} pairwise={pairwise} measure={measure} own={rs.length > 1} digits={digits} />)}
              </div>
            );
          })}
        </div>
      </section>
    </>
  );
}

// CaseDetail is one case opened in place: it reads the case's results with their answers and scores. answers are
// the case's answers as its row shows them, and measure the score the cases' page says they pass and fail on; a
// case opened with neither reads the measure the run's verdict read.
export function CaseDetail({ run, caseId, gate, answers, measure }: {
  run: EvalRunDetail; caseId: string; gate?: GateDecision; answers?: CaseAnswer[]; measure?: RunCasePage['measure'];
}): ReactElement {
  const path = `/admin/v1/eval/runs/${encodeURIComponent(run.id)}/results/${encodeURIComponent(caseId)}`;
  const { data, error, reload } = useApi<CaseExplain>(path);
  // While a run is going its rows are read again and again, and the head of each side says its row's answer: when
  // an answer of the row changes, the body is read again too, so the checks under a verdict are the ones it came
  // from. The body it has stays until the new one comes. Another case is read by its own address, once.
  const row = JSON.stringify(answers ?? null);
  const read = useRef({ path, row });
  useEffect(() => {
    const was = read.current;
    read.current = { path, row };
    if (was.path === path && was.row !== row) reload();
  }, [path, row, reload]);
  let body = null;
  if (error instanceof ApiError && error.status === 403) {
    body = <p className="ev-held">This is a held-out case. Its detail is for people signed in and admin keys.</p>;
  } else if (error instanceof ApiError && error.status === 404) {
    body = (
      <EmptyState title={`No result for case ${caseId} in this run`} action={<Button size="sm" href={href('evals', 'runs', run.id)}>All its cases</Button>}>
        The run did not test a case of this id.
      </EmptyState>
    );
  } else if (error) {
    body = <ErrorState error={error} onRetry={reload} />;
  } else if (data) {
    const on: Measure = measure ?? (headlineVerdict(run.verdicts)?.measure === 'code_score' ? 'code_score' : 'score');
    body = <Explain run={run} gate={gate} data={data} answers={answers} measure={on} />;
  }
  return <section className="cs-detail" aria-label={`Case ${caseId}`}>{body}</section>;
}
