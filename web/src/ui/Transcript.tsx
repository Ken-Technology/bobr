// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Transcript draws a trace or a session as an eval reads it: the input, a session's turns, the steps below
// the root as indented rows that open their input and output text, and the final output. It notes the steps
// left out and the text cut to fit. Every text is React text, never markup.
import { type CSSProperties, useState } from 'react';
import type { components } from '../api/schema';
import { oneCost } from '../lib/format';
import { TYPE_ICON } from '../screens/traces/traces';
import { Icon, Status } from './kit';
import './transcript.css';

type TraceTranscript = components['schemas']['TraceTranscript'];
type Step = components['schemas']['TranscriptStep'];

const tone = (status: string) => (status === 'error' ? 'fail' : status === 'ok' ? 'ok' : 'none');
const time = (ms: number) => (ms >= 1000 ? `${(ms / 1000).toFixed(1)} s` : `${ms} ms`);

function Text({ label, text }: { label: string; text?: string }) {
  return (
    <div className="tr-text">
      <small>{label}</small>
      {text ? <pre>{text}</pre> : <p className="muted">No text</p>}
    </div>
  );
}

function StepRow({ step }: { step: Step }) {
  const [open, setOpen] = useState(false);
  return (
    <li className="tr-step" style={{ '--tr-depth': Math.max(step.depth - 1, 0) } as CSSProperties}>
      <button type="button" className="tr-row" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className="tr-type" title={step.type}>
          <Icon name={TYPE_ICON[step.type as keyof typeof TYPE_ICON] ?? 'hist'} size={14} />
          {step.type}
        </span>
        <span className="tr-name">{step.name}</span>
        <Status tone={tone(step.status)}>{step.status}</Status>
        {step.error_type && <span className="mono tr-err">{step.error_type}</span>}
        <span className="tr-num">{time(step.latency_ms)}</span>
        {step.cost_usd > 0 && <span className="tr-num">{oneCost(step.cost_usd)}</span>}
      </button>
      {open && (
        <div className="tr-io">
          <Text label="Input" text={step.input} />
          <Text label="Output" text={step.output} />
        </div>
      )}
    </li>
  );
}

export function Transcript({ transcript: tr }: { transcript: TraceTranscript }) {
  const dropped = tr.steps_dropped ?? 0;
  return (
    <div className="tr">
      <section className="tr-sec">
        <h4>Input</h4>
        {tr.input ? <pre className="tr-pre">{tr.input}</pre> : <p className="muted">No text</p>}
      </section>
      {!!tr.turns?.length && (
        <section className="tr-sec">
          <h4>Turns</h4>
          <ol className="tr-turns">
            {tr.turns.map((t, i) => (
              <li key={`${t.trace_id}:${i}`} className="tr-turn">
                <div className="tr-th"><b>{`Turn ${i + 1}`}</b><Status tone={tone(t.status)}>{t.status}</Status></div>
                <p><span className="muted">User: </span>{t.input || <span className="muted">No text</span>}</p>
                <p><span className="muted">Agent: </span>{t.output || <span className="muted">No text</span>}</p>
              </li>
            ))}
          </ol>
        </section>
      )}
      <section className="tr-sec">
        <h4>Steps</h4>
        {tr.steps.length ? (
          <ul className="tr-steps" aria-label="Steps">
            {tr.steps.map((s, i) => <StepRow key={`${s.span_id}:${i}`} step={s} />)}
          </ul>
        ) : <p className="muted">No steps</p>}
        {dropped > 0 && <p className="tr-note">{`${dropped} steps left out`}</p>}
        {tr.truncated && <p className="tr-note">Some text was cut to fit</p>}
      </section>
      <section className="tr-sec">
        <h4>Final output</h4>
        {tr.output ? <pre className="tr-pre">{tr.output}</pre> : <p className="muted">No text</p>}
      </section>
    </div>
  );
}
