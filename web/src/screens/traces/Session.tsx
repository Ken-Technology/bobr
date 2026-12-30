// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One session's page, #/traces/sessions/<session_id>: its totals as tiles, its facts, its traces in start
// order with the root's input and output text as message cards (no text when the trace is sensitive or has
// none), and its calls outside any trace as a table in a card. The Errors tile opens what it counts: the
// session's failed traces, or its failed calls when no trace failed. The session's status is the worst of its
// traces, as the trace list marks them: amber "Recovered" when the traces that failed went on, a red error when
// one failed itself or a call outside any trace did (scopeStatus.tsx). A session with a sensitive trace has no
// eval buttons in its header, which could do nothing, and says why with a chip after its status (EvalReason).
import type { CallRow } from '../../api/types';
import { count, NONE, oneCost, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { DurationChip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { termOf } from '../../ui/filter';
import { Button, Card, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import { MessageCard } from '../../ui/MessageCard';
import { StatTile } from '../../ui/StatTile';
import { StatusMark } from '../../ui/StatusIcon';
import { KeyValues } from '../../ui/ValueRows';
import { CostCell, costDigits, hasCost } from '../calls/CallCost';
import { EvalActions, EvalReason } from './evalActions';
import { ALL_TIME, at, listHref, type SessionDetail, summaryStatus } from './list';
import { UserLink } from './scopeLinks';
import { ErrorsMark } from './scopeStatus';

const CRUMBS = [{ label: 'Sessions', href: '#/traces/sessions' }];
const callHref = (c: CallRow) => href('calls', c.call_id || c.id || '');

// failedCalls counts the calls whose last attempt did not end well, as the server counts a session's errors
// among its calls outside traces: rows are attempts, and a call's last one (the highest attempt, then the latest
// start) says how it ended.
function failedCalls(rows: CallRow[]): number {
  const last = new Map<string, CallRow>();
  for (const r of rows) {
    const id = r.call_id || r.id || '';
    const l = last.get(id);
    const [n, m] = [r.attempt ?? 0, l?.attempt ?? 0];
    if (!l || n > m || (n === m && (r.started_at ?? '') >= (l.started_at ?? ''))) last.set(id, r);
  }
  return [...last.values()].filter((r) => r.status !== 'ok').length;
}

// A call outside any trace, as the calls list draws one: the status mark, the operation (the row's title
// and its link), when it started, the model as a tag, and the cost of this one call as a chip at the right of its
// column, a dash when none was recorded. Every cost of the column has digits decimals (costDigits of the calls
// shown), so the column has one precision. tl-tag keeps the tag the kit's chip: list.css gives every other link in a
// cell the colour of its text.
const callColumns = (digits: number): Column<CallRow>[] => [
  { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, cell: (c) => <StatusMark value={c.status} /> },
  { key: 'operation', header: 'Operation', cell: (c) => c.operation },
  { key: 'started', header: 'Started (UTC)', phone: 'end', cell: (c) => (c.started_at ? <span className="tl-muted">{utcStamp(c.started_at)}</span> : null) },
  { key: 'model', header: 'Model', phone: 'line', phoneLabel: false,
    cell: (c) => (c.model ? <EntityLink kind="model" name={c.model} variant="tag" className="tl-tag" /> : null) },
  { key: 'cost', header: 'Cost', align: 'right', phone: 'line', phoneLabel: false, cell: (c) => (hasCost(c.cost_usd, c.status) ? <CostCell usd={c.cost_usd ?? 0} digits={digits} /> : null) },
];

export function Session({ id }: { id: string }) {
  const { data, error, reload } = useApi<SessionDetail>(`/admin/v1/sessions/${encodeURIComponent(id)}`);
  const byStart = [...(data?.traces ?? [])].sort((a, b) => Date.parse(a.started_at) - Date.parse(b.started_at));
  const sensitive = byStart.some((t) => t.sensitive);
  let body;
  if (error) {
    body = <ErrorState own error={error} onRetry={reload} />;
  } else if (!data) {
    body = <div className="tl-wait" aria-busy="true" aria-label="Loading" />;
  } else {
    const s = data.session;
    // The traces are a list, so their costs share one precision.
    const digits = costDigits(byStart.map((t) => t.cost_usd));
    // The session's traces in the trace list, from its first time on: the list's own range is 24 hours.
    const traces = (more = '') => listHref({ q: termOf({ key: 'session', op: 'eq', values: [s.session_id] }) + more, since: s.first_at });
    // A session's errors are the failed steps of its traces and its failed calls outside any trace. The tile
    // leads to what it counts: the failed traces when a trace failed, and when only calls outside traces did
    // (the trace list would be empty) the session's calls that did not end well. With both, the tile says how
    // many of its errors are calls: those are the table on this page.
    const outside = failedCalls(data.calls);
    const inTraces = data.traces.some((t) => t.status === 'error');
    // The session is the limit, so the link asks the call list for All time: its own range is 24 hours.
    const failedHref = `${href('calls')}?q=${encodeURIComponent(`${termOf({ key: 'session_id', op: 'eq', values: [s.session_id] })} -status:ok`)}&range=${ALL_TIME}`;
    const errorsHref = s.errors === 0 ? undefined : outside > 0 && !inTraces ? failedHref : traces(' status:error');
    body = (
      <div className="scroll">
        <div className="content">
          <div className="tiles tl-tiles">
            <StatTile label="Traces" value={count(s.traces)} href={s.traces > 0 ? traces() : undefined} />
            <StatTile label="Calls" value={count(s.calls)} />
            <StatTile label="Cost" value={oneCost(s.cost_usd)} />
            <StatTile label="Errors" value={count(s.errors)} href={errorsHref}
              hint={outside > 0 && inTraces ? `${count(outside)} in calls outside traces` : undefined} />
          </div>
          <KeyValues plain className="tl-facts" rows={[
            ['User', s.user_id ? <UserLink id={s.user_id} /> : NONE], ['First', at(s.first_at)], ['Last', at(s.last_at)],
          ]} />
          {byStart.length === 0 ? (
            <EmptyState className="sm" icon="hist" title="No traces in this session" action={<Button size="sm" href="#/traces/sessions">All sessions</Button>}>
              Its calls were sent with this session id but outside any trace.
            </EmptyState>
          ) : (
            <ol className="tl-traces" aria-label="Traces of this session">
              {byStart.map((t) => (
                <li key={t.trace_id} className="tl-trace">
                  <div className="tl-trace-h">
                    {/* The status the trace's row has in the trace list and the trace has when opened. */}
                    <StatusMark value={summaryStatus(t)} />
                    <a className="ent" href={href('traces', 't', t.trace_id)}>{t.name || t.trace_id}</a>
                    <DurationChip ms={t.duration_ms} />
                    <CostCell usd={t.cost_usd} digits={digits} />
                    <span className="tl-trace-at">{at(t.started_at)}</span>
                  </div>
                  <MessageCard role="Input" text={t.input} />
                  <MessageCard role="Output" text={t.output} />
                </li>
              ))}
            </ol>
          )}
          {data.calls.length > 0 && (
            <>
              <h2 className="tl-head">Calls outside traces</h2>
              <Card className="tl-block">
                {/* A call's attempts share its page, so a row is keyed by its place. */}
                <DataTable label="Calls outside traces" rows={data.calls} columns={callColumns(costDigits(data.calls.map((c) => (hasCost(c.cost_usd, c.status) ? c.cost_usd ?? 0 : undefined))))} rowKey={(c) => String(data.calls.indexOf(c))}
                  rowHref={callHref} />
              </Card>
            </>
          )}
        </div>
      </div>
    );
  }
  return (
    <div className="tl">
      {/* The from-traces and enqueue routes take at most 100 ids: a longer session sends its first 100 by start. */}
      <PageHeader icon="hist" title={id} label={id} crumbs={CRUMBS} status={data && (
        <>
          <ErrorsMark errors={data.session.errors} traces={data.traces} word />
          <EvalReason subject="session" sensitive={sensitive} />
        </>
      )} actions={data && (
        <EvalActions subject="session" traceIds={byStart.slice(0, 100).map((t) => t.trace_id)}
          sensitive={sensitive} name={data.session.session_id} />
      )} />
      {body}
    </div>
  );
}
