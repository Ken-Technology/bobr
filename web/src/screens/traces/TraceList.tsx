// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The trace list, #/traces: the trace summaries of a time range, in the server's order, a table row each
// (a card on a phone) that opens the trace beside the list (TracePeek.tsx). One toolbar holds the saved
// view, the range, the scope, the search, Add filter and the columns. The filter is one text, q; it, the
// range or dates, the order, the open saved view and the open trace with its step live in the address.
// The header with sub-tabs, the range switch, the old table, the cards and the paged body still serve the
// sessions and users pages.
import { type ReactElement, type ReactNode, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { count, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { Chip, CostChip, DurationChip, TokensChip } from '../../ui/Chip';
import { useColumns } from '../../ui/columns';
import { ColumnsMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, EmptyState, ErrorState, Segmented, Status } from '../../ui/kit';
import { PeekLayout } from '../../ui/Peek';
import { RangeChip } from '../../ui/RangeChip';
import { SearchField } from '../../ui/SearchField';
import { StatusIcon } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { Toolbar } from '../../ui/Toolbar';
import { ViewPicker } from '../../ui/ViewPicker';
import { isPreset, type ViewList } from '../analytics/analytics';
import { SEARCH_FIELDS, searchOf, TRACE_FIELDS, withSearch } from './filterKeys';
import { at, listHref, listParams, listQuery, type ListParams, matchHref, orderOf, RANGE_OPTIONS, RANGES, sortOf, type TraceSummary, traceTokens,
  usePaged, viewParams, viewPath, viewQuery, when } from './list';
import { TracePeek } from './TracePeek';
import './list.css';

const TABS = [
  { value: 'traces', label: 'All', href: '#/traces' },
  { value: 'sessions', label: 'Sessions', href: '#/traces/sessions' },
  { value: 'users', label: 'Users', href: '#/traces/users' },
];

export function TracesHeader({ tab, actions }: { tab: string; actions?: ReactNode }) {
  return (
    <>
      <SectionHeader tab="traces" actions={actions} />
      <SubTabs label="Traces" value={tab} tabs={TABS} />
    </>
  );
}

// ScopeSwitch is the toolbar's scope: every trace, or the traces grouped by session or by user. Beside an open
// trace it is hidden, as the toolbar's other pickers are.
export function ScopeSwitch({ value }: { value: 'traces' | 'sessions' | 'users' }): ReactElement {
  return (
    <Segmented<string> className="pk-hide" label="Scope" value={value} options={TABS}
      onChange={(v) => navigate(TABS.find((t) => t.value === v)!.href)} />
  );
}

// useNow is the time a page's range ends: it moves only with key, the address, so a re-render asks nothing new.
export function useNow(key: string): Date {
  const clock = useRef<{ key: string; now: Date } | null>(null);
  if (clock.current?.key !== key) clock.current = { key, now: new Date() };
  return clock.current.now;
}

export function RangePick({ value, onChange }: { value: string; onChange(range: string): void }) {
  return <Segmented<string> label="Time range" value={value} options={RANGES} onChange={onChange} />;
}

export function IdLink({ kind, id }: { kind: 'users' | 'sessions'; id?: string }) {
  return id ? <a className="ent mono" href={href('traces', kind, id)}>{id}</a> : null;
}

export const Errors = ({ n }: { n: number }) => (n > 0 ? <Status tone="fail">{count(n)}</Status> : count(n));
export const plural = (n: number, word: string) => `${count(n)} ${word}${n === 1 ? '' : 's'}`;

// Table is a list's table: a column is its header, its cell and an optional class ("r" for a number).
// A row opens to(row); a link in a cell opens its own page instead. Rows are keyed by place, as two can
// open the same page (a call's attempts, a trace a later page repeats) and a row holds no state.
export function Table<T>({ label, rows, to, cols, className = 'tl-wrap' }: {
  label: string; rows: T[]; to(row: T): string; cols: [string, (row: T) => ReactNode, string?][]; className?: string;
}) {
  return (
    <div className={className}>
      <table className="tl-table" aria-label={label}>
        <thead><tr>{cols.map(([h, , c]) => <th key={h} className={c}>{h}</th>)}</tr></thead>
        <tbody>
          {rows.map((row, i) => (
            <tr key={i} onClick={(e) => !(e.target as Element).closest('a') && navigate(to(row))}>
              {cols.map(([h, cell, c]) => <td key={h} className={c}>{cell(row)}</td>)}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// Cards are a list's rows on a phone: each a link to(row) with its head and facts, then the row's own
// links; keyed by place, as Table's rows are.
export function Cards<T>({ label, rows, to, head, facts, links }: {
  label: string; rows: T[]; to(row: T): string; head(row: T): ReactNode; facts(row: T): ReactNode[]; links?(row: T): ReactNode;
}) {
  return (
    <ul className="tl-cards" aria-label={label}>
      {rows.map((row, i) => (
        <li key={i}>
          <a className="tl-card" href={to(row)}>
            <span className="tl-card-h">{head(row)}</span>
            <span className="tl-card-m">{facts(row).map((f, i) => <span key={i}>{f}</span>)}</span>
          </a>
          {links && <span className="tl-card-m">{links(row)}</span>}
        </li>
      ))}
    </ul>
  );
}

// Paged is a paged list's body: a quiet placeholder until the first page, the error when no row is
// shown, empty (with emptyAction under it), or the rows with Load more while the server has more (or
// the error of the last page asked).
export function Paged({ list, empty, emptyAction, children }: {
  list: { rows: unknown[]; next: string; loading: boolean; error?: unknown; more(): void; retry(): void }; empty: string;
  emptyAction?: ReactNode; children: ReactNode;
}) {
  if (list.error && !list.rows.length) return <ErrorState error={list.error} onRetry={list.retry} />;
  if (!list.rows.length) {
    return list.loading ? <div className="tl-wait" aria-busy="true" aria-label="Loading" /> : <EmptyState title={empty} action={emptyAction || undefined} />;
  }
  return (
    <div className="scroll">
      {children}
      {list.error ? <ErrorState className="tl-more" error={list.error} onRetry={list.retry} /> : list.next && (
        <div className="tl-more"><Button size="sm" disabled={list.loading} onClick={list.more}>{list.loading ? 'Loading' : 'Load more'}</Button></div>
      )}
    </div>
  );
}

// Search is the toolbar's search field over the filter text. What is typed applies 300 ms after the last
// keystroke, or on Enter: the field's own term is set or removed, or typed terms join the filter and the
// field clears. The picker says what the text searches, so picking another moves the term to it.
function Search({ q, error, onApply }: { q: string; error?: string; onApply(q: string): void }) {
  // A text search in the address (a saved view, a reload) opens in its own field.
  const [field, setField] = useState(() => SEARCH_FIELDS.find((f) => searchOf(q, f.value))?.value ?? 'name');
  const shown = searchOf(q, field);
  const [text, setText] = useState(shown);
  const [seen, setSeen] = useState(shown);
  if (seen !== shown) {
    setSeen(shown);
    // The address changed under the field. Text that reads the same stays as typed: a space at its end is
    // the start of the next word.
    if (text.trim() !== shown) setText(shown);
  }
  const apply = useRef<() => void>(() => undefined);
  apply.current = () => {
    // Nothing was typed since the address was read: leave the filter as it is written, its terms in their order.
    if (text.trim() === shown) return;
    const next = withSearch(q, field, text);
    const kept = searchOf(next, field);
    if (kept !== text.trim()) setText(kept); // typed terms are filters now, not the search
    onApply(next);
  };
  useEffect(() => {
    const t = setTimeout(() => apply.current(), 300);
    return () => clearTimeout(t);
  }, [text]);
  const pick = (to: string) => {
    setField(to);
    const typed = text.trim();
    // Nothing to move: the field shows what the filter holds for the new pick.
    if (!typed && !shown) return;
    const cleared = withSearch(q, field, '');
    const next = typed ? withSearch(cleared, to, typed) : cleared;
    const kept = searchOf(next, to);
    setSeen(kept);
    setText(kept);
    onApply(next);
  };
  return (
    <SearchField value={text} onChange={setText} placeholder="Search traces" fields={SEARCH_FIELDS} field={field} onField={pick} error={error}
      onKeyDown={(e) => e.key === 'Enter' && apply.current()} />
  );
}

// MAX_CHIPS is how many match chips a row shows before "+N".
const MAX_CHIPS = 5;

// Matches are a trace's text matches as chips, "<step> · <side>", each opening the trace at that step.
function Matches({ t }: { t: TraceSummary }) {
  const all = t.matches ?? [];
  if (!all.length) return null;
  return (
    <span className="tl-matches">
      {all.slice(0, MAX_CHIPS).map((m, i) => {
        const name = m.name || m.span_id || m.call_id;
        return (
          <a key={i} href={matchHref(t.trace_id, m)} aria-label={`open ${name}, ${m.side} matched`}>
            <Chip>{`${name} · ${m.side}`}</Chip>
          </a>
        );
      })}
      {all.length > MAX_CHIPS && <Chip>{`+${all.length - MAX_CHIPS}`}</Chip>}
    </span>
  );
}

export const traceHref = (t: TraceSummary) => href('traces', 't', t.trace_id);
// A trace slower than this draws its duration as slow.
const SLOW_MS = 5000;
// The server orders the list: a sortable column only needs its header to be a button.
const noSort = () => 0;

export function TraceList({ query }: { query: URLSearchParams }): ReactElement {
  const session = useSession();
  const me = session.principal?.name ?? '';
  const canChange = can(session, 'change');
  const p = listParams(query);
  // The list's own part of the address. The trace open beside the list is not part of it, so moving
  // through rows neither moves the range's clock nor asks for the list again.
  const own: ListParams = { ...p, peek: undefined, span: undefined, tab: undefined };
  const now = useNow(listHref(own));
  const list = usePaged<TraceSummary>('/admin/v1/traces', listQuery(query, now), 'traces');
  const views = useApi<ViewList>('/admin/v1/views');
  const saved = (views.data?.views ?? []).filter((v) => v.page === 'traces');
  // go changes the list; any change but opening a view closes the open one.
  const go = (patch: ListParams) => navigate(listHref({ ...own, view: undefined, ...patch }));
  // A filter the server refuses (400) keeps the rows shown, its message under the search field.
  const refused = list.error instanceof ApiError && list.error.status === 400 ? list.error.message : undefined;
  const dates = p.since && p.until ? `${utcStamp(p.since)} - ${at(p.until)}` : p.since ? `Since ${at(p.since)}` : p.until ? `Until ${at(p.until)}` : '';
  const ranges = dates ? [...RANGE_OPTIONS, { value: 'dates', label: dates }] : RANGE_OPTIONS;
  // An unknown range in the address asks for the last 24 hours, so the chip says that.
  const range = RANGE_OPTIONS.some((r) => r.value === p.range) ? p.range! : '24h';

  // The trace open beside the list. Opening one keeps the list's address and starts at the trace's first
  // step; its place among the loaded rows gives the peek its position and its neighbours.
  const peekHref = (id: string) => listHref({ ...p, peek: id, span: undefined, tab: undefined });
  const place = p.peek ? list.rows.findIndex((t) => t.trace_id === p.peek) : -1;
  const peek = p.peek && (
    <TracePeek traceId={p.peek} span={p.span} tab={p.tab}
      position={place >= 0 ? `${count(place + 1)} of ${count(list.rows.length)}` : undefined}
      onPrev={place > 0 ? () => navigate(peekHref(list.rows[place - 1].trace_id)) : undefined}
      onNext={place >= 0 && place < list.rows.length - 1 ? () => navigate(peekHref(list.rows[place + 1].trace_id)) : undefined}
      onClose={() => navigate(listHref(own))}
      onStep={(id) => navigate(listHref({ ...p, span: id, tab: undefined }))}
      // A tab is a place in the step, not a page: it replaces the address, so Back leaves the step.
      onTab={(t) => replaceHash(listHref({ ...p, tab: t === 'input' ? undefined : t }))} />
  );

  const columns: Column<TraceSummary>[] = [
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    { key: 'status', header: <span className="tl-sr">Status</span>, label: 'Status', icon: true, keep: true, hideable: false,
      cell: (t) => <StatusIcon tone={t.status === 'error' ? 'fail' : 'ok'} label={t.status === 'error' ? 'Error' : 'Success'} /> },
    { key: 'name', header: 'Name', keep: true, hideable: false,
      cell: (t) => <><a className="ent" href={peekHref(t.trace_id)}>{t.name || t.trace_id}</a><Matches t={t} /></> },
    { key: 'started', header: 'Started (UTC)', label: 'Started', sort: noSort, cell: (t) => when(t.started_at, now) },
    { key: 'duration', header: 'Duration', sort: noSort, cell: (t) => <DurationChip ms={t.duration_ms} slowMs={SLOW_MS} /> },
    { key: 'tokens', header: 'Tokens', cell: (t) => <TokensChip n={traceTokens(t)} /> },
    { key: 'cost', header: 'Cost', sort: noSort, cell: (t) => <CostChip usd={t.cost_usd} /> },
    { key: 'steps', header: 'Steps', align: 'right', cell: (t) => count(t.spans) },
    { key: 'calls', header: 'Calls', align: 'right', cell: (t) => count(t.calls) },
    { key: 'errors', header: 'Errors', align: 'right', sort: noSort, cell: (t) => (t.errors > 0 ? <Chip tone="fail">{count(t.errors)}</Chip> : count(t.errors)) },
    // A trace with no user, session or tag gives the table nothing, so the cell reads as no value.
    { key: 'user', header: 'User', cell: (t) => (t.user_id ? <IdLink kind="users" id={t.user_id} /> : null) },
    { key: 'session', header: 'Session', cell: (t) => (t.session_id ? <IdLink kind="sessions" id={t.session_id} /> : null) },
    { key: 'tags', header: 'Tags', hidePhone: true, cell: (t) => (t.tags.length ? <span className="tl-tags">{t.tags.map((g) => <Chip key={g}>{g}</Chip>)}</span> : null) },
    { key: 'environment', header: 'Environment', hidePhone: true, cell: (t) => t.environment || 'default' },
  ];
  const cols = useColumns('traces', columns);

  return (
    <div className="tl">
      <SectionHeader tab="traces" />
      <Toolbar label="Traces" className={p.peek ? 'tl-peeking' : undefined} end={<ColumnsMenu {...cols.menu} />}>
        <ViewPicker views={saved.map((v) => ({ name: v.name, owner: v.owner, preset: isPreset(v) }))} me={me} canChange={canChange}
          current={p.view} error={views.error}
          onPick={(name, shared) => {
            const v = saved.find((x) => x.name === name && (shared ? x.owner === '' : x.owner === me));
            if (v) navigate(listHref(viewParams(v)));
          }}
          onSave={async (name, shared) => {
            // The picker asks before it replaces a traces view. A name is one view on every page, so a name
            // another page's view has is refused here: saving would replace that view unasked.
            const other = (views.data?.views ?? []).find((v) => v.name === name && v.page !== 'traces' && v.owner === (shared ? '' : me));
            if (other) throw new ApiError(409, 'conflict', `${name} is ${other.page === 'dashboard' ? 'a dashboard' : `a view of the ${other.page} page`}. Pick another name.`);
            await api.send('PUT', viewPath(name, shared), { page: 'traces', query: viewQuery(own) });
            views.reload();
            toast('View saved');
            go({ view: name });
          }}
          onDelete={async (name, shared) => {
            await api.send('DELETE', viewPath(name, shared));
            views.reload();
            toast('View deleted');
            // A name in both groups is open as the person's own.
            if (name === p.view && shared === !saved.some((v) => v.name === name && v.owner === me)) go({});
          }} />
        <RangeChip label="Time range" value={dates ? 'dates' : range} options={ranges}
          onChange={(r) => r !== 'dates' && go({ range: r === '24h' ? undefined : r, since: undefined, until: undefined })} />
        <ScopeSwitch value="traces" />
        <Search q={p.q ?? ''} error={refused} onApply={(q) => go({ q: q || undefined })} />
        <FilterBuilder label="Add filter" fields={TRACE_FIELDS} value={p.q ?? ''} onChange={(q) => go({ q: q.trim() || undefined })} />
      </Toolbar>
      <PeekLayout peek={peek || undefined}>
        <Paged list={{ ...list, error: refused ? undefined : list.error }} empty={p.q ? 'No traces match this filter.' : 'No traces in this range'}
          emptyAction={p.q && <a className="link" href={listHref({ ...own, q: undefined, view: undefined })}>Clear filter</a>}>
          {/* A later page may repeat a trace, so a row is keyed by its place, not its id. */}
          <DataTable label="Traces" rows={list.rows} columns={cols.columns} rowKey={(t) => String(list.rows.indexOf(t))}
            serverSort sort={sortOf(p.order)} onSort={(s) => go({ order: orderOf(s) })}
            onRowClick={(t) => navigate(peekHref(t.trace_id))} activeKey={place >= 0 ? String(place) : undefined} />
        </Paged>
      </PeekLayout>
    </div>
  );
}
