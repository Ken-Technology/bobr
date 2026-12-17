// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One session's page, #/traces/sessions/<session_id>: its totals, its traces in start order with the
// root's input and output text (none when the trace is sensitive or has none), and its calls outside
// any trace.
import type { CallRow } from '../../api/types';
import { count, duration, money, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { ErrorState, PageHeader, Status } from '../../ui/kit';
import { EvalActions } from './evalActions';
import { at, type SessionDetail } from './list';
import { Totals } from './Sessions';
import { IdLink, Table } from './TraceList';

const CRUMBS = [{ label: 'Sessions', href: '#/traces/sessions' }];
const TONE = { ok: 'ok', error: 'fail', refused: 'warn' } as const;
const callHref = (c: CallRow) => href('calls', c.call_id || c.id || '');

function Text({ label, text }: { label: string; text: string | null }) {
  return <div className="tl-text"><small>{label}</small>{text ? <pre>{text}</pre> : <p>No text</p>}</div>;
}

export function Session({ id }: { id: string }) {
  const { data, error, reload } = useApi<SessionDetail>(`/admin/v1/sessions/${encodeURIComponent(id)}`);
  const byStart = [...(data?.traces ?? [])].sort((a, b) => Date.parse(a.started_at) - Date.parse(b.started_at));
  let body;
  if (error) {
    body = <ErrorState error={error} onRetry={reload} />;
  } else if (!data) {
    body = <div className="tl-wait" aria-busy="true" aria-label="Loading" />;
  } else {
    const s = data.session;
    const traces = byStart;
    body = (
      <div className="scroll">
        <div className="content">
          <Totals items={[
            ['Traces', count(s.traces)], ['Calls', count(s.calls)], ['Cost', money(s.cost_usd)], ['Errors', count(s.errors)],
            ['User', <IdLink kind="users" id={s.user_id} />], ['First', at(s.first_at)], ['Last', at(s.last_at)],
          ]} />
          <ol className="tl-traces" aria-label="Traces of this session">
            {traces.map((t) => (
              <li key={t.trace_id} className="card tl-trace">
                <div className="tl-card-h">
                  <a className="ent" href={href('traces', 't', t.trace_id)}>{t.name || t.trace_id}</a>
                  <Status tone={t.status === 'error' ? 'fail' : 'ok'}>{t.status}</Status>
                </div>
                <div className="tl-card-m"><span>{at(t.started_at)}</span><span>{duration(t.duration_ms)}</span><span>{money(t.cost_usd)}</span></div>
                <Text label="Input" text={t.input} />
                <Text label="Output" text={t.output} />
              </li>
            ))}
          </ol>
          {data.calls.length > 0 && <h2 className="tl-head">Calls outside traces</h2>}
          {data.calls.length > 0 && (
            <Table label="Calls outside traces" className="tl-section" rows={data.calls} to={callHref} cols={[
              ['Time (UTC)', (c) => <a href={callHref(c)}>{c.started_at ? utcStamp(c.started_at) : ''}</a>], ['Operation', (c) => c.operation, 'mono'],
              ['Model', (c) => c.model, 'mono'], ['Status', (c) => <Status tone={TONE[c.status ?? 'error']}>{c.status}</Status>],
              ['Cost', (c) => money(c.cost_usd ?? 0), 'r'],
            ]} />
          )}
        </div>
      </div>
    );
  }
  return (
    <div className="tl">
      {/* The from-traces and enqueue routes take at most 100 ids: a longer session sends its first 100 by start. */}
      <PageHeader icon="hist" title={id} crumbs={CRUMBS} actions={data && (
        <EvalActions subject="session" traceIds={byStart.slice(0, 100).map((t) => t.trace_id)}
          sensitive={byStart.some((t) => t.sensitive)} name={data.session.session_id} />
      )} />
      {body}
    </div>
  );
}
