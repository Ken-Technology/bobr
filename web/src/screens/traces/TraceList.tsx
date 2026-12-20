// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The trace list, #/traces: the trace summaries of a time range, newest first, one row each (a card on a
// phone) that opens the trace. The filter, the range or dates, the order and the open saved view live in
// the address. The views menu and the save form are the analytics screen's, kept to the traces views;
// they draw with its styles, so the page's root wears its class too. The header, the range switch, the
// table, the cards and the paged body serve the sessions and users pages too.
import { type ReactNode, useRef, useState } from 'react';
import { ApiError } from '../../api/client';
import { count, duration, money, tokens, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { Button, EmptyState, ErrorState, Icon, Pill, Segmented, Status } from '../../ui/kit';
import { type ViewList, words } from '../analytics/analytics';
import '../analytics/analytics.css';
import { SaveView, ViewsMenu } from '../analytics/ViewsMenu';
import { at, listHref, listQuery, type ListParams, matchHref, ORDERS, RANGES, timeOf, type TraceSummary, traceTokens, usePaged, when } from './list';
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

// FilterField holds the filter as typed and applies it on Enter or blur when it changed; a refusal shows under it.
// The placeholder stays short enough to show whole at 1280; the title gives the syntax.
function FilterField({ value, error, onApply }: { value: string; error?: string; onApply(q: string): void }) {
  const [text, setText] = useState(value);
  const [seen, setSeen] = useState(value);
  if (seen !== value) {
    setSeen(value);
    setText(value);
  }
  const apply = () => text.trim() !== value && onApply(text.trim());
  return (
    <div className="tl-filter">
      <input className="input mono" aria-label="Filter" placeholder="Filter, e.g. status:error tool:refund"
        title="key:value terms that must all match, e.g. status:error tool:refund user:user-7. A leading - leaves matches out; a trailing * matches a prefix." spellCheck={false}
        autoCapitalize="off" autoComplete="off" value={text} onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => e.key === 'Enter' && apply()} onBlur={apply} />
      {error && <p className="tl-err" role="alert">{error}</p>}
    </div>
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
            <Pill>{`${name} · ${m.side}`}</Pill>
          </a>
        );
      })}
      {all.length > MAX_CHIPS && <Pill>{`+${all.length - MAX_CHIPS}`}</Pill>}
    </span>
  );
}

const KEYS = ['q', 'since', 'until', 'order', 'range', 'view'] as const;
const NEWEST = '-started_at';
const traceHref = (t: TraceSummary) => href('traces', 't', t.trace_id);

export function TraceList({ query }: { query: URLSearchParams }) {
  const session = useSession();
  const me = session.principal?.name ?? '';
  const canChange = can(session, 'change');
  // A since or until Date.parse cannot read is left out, as the request leaves it out.
  const p: ListParams = { ...Object.fromEntries(KEYS.map((k) => [k, query.get(k) || undefined])), since: timeOf(query, 'since'), until: timeOf(query, 'until') };
  const now = useNow(query.toString());
  const list = usePaged<TraceSummary>('/admin/v1/traces', listQuery(query, now), 'traces');
  const views = useApi<ViewList>('/admin/v1/views');
  const [menu, setMenu] = useState<'views' | 'save' | null>(null);
  const toggle = (m: 'views' | 'save') => setMenu(menu === m ? null : m);
  // go changes the address; any change but opening a view closes the open one.
  const go = (patch: ListParams) => navigate(listHref({ ...p, view: undefined, ...patch }));
  const order = ORDERS.find((o) => o.value === p.order)?.value ?? NEWEST;
  const pickOrder = (o?: string) => (o === NEWEST ? undefined : o);
  // A filter the server refuses (400) keeps the rows shown, its message under the field.
  const refused = list.error instanceof ApiError && list.error.status === 400 ? list.error.message : undefined;
  const dates = p.since && p.until ? `${utcStamp(p.since)} - ${at(p.until)}` : p.since ? `Since ${at(p.since)}` : p.until && `Until ${at(p.until)}`;

  return (
    <div className="tl an">
      <TracesHeader tab="traces" actions={<>
        <Button size="sm" aria-haspopup="dialog" aria-expanded={menu === 'views'} onClick={() => toggle('views')}>{p.view ? words(p.view) : 'Views'}</Button>
        <Button size="sm" aria-expanded={menu === 'save'} onClick={() => toggle('save')}>Save</Button>
      </>} />
      {menu && <div className="an-scrim" onClick={() => setMenu(null)} />}
      {menu === 'views' && (
        <ViewsMenu views={(views.data?.views ?? []).filter((v) => v.page === 'traces')} me={me} canChange={canChange} error={views.error}
          current={p.view} onClose={() => setMenu(null)}
          onPick={(v) => {
            setMenu(null);
            go({ q: v.query.where || undefined, order: pickOrder(v.query.order), view: v.name });
          }}
          onDeleted={(v) => {
            views.reload();
            if (v.name === p.view) go({});
          }} />
      )}
      {menu === 'save' && (
        // measures holds traces because the view check needs one known measure; the list reads only where and order.
        <SaveView views={views.data?.views ?? []} me={me} canChange={canChange} page="traces" onClose={() => setMenu(null)}
          query={{ measures: ['traces'], ...(p.q ? { where: p.q } : {}), order }}
          onSaved={(name) => {
            setMenu(null);
            views.reload();
            go({ view: name });
          }} />
      )}
      <div className="tl-bar">
        <FilterField value={p.q ?? ''} error={refused} onApply={(q) => go({ q: q || undefined })} />
        <div className="tl-switches">
          <RangePick value={dates ? '' : (p.range ?? '24h')}
            onChange={(r) => go({ range: r === '24h' ? undefined : r, since: undefined, until: undefined })} />
          {dates && (
            <Pill className="tl-dates">
              {dates}
              <button type="button" aria-label="Remove the dates" title="Remove the dates" onClick={() => go({ since: undefined, until: undefined })}>
                <Icon name="x" size={12} />
              </button>
            </Pill>
          )}
          <Segmented<string> label="Order" value={order} options={ORDERS} onChange={(o) => go({ order: pickOrder(o) })} />
        </div>
      </div>
      <Paged list={{ ...list, error: refused ? undefined : list.error }} empty={p.q ? 'No traces match this filter.' : 'No traces in this range'}
        emptyAction={p.q && <a className="link" href={listHref({ ...p, q: undefined, view: undefined })}>Clear filter</a>}>
        <Table label="Traces" rows={list.rows} to={traceHref} cols={[
          ['Time (UTC)', (t) => when(t.started_at, now), 'tl-muted'], ['Name', (t) => <><a className="ent" href={traceHref(t)}>{t.name || t.trace_id}</a><Matches t={t} /></>],
          ['User', (t) => <IdLink kind="users" id={t.user_id} />], ['Session', (t) => <IdLink kind="sessions" id={t.session_id} />],
          ['Duration', (t) => duration(t.duration_ms), 'r'], ['Steps', (t) => count(t.spans), 'r'], ['Calls', (t) => count(t.calls), 'r'],
          ['Cost', (t) => money(t.cost_usd), 'r'], ['Tokens', (t) => tokens(traceTokens(t)), 'r'], ['Errors', (t) => <Errors n={t.errors} />, 'r'],
          ['Tags', (t) => t.tags.map((g) => <Pill key={g}>{g}</Pill>), 'tl-tags'], ['Environment', (t) => t.environment || 'default'],
        ]} />
        <Cards label="Trace cards" rows={list.rows} to={traceHref}
          head={(t) => <><b>{t.name || t.trace_id}</b><Status tone={t.status === 'error' ? 'fail' : 'ok'}>{t.status}</Status></>}
          facts={(t) => [`${when(t.started_at, now)} UTC`, duration(t.duration_ms), money(t.cost_usd), plural(t.spans, 'step'), plural(t.calls, 'call')]}
          links={(t) => <><IdLink kind="users" id={t.user_id} /><IdLink kind="sessions" id={t.session_id} /><Matches t={t} /></>} />
      </Paged>
    </div>
  );
}
