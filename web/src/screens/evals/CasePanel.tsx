// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One case of a run at ?case=<id>: its input, a trace case's steps and expected answer, each candidate's
// output side by side, and every score with its reason, with a link to the trace while it is kept. Case
// text, outputs and reasons are only ever React text, never markup; a 403 on a held-out case shows only
// that it is held out.
import { ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { duration, money } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { EmptyState, ErrorState, Panel, Pill, Status } from '../../ui/kit';
import { Transcript } from '../../ui/Transcript';
import { type CaseExplain, candidatesOf, decidedText, type EvalResult, type EvalRun, fmtScore, type GateDecision, recorded, type Score } from './evals';

type Part = components['schemas']['ContentPart'];
type Message = components['schemas']['Message'];

const SOURCE_TONE = { code: 'neutral', judge: 'violet', human: 'green', feedback: 'amber', imported: 'outline' } as const;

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
        {typeof value === 'string' ? <div className="ev-text ev-pad">{value}</div> : <pre className="ev-text ev-pad">{JSON.stringify(value, null, 2)}</pre>}
      </div>
    </section>
  );
}

function ScoreLine({ s }: { s: Score }) {
  return (
    <div className="ev-sc">
      <div className="ev-sch">
        <b>{s.name}</b>
        {s.criterion && <span className="muted">{s.criterion}</span>}
        <Pill tone={SOURCE_TONE[s.source] ?? 'outline'}>{s.source}</Pill>
        {s.state === 'grader_error' ? <Status tone="warn">grader error</Status> : <span className="muted">{s.state}</span>}
        {s.choice && <span className="mono">{s.choice}</span>}
        {s.value !== null && s.value !== undefined && <span className="mono">{fmtScore(s.value)}</span>}
      </div>
      {s.reason && <div className="ev-text ev-reason">{s.reason}</div>}
      {s.judge && (
        <div className="ev-judge muted">
          <span>{`${s.judge} v${s.judge_version ?? '-'}`}</span>
          {s.judge_model_version ? <span>{`model v${s.judge_model_version}`}</span> : null}
        </div>
      )}
    </div>
  );
}

function Output({ r, run, gate }: { r: EvalResult; run: EvalRun; gate?: GateDecision }) {
  const imported = run.kind === 'import';
  const text = r.output ? [partsText(r.output.content), ...(r.output.tool_calls ?? []).map((t) => `[tool call ${t.name}]`)].filter(Boolean).join('\n') : undefined;
  return (
    <div className="ev-out">
      {r.repeat > 0 && <div className="ev-rep muted">{`Repeat ${r.repeat}`}</div>}
      <div className="ev-box">
        {text === undefined ? <div className="ev-pad muted">Output not stored</div> : <div className="ev-text ev-pad">{text}</div>}
      </div>
      <div className="ev-of">
        <span>{r.error_kind ? `${r.status}: ${r.error_kind}` : r.status}</span>
        <span>{`score ${fmtScore(r.score)}`}</span>
        {r.state === 'grader_error' ? <Status tone="warn">grader error</Status> : r.state && <span>{r.state}</span>}
        {r.decided_by && <span>{decidedText(run, r.decided_by, gate)}</span>}
        {recorded(r.cost_usd, imported) && <span>{money(r.cost_usd)}</span>}
        {recorded(r.latency_ms, imported) && <span>{duration(r.latency_ms)}</span>}
      </div>
      {(r.scores ?? []).map((s) => <ScoreLine key={s.id || `${s.name} ${s.criterion ?? ''}`} s={s} />)}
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

function Explain({ run, gate, data }: { run: EvalRun; gate?: GateDecision; data: CaseExplain }) {
  const known = candidatesOf(run);
  const cands = [...known.filter((c) => data.results.some((r) => r.candidate === c)), ...new Set(data.results.map((r) => r.candidate).filter((c) => !known.includes(c)))];
  const c = data.case;
  const traceId = c?.meta?.trace_id || data.results.find((r) => r.trace_id)?.trace_id;
  return (
    <>
      {traceId && <TraceLink id={traceId} />}
      {run.dataset && c && <Input system={c.input?.system} messages={c.input?.messages ?? []} />}
      {c?.trace && <section className="ev-sec"><h3>Steps</h3><Transcript transcript={c.trace} /></section>}
      {run.dataset && c && c.expected !== undefined && c.expected !== null && <Expected value={c.expected} />}
      <section className="ev-sec">
        <h3>Outputs</h3>
        <div className="ev-outs">
          {cands.map((cand) => (
            <div key={cand} className="ev-col">
              <div className="ev-colh mono">{cand}</div>
              {data.results.filter((r) => r.candidate === cand).sort((a, b) => a.repeat - b.repeat).map((r) => <Output key={r.id} r={r} run={run} gate={gate} />)}
            </div>
          ))}
        </div>
      </section>
    </>
  );
}

export function CasePanel({ run, gate, caseId, onClose }: { run: EvalRun; gate?: GateDecision; caseId: string; onClose(): void }) {
  const { data, error, reload } = useApi<CaseExplain>(`/admin/v1/eval/runs/${encodeURIComponent(run.id)}/results/${encodeURIComponent(caseId)}`);
  let body;
  if (error instanceof ApiError && error.status === 403) {
    body = <p className="ev-held">This is a held-out case. Its detail is for people signed in and admin keys.</p>;
  } else if (error instanceof ApiError && error.status === 404) {
    body = <EmptyState title={`No result for case ${caseId} in this run`} />;
  } else if (error) {
    body = <ErrorState error={error} onRetry={reload} />;
  } else if (data) {
    body = <Explain run={run} gate={gate} data={data} />;
  }
  return (
    <Panel className="ev-panel" title={`Case ${caseId}`} onClose={onClose}>
      {body}
    </Panel>
  );
}
