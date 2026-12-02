// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The sessions page, #/traces/sessions: the sessions of a time range with their totals; and the sessions
// table the user page shows too.
import type { ReactNode } from 'react';
import { ago, count, money, utcStamp } from '../../lib/format';
import { href, navigate } from '../../shell/route';
import { PAGE, rangeSince, RANGES, type SessionSummary, usePaged } from './list';
import { Cards, Errors, IdLink, Paged, plural, RangePick, Table, TracesHeader, useNow } from './TraceList';

// rangeOf is a page's range from its address: one of RANGES, else 24 hours.
export const rangeOf = (query: URLSearchParams) => RANGES.find((r) => r.value === query.get('range'))?.value ?? '24h';

export function Totals({ items }: { items: [string, ReactNode][] }) {
  return <dl className="tl-totals">{items.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>;
}

export function Sessions({ query }: { query: URLSearchParams }) {
  const range = rangeOf(query);
  const now = useNow(query.toString());
  const list = usePaged<SessionSummary>('/admin/v1/sessions', { since: rangeSince(range, now), limit: PAGE }, 'sessions');
  return (
    <div className="tl">
      <TracesHeader tab="sessions" />
      <div className="tl-bar">
        <RangePick value={range} onChange={(r) => navigate('#/traces/sessions' + (r === '24h' ? '' : `?range=${r}`))} />
      </div>
      <Paged list={list} empty="No sessions in this range"><SessionTable rows={list.rows} now={now} /></Paged>
    </div>
  );
}

const sessionHref = (s: SessionSummary) => href('traces', 'sessions', s.session_id);

export function SessionTable({ rows, now }: { rows: SessionSummary[]; now: Date }) {
  return (
    <>
      <Table label="Sessions" rows={rows} to={sessionHref} cols={[
        ['Session', (s) => <IdLink kind="sessions" id={s.session_id} />], ['User', (s) => <IdLink kind="users" id={s.user_id} />],
        ['First (UTC)', (s) => utcStamp(s.first_at)], ['Last', (s) => ago(s.last_at, now), 'tl-muted'], ['Traces', (s) => count(s.traces), 'r'],
        ['Calls', (s) => count(s.calls), 'r'], ['Cost', (s) => money(s.cost_usd), 'r'], ['Errors', (s) => <Errors n={s.errors} />, 'r'],
      ]} />
      <Cards label="Session cards" rows={rows} to={sessionHref} head={(s) => <><b className="mono">{s.session_id}</b>{money(s.cost_usd)}</>}
        facts={(s) => [plural(s.traces, 'trace'), plural(s.calls, 'call'), plural(s.errors, 'error'), ago(s.last_at, now)]}
        links={(s) => <IdLink kind="users" id={s.user_id} />} />
    </>
  );
}
