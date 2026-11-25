// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TraceView draws one trace's spans as a tree; TraceOpen opens a trace by its id.
import { type CSSProperties, type FormEvent, useEffect, useState } from 'react';
import { count, duration } from '../../lib/format';
import { href, navigate } from '../../shell/route';
import { Button, EmptyState, ErrorState, Field, PageHeader, Pill, Status } from '../../ui/kit';
import { getTrace, type TraceDetail, TRACE_ID, treeRows } from './traces';
import './traces.css';

const TONE = { ok: 'ok', error: 'fail', unset: 'none' } as const;
const CRUMBS = [{ label: 'Traces', href: '#/traces' }];

export function TraceView({ traceId }: { traceId: string }) {
  const [answer, setAnswer] = useState<{ id: string; tick: number; data?: TraceDetail; error?: unknown }>();
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let live = true;
    getTrace(traceId).then(
      (data) => live && setAnswer({ id: traceId, tick, data }),
      (error: unknown) => live && setAnswer({ id: traceId, tick, error }),
    );
    return () => {
      live = false;
    };
  }, [traceId, tick]);
  const current = answer?.id === traceId && answer.tick === tick ? answer : undefined;
  const trace = current?.data?.trace;

  let body;
  if (current?.error) {
    body = <ErrorState error={current.error} onRetry={() => setTick((t) => t + 1)} />;
  } else if (!current?.data) {
    body = <div className="tv-wait" aria-busy="true" aria-label="Loading" />;
  } else if (!current.data.spans.length) {
    body = <EmptyState title="This trace has no spans." />;
  } else {
    body = (
      <ul className="tv-tree" aria-label="Spans">
        {treeRows(current.data.spans).map(({ span, depth }) => (
          <li
            key={span.span_id}
            className={span.status === 'error' ? 'tv-row failed' : 'tv-row'}
            style={{ '--depth': depth } as CSSProperties}
          >
            <Pill tone={span.type === 'generation' ? 'violet' : 'outline'}>{span.type}</Pill>
            <span className="tv-name">{span.name}</span>
            <Status tone={TONE[span.status]}>{span.status}</Status>
            <span className="tv-ms">{duration(span.latency_ms)}</span>
          </li>
        ))}
      </ul>
    );
  }

  const meta = trace && (
    <span className="tv-meta">
      <Status tone={TONE[trace.status]}>{trace.status}</Status>
      <span>{duration(trace.duration_ms)}</span>
      <span>{count(trace.spans)} {trace.spans === 1 ? 'span' : 'spans'}</span>
    </span>
  );
  return (
    <div className="traces-page">
      <PageHeader icon="hist" title={trace?.name || traceId} crumbs={CRUMBS} actions={meta} />
      {body}
    </div>
  );
}

export function TraceOpen() {
  const [id, setId] = useState('');
  const clean = id.trim().toLowerCase();
  const valid = TRACE_ID.test(clean);
  const open = (e: FormEvent) => {
    e.preventDefault();
    if (valid) navigate(href('traces', 't', clean));
  };
  return (
    <div className="traces-page">
      <PageHeader icon="hist" title="Traces" />
      <form className="tv-open" onSubmit={open}>
        <Field label="Trace id" hint="32 hex characters, as your app's spans carry it." error={id && !valid ? 'A trace id is 32 hex characters, not all zeros.' : undefined}>
          <input className="input mono" value={id} autoComplete="off" spellCheck={false} onChange={(e) => setId(e.target.value)} />
        </Field>
        <Button type="submit" variant="primary" disabled={!valid}>Open</Button>
      </form>
    </div>
  );
}
