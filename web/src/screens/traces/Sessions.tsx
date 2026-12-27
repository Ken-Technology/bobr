// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The sessions page, #/traces/sessions: the sessions of a time range, a table row each (two lines on a
// phone) that opens the session. It is built as the trace list is (TraceList.tsx), without a peek: the
// Toolbar (range, scope, Add filter, then columns and row height) sits above the ListBody, which holds the
// DataTable. The range and the filter text, q, live in the address. The routes are paged by the server, so
// nothing is filtered or searched in the browser. The table, the status mark, the empty state and Load more
// serve the users pages too.
import { type ReactElement, type ReactNode, useEffect, useRef } from 'react';
import { ApiError } from '../../api/client';
import { ago, count, money, utcStamp } from '../../lib/format';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { RangeChip } from '../../ui/RangeChip';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { SESSION_FIELDS } from './filterKeys';
import { at, PAGE, RANGE_OPTIONS, rangeSince, type SessionSummary, usePaged } from './list';
import { ScopeSwitch, useNow } from './TraceList';

// rangeOf is a page's range from its address: one of RANGE_OPTIONS, else 24 hours.
export const rangeOf = (query: URLSearchParams) => RANGE_OPTIONS.find((r) => r.value === query.get('range'))?.value ?? '24h';
// rangeLabel is a range as the chip says it: "Last 24 hours".
export const rangeLabel = (range: string) => RANGE_OPTIONS.find((r) => r.value === range)?.label ?? RANGE_OPTIONS[1].label;

// scopeHref is a sessions or users list's address: its range (24 hours is written as nothing) and its filter.
export function scopeHref(kind: 'sessions' | 'users', p: { range?: string; q?: string }): string {
  const parts = [p.range && p.range !== '24h' ? `range=${p.range}` : '', p.q ? `q=${encodeURIComponent(p.q)}` : ''].filter(Boolean);
  return `#/traces/${kind}${parts.length ? `?${parts.join('&')}` : ''}`;
}

// ErrorsMark is a session's or a user's status: failing once one of its traces or calls failed. A row shows
// the mark alone; a page's header shows it with its words (word).
export function ErrorsMark({ errors, word }: { errors: number; word?: boolean }): ReactElement {
  const label = errors > 0 ? `${count(errors)} ${errors === 1 ? 'error' : 'errors'}` : 'No errors';
  return <StatusMark value={errors > 0 ? 'error' : 'ok'} label={label} word={word} />;
}

// errorsCell is an errors total: a plain number, red above zero. The row's status is its mark.
export const errorsCell = (n: number): ReactNode => (n > 0 ? <span className="dtbl-bad">{count(n)}</span> : count(n));

// emptyOf is what a list with no session or user in its range says: what one is, and one way on (the
// longest range, or from there every trace).
export function emptyOf(kind: 'sessions' | 'users', range: string): ListEmpty {
  return {
    icon: kind === 'sessions' ? 'hist' : 'users',
    title: `No ${kind} in the ${rangeLabel(range).toLowerCase()}`,
    body: kind === 'sessions' ? 'A session is every trace and call sent with the same session id.' : 'A user is every trace sent with the same user id.',
    action: range === '30d'
      ? <Button href="#/traces">See all traces</Button>
      : <Button href={scopeHref(kind, { range: '30d' })}>Show the last 30 days</Button>,
  };
}

// useMore is a paged list's Load more by keyboard, as the trace list does it: while pages are left the
// button keeps the focus; when the last page takes the button away, the focus goes to the link of the first
// row that page brought, not to the page's body. label is the table's. It gives ListBody's onMore.
export function useMore(label: string, list: { rows: unknown[]; loading: boolean; more(): void }): () => void {
  const from = useRef<number | undefined>(undefined);
  useEffect(() => {
    const start = from.current;
    if (start === undefined || list.loading) return;
    from.current = undefined;
    const lost = !document.activeElement || document.activeElement === document.body;
    if (lost && list.rows.length > start) {
      document.querySelectorAll<HTMLElement>(`table[aria-label="${label}"] > tbody > .dtbl-row .dtbl-link`)[start]?.focus();
    }
  }, [label, list.loading, list.rows.length]);
  return () => {
    from.current = list.rows.length;
    list.more();
  };
}

export function sessionColumns(now: Date): Column<SessionSummary>[] {
  return [
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    { key: 'status', header: <span className="tl-sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (s) => <ErrorsMark errors={s.errors} /> },
    // The title: an id, so in the code font. rowHref makes it the link.
    { key: 'session', header: 'Session', mono: true, hideable: false, cell: (s) => s.session_id },
    { key: 'user', header: 'User', phone: 'hide', cell: (s) => (s.user_id ? <EntityLink kind="user" name={s.user_id} mono /> : null) },
    { key: 'first', header: 'First (UTC)', label: 'First', phone: 'hide', cell: (s) => utcStamp(s.first_at) },
    { key: 'last', header: 'Last', phone: 'end', cell: (s) => <span className="tl-muted" title={at(s.last_at)}>{ago(s.last_at, now)}</span> },
    // Totals over the session: plain right-aligned numbers, named on a phone ("Traces 2").
    { key: 'traces', header: 'Traces', align: 'right', phone: 'line', phoneLabel: true, cell: (s) => count(s.traces) },
    { key: 'calls', header: 'Calls', align: 'right', phone: 'line', phoneLabel: true, cell: (s) => count(s.calls) },
    { key: 'cost', header: 'Cost', align: 'right', phone: 'line', phoneLabel: true, cell: (s) => money(s.cost_usd) },
    { key: 'errors', header: 'Errors', align: 'right', phone: 'line', phoneLabel: true, cell: (s) => errorsCell(s.errors) },
  ];
}

// SessionTable is the sessions table, here and on a user's page. A later page may repeat a session, so a
// row is keyed by its place, not its id.
export function SessionTable({ rows, columns, density, stickyHeader, empty }: {
  rows: SessionSummary[]; columns: Column<SessionSummary>[]; density?: 'comfortable' | 'compact'; stickyHeader?: boolean; empty?: ReactNode;
}): ReactElement {
  return (
    <DataTable label="Sessions" rows={rows} columns={columns} rowKey={(s) => String(rows.indexOf(s))}
      rowHref={(s) => href('traces', 'sessions', s.session_id)} density={density} stickyHeader={stickyHeader} empty={empty} />
  );
}

export function Sessions({ query }: { query: URLSearchParams }): ReactElement {
  const range = rangeOf(query);
  const q = query.get('q') ?? '';
  const now = useNow(query.toString());
  const list = usePaged<SessionSummary>('/admin/v1/sessions', { q: q || undefined, since: rangeSince(range, now), limit: PAGE }, 'sessions');
  const [density, setDensity] = useDensity('traces-sessions');
  const cols = useColumns('traces-sessions', sessionColumns(now));
  const more = useMore('Sessions', list);
  const go = (p: { range?: string; q?: string }) => navigate(scopeHref('sessions', { range, q, ...p }));
  // A filter the server refuses (400) is said in the list's place, with the chips still in the toolbar: the
  // rows on screen answered another filter, so they go.
  const refused = list.error instanceof ApiError && list.error.status === 400;
  const rows = refused ? [] : list.rows;
  return (
    <div className="tl">
      <SectionHeader tab="traces" />
      <Toolbar label="Sessions" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <RangeChip label="Time range" value={range} options={RANGE_OPTIONS} onChange={(r) => go({ range: r })} />
        <ScopeSwitch value="sessions" />
        <FilterBuilder label="Add filter" fields={SESSION_FIELDS} value={q} onChange={(next) => go({ q: next.trim() })} />
      </Toolbar>
      <ListBody label="Sessions" density={density}
        loading={list.loading && !list.rows.length}
        error={list.error} onRetry={list.retry}
        count={rows.length} filtered={!!q} onClear={() => go({ q: '' })}
        empty={emptyOf('sessions', range)}
        onMore={list.next ? more : undefined} busy={list.loading}>
        <SessionTable rows={rows} columns={cols.columns} density={density} stickyHeader />
      </ListBody>
    </div>
  );
}
