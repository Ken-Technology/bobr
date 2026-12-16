// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One case of a run, opened in place under its row (or above the table when the list leaves it out): its input
// and expected answer, a trace case's steps, each candidate's answer side by side with its checks marked passed
// or failed, then why the judge scored it so, labelled with the judge. A link opens the trace while it is kept.
// Case text, answers and reasons are only ever React text, never markup; a 403 on a held-out case shows only
// that it is held out.
import type { ReactElement } from 'react';
import { ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { duration, money } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { EmptyState, ErrorState, Pill, Status } from '../../ui/kit';
import { Transcript } from '../../ui/Transcript';
import { ValueRows } from '../../ui/ValueRows';
import { type CaseExplain, candidatesOf, decidedText, type EvalResult, type EvalRunDetail, fmtScore, type GateDecision, recorded, type Score } from './evals';

type Part = components['schemas']['ContentPart'];
type Message = components['schemas']['Message'];

const SOURCE_TONE = { code: 'neutral', judge: 'violet', human: 'green', feedback: 'amber', imported: 'outline' } as const;
// Stored values in words, as KIND_WORDS words a run's kind: a result's status and state, a check's source.
const STATUS_WORDS: Record<string, string> = { ok: 'Answered', error: 'Failed', reused: 'Reused from an earlier run', skipped: 'Skipped' };
const STATE_WORDS: Record<string, string> = { scored: 'Scored', unscored: 'Not scored' };
const SOURCE_WORDS: Record<string, string> = { code: 'Code', judge: 'Judge', human: 'Person', feedback: 'Feedback', imported: 'Imported' };
// resultWords is a result's status: "Answered", or a failure with its kind, "Failed: rate limit".
const resultWords = (r: EvalResult) => {
  const s = STATUS_WORDS[r.status] ?? r.status;
  return r.error_kind ? `${s}: ${r.error_kind.replace(/_/g, ' ')}` : s;
};

// partsText is the text parts as they are, and any other part as [type].
function partsText(parts: Part[] | undefined): string {
  return (parts ?? []).map((p) => (p.type === 'text' ? p.text ?? '' : `[${p.type}]`)).join('\n');
}

function Input({ system, messages }: { system?: Part[]; messages: Message[] }) {
  const turns = [...(system?.length ? [{ role: 'system', text: partsText(system) }] : []), ...messages.map((m) => ({
    role: m.role,
    text: [partsText(m.content), ...(m.tool_calls ?? []).map((t) => `[tool call ${t.name}]`)].filter(Boolean).join('\n'),
  }))];
  return (
    <section className="ev-sec">
      <h3>Input</h3>
      <div className="ev-box">
        {turns.length ? turns.map((t, i) => (
          <div key={i} className="ev-turn">
            <span className="ev-role">{t.role}</span>
            <div className="ev-text">{t.text}</div>
          </div>
        )) : <div className="ev-turn muted">No messages</div>}
      </div>
    </section>
  );
}

function Expected({ value }: { value: unknown }) {
  return (
    <section className="ev-sec ev-expected">
      <h3>Expected</h3>
      <div className="ev-box">
        {typeof value === 'string' ? <div className="ev-text ev-pad">{value}</div> : <div className="ev-pad"><ValueRows value={value} /></div>}
      </div>
    </section>
  );
}

type Mark = 'pass' | 'fail' | 'none';

// scoreMark is whether a check passed: a score at least item_pass passes, a lower one fails. A grader error, an
// unscored check and a pairwise judge's preference (which compares two answers) are neither.
function scoreMark(s: Score, itemPass: number, pairwise: ReadonlySet<string>): Mark {
  if (s.state !== 'scored' || s.value === null || s.value === undefined || pairwise.has(s.name)) return 'none';
  return s.value >= itemPass ? 'pass' : 'fail';
}

// ScoreLine is one check of an answer: its mark, name, criterion, source, state, choice and value. A judge's
// scored reason is left to Why; a grader error's reason and any other source's stay under the line.
function ScoreLine({ s, mark }: { s: Score; mark: Mark }) {
  return (
    <li className="ev-sc">
      <div className="ev-sch">
        {mark === 'pass' && <span className="cs-mk ok" role="img" aria-label="Passed">✓</span>}
        {mark === 'fail' && <span className="cs-mk fail" role="img" aria-label="Failed">✗</span>}
        {mark === 'none' && <span className="cs-mk" aria-hidden="true" />}
        <b>{s.name}</b>
        {s.criterion && <span className="muted">{s.criterion}</span>}
        <Pill tone={SOURCE_TONE[s.source] ?? 'outline'}>{SOURCE_WORDS[s.source] ?? s.source}</Pill>
        {s.state === 'grader_error' ? <Status tone="warn">grader error</Status> : s.state !== 'scored' && <span className="muted">{STATE_WORDS[s.state] ?? s.state}</span>}
        {s.choice && <span className="mono">{s.choice}</span>}
        {s.value !== null && s.value !== undefined && <span className="mono">{fmtScore(s.value)}</span>}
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
              <span>{`${s.judge ?? s.name}${s.judge_version ? ` v${s.judge_version}` : ''}`}</span>
              {s.criterion && <span>{s.criterion}</span>}
              {s.choice && <span className="mono">{s.choice}</span>}
              {s.judge_model_version ? <span>{`model v${s.judge_model_version}`}</span> : null}
            </div>
            <div className="ev-text ev-reason">{s.reason}</div>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Output({ r, run, gate, itemPass, pairwise }: { r: EvalResult; run: EvalRunDetail; gate?: GateDecision; itemPass: number; pairwise: ReadonlySet<string> }) {
  const imported = run.kind === 'import';
  const text = r.output ? [partsText(r.output.content), ...(r.output.tool_calls ?? []).map((t) => `[tool call ${t.name}]`)].filter(Boolean).join('\n') : undefined;
  const scores = r.scores ?? [];
  return (
    <div className="ev-out">
      {r.repeat > 0 && <div className="ev-rep muted">{`Repeat ${r.repeat}`}</div>}
      <div className="ev-box">
        {text === undefined ? <div className="ev-pad muted">Output not stored</div> : <div className="ev-text ev-pad">{text}</div>}
      </div>
      <div className="ev-of">
        <span>{resultWords(r)}</span>
        <span>{`score ${fmtScore(r.score)}`}</span>
        {r.state === 'grader_error' ? <Status tone="warn">grader error</Status> : r.state && <span>{STATE_WORDS[r.state] ?? r.state}</span>}
        {r.decided_by && <span>{decidedText(run, r.decided_by, gate)}</span>}
        {recorded(r.cost_usd, imported) && <span>{money(r.cost_usd)}</span>}
        {recorded(r.latency_ms, imported) && <span>{duration(r.latency_ms)}</span>}
      </div>
      {scores.length > 0 && (
        <ul className="cs-checks" aria-label="Checks">
          {scores.map((s) => <ScoreLine key={s.id || `${s.name} ${s.criterion ?? ''}`} s={s} mark={scoreMark(s, itemPass, pairwise)} />)}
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

function Explain({ run, gate, data }: { run: EvalRunDetail; gate?: GateDecision; data: CaseExplain }) {
  const known = candidatesOf(run);
  const cands = [...known.filter((c) => data.results.some((r) => r.candidate === c)), ...new Set(data.results.map((r) => r.candidate).filter((c) => !known.includes(c)))];
  const c = data.case;
  const traceId = c?.meta?.trace_id || data.results.find((r) => r.trace_id)?.trace_id;
  const itemPass = run.tested?.item_pass ?? (run.specs.suite?.item_pass || 0.5);
  const pairwise = new Set((run.specs.suite?.scorers ?? []).filter((s) => s.type === 'pairwise').map((s) => s.name));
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
          {cands.map((cand) => (
            <div key={cand} className="ev-col">
              <div className="ev-colh mono">{cand}</div>
              {data.results.filter((r) => r.candidate === cand).sort((a, b) => a.repeat - b.repeat)
                .map((r) => <Output key={r.id} r={r} run={run} gate={gate} itemPass={itemPass} pairwise={pairwise} />)}
            </div>
          ))}
        </div>
      </section>
    </>
  );
}

// CaseDetail is one case opened in place: it reads the case's results with their answers and scores.
export function CaseDetail({ run, caseId, gate }: { run: EvalRunDetail; caseId: string; gate?: GateDecision }): ReactElement {
  const { data, error, reload } = useApi<CaseExplain>(`/admin/v1/eval/runs/${encodeURIComponent(run.id)}/results/${encodeURIComponent(caseId)}`);
  let body = null;
  if (error instanceof ApiError && error.status === 403) {
    body = <p className="ev-held">This is a held-out case. Its detail is for people signed in and admin keys.</p>;
  } else if (error instanceof ApiError && error.status === 404) {
    body = <EmptyState title={`No result for case ${caseId} in this run`} />;
  } else if (error) {
    body = <ErrorState error={error} onRetry={reload} />;
  } else if (data) {
    body = <Explain run={run} gate={gate} data={data} />;
  }
  return <section className="cs-detail" aria-label={`Case ${caseId}`}>{body}</section>;
}
