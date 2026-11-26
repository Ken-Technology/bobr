// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The call list: every call through the gateway, newest first, one row per call with its attempts
// grouped under it, a filter bar, and the open call's panel floating over the rows.
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { api, type Query } from '../../api/client';
import type { CallList, CallRow } from '../../api/types';
import { count, dateShort, duration, money, timeOfDay } from '../../lib/format';
import { navigate } from '../../shell/route';
import { FilterBar } from '../../ui/FilterBar';
import { type Filters, filterHref, filtersFrom } from '../../ui/filter';
import { Button, EmptyState, ErrorState, Icon, PageHeader, Pill, Segmented, Status } from '../../ui/kit';
import { CallPanel } from './CallPanel';
import { CALL_FACETS, type CallGroup, callQuery, groupCalls, outcomeOf, pickOf, span, statusOf } from './calls';
import './calls.css';

const PAGE = 100;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const PHONE = '(max-width: 767px)';

type Show = 'all' | 'failed' | 'other';

// callHref is the list with filters, with the call id's panel open when id is set.
function callHref(id: string | undefined, filters: Filters): string {
  return filterHref(id ? `calls/${encodeURIComponent(id)}` : 'calls', filters);
}

// usePhone follows the phone breakpoint, where the Show control moves under the header.
function usePhone(): boolean {
  return useSyncExternalStore(
    (fn) => {
      const m = window.matchMedia?.(PHONE);
      m?.addEventListener('change', fn);
      return () => m?.removeEventListener('change', fn);
    },
    () => window.matchMedia?.(PHONE).matches ?? false,
  );
}

interface List { key: string; rows: CallRow[]; next: string; loading: boolean; error?: unknown; failed?: string }

// useCallList loads the list's pages for the filters: the first on a new filter, the next on more().
// Every row loaded so far is kept; an answer to an older request is dropped.
function useCallList(filters: Filters) {
  const key = JSON.stringify(callQuery(filters));
  const [list, setList] = useState<List>({ key, rows: [], next: '', loading: true });
  const seq = useRef(0);

  const load = useCallback((cursor: string) => {
    const id = ++seq.current;
    setList((l) => (cursor && l.key === key ? { ...l, loading: true, error: undefined } : { key, rows: [], next: '', loading: true }));
    const query: Query = { ...(JSON.parse(key) as Query), limit: PAGE, cursor: cursor || undefined };
    api.get<CallList>('/admin/v1/calls', query).then(
      (page) => {
        if (seq.current !== id) return;
        const calls = page.calls ?? [];
        setList((l) => ({ key, rows: cursor ? [...l.rows, ...calls] : calls, next: page.next_cursor ?? '', loading: false }));
      },
      (error: unknown) => {
        if (seq.current !== id) return;
        setList((l) => ({ ...l, key, loading: false, error, failed: cursor }));
      },
    );
  }, [key]);

  useEffect(() => {
    load('');
    return () => {
      seq.current++;
    };
  }, [load]);

  const current: List = list.key === key ? list : { key, rows: [], next: '', loading: true };
  return { ...current, more: () => load(current.next), retry: () => load(current.failed ?? '') };
}

// when is the time of day for a call today, else the date and the minute: "Nov 20, 14:03".
function when(iso: string | undefined, now: Date): string {
  if (!iso) return '';
  const d = new Date(iso);
  const today = d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate();
  return today ? timeOfDay(iso) : `${dateShort(iso)}, ${timeOfDay(iso).slice(0, 5)}`;
}

function Row({ g, open, filters, now }: { g: CallGroup; open: boolean; filters: Filters; now: Date }) {
  const r = g.latest;
  const tries = r.attempt ?? 1;
  const st = statusOf(r);
  const at = when(r.started_at, now);
  return (
    <a className={open ? 'ctr sel' : 'ctr'} href={callHref(r.call_id || r.id, filters)} aria-current={open ? 'true' : undefined}>
      <span className="c-time">{at}</span>
      <span className="cell c-op">
        <span className="mono">{r.operation}</span>
        {r.sensitive && <span className="lk" title="Sensitive: text never stored"><Icon name="lock" size={12} /></span>}
        {st.tone !== 'ok' && <span className={`c-why ${st.tone}`}>{st.text}</span>}
      </span>
      <span className="cell c-model">
        <span className="mono">{r.model}</span>
        {pickOf(r)?.stale && <Pill tone="amber" title={`Picked ${r.picked}; ${r.model} ran`}>stale</Pill>}
      </span>
      <span className="cell c-vendor">
        <span className="mono">{r.vendor}</span>
        {r.payer === 'tenant' && <Pill tone="outline" title="Paid by the tenant's own key">tenant key</Pill>}
        {tries > 1 && <span className="fbk" title={`Fell back after ${tries} attempts`}><Icon name="fallback" size={14} /></span>}
      </span>
      <span className="r c-cost">{money(g.cost)}</span>
      <span className="r c-lat">{duration(span(g.first, r))}</span>
      <span className="c-st"><Status tone={st.tone}>{st.text}</Status></span>
      <span className="c-meta">
        <span className={`c-dot ${st.tone}`} />
        <span className="mono">{r.model}</span>
        {pickOf(r)?.stale && <Pill tone="amber">stale</Pill>}
        <span className="dt">·</span>
        <span className="mono">{r.vendor}</span>
        {r.payer === 'tenant' && <Pill tone="outline">tenant key</Pill>}
        {tries > 1 && <span className="fbk"><Icon name="fallback" size={12} /></span>}
        <span className="dt">·</span>
        <span>{at}</span>
      </span>
    </a>
  );
}

function Empty({ filters }: { filters: Filters }) {
  const keys = Object.keys(filters);
  if (!keys.length) return <EmptyState title="No calls yet.">Calls through the gateway show up here.</EmptyState>;
  if (keys.length === 1 && filters.outcome === 'failed') return <EmptyState title="No failed calls." />;
  return <EmptyState title="No calls match these filters." />;
}

export function Calls({ openId, query }: { openId?: string; query: URLSearchParams }) {
  const filters = filtersFrom(query, CALL_FACETS);
  const list = useCallList(filters);
  const phone = usePhone();
  // outcome is read from the rows here, as the API filters rows; see callQuery.
  const groups = groupCalls(list.rows).filter((g) => !filters.outcome || outcomeOf(g.latest) === filters.outcome);
  const now = new Date();

  const go = (id: string | undefined, f: Filters) => navigate(callHref(id, f));

  // A call id typed in the filter opens its call and keeps the filters; other free text is the
  // operation's name.
  const onFilter = (typed: Filters, free: string) => {
    const text = free.trim();
    if (UUID.test(text)) {
      go(text.toLowerCase(), { ...filters, ...typed });
      return;
    }
    go(openId, text && !typed.operation ? { ...typed, operation: text } : typed);
  };

  // Failed is the failed calls, outcome:failed. It drops a status filter, which is an attempt's.
  const show: Show = filters.outcome === 'failed' ? 'failed' : filters.outcome || filters.status ? 'other' : 'all';
  const setShow = (v: Show) => {
    const next = { ...filters };
    delete next.status;
    delete next.outcome;
    if (v === 'failed') next.outcome = 'failed';
    go(openId, next);
  };
  const showControl = (
    <Segmented<Show>
      label="Show"
      value={show}
      onChange={setShow}
      options={[{ value: 'all', label: 'All' }, { value: 'failed', label: 'Failed' }]}
    />
  );

  let body;
  if (list.error && !groups.length) {
    body = <ErrorState error={list.error} onRetry={list.retry} />;
  } else if (!list.loading && !groups.length && list.next) {
    // The outcome filter kept none of the calls loaded so far, and older ones are left to load.
    const loaded = groupCalls(list.rows).length;
    const what = Object.keys(filters).length === 1 && filters.outcome === 'failed' ? 'failed' : 'match these filters';
    body = (
      <EmptyState
        title={`None of the latest ${count(loaded)} ${loaded === 1 ? 'call' : 'calls'} ${what}.`}
        action={<Button size="sm" onClick={list.more}>Load more</Button>}
      />
    );
  } else if (!list.loading && !groups.length) {
    body = <Empty filters={filters} />;
  } else {
    body = (
      <div className="scroll calls">
        <div className="ctr th">
          <span>Time</span><span>Operation</span><span>Model</span><span>Vendor</span>
          <span className="r">Cost</span><span className="r">Latency</span><span>Status</span>
        </div>
        {groups.map((g) => {
          const id = g.latest.call_id || g.latest.id;
          return <Row key={id} g={g} open={!!openId && id === openId} filters={filters} now={now} />;
        })}
        {list.error ? (
          <ErrorState className="calls-more" error={list.error} onRetry={list.retry} />
        ) : list.next ? (
          <div className="calls-more">
            <Button size="sm" disabled={list.loading} onClick={list.more}>{list.loading ? 'Loading' : 'Load more'}</Button>
          </div>
        ) : null}
        {groups.length > 0 && (
          <div className="legend2">
            <span><Icon name="fallback" size={14} className="fbk" />Fell back to another vendor</span>
            <span><Icon name="lock" size={12} />Sensitive, text not stored</span>
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="calls-page">
      <PageHeader icon="calls" title="Calls" actions={phone ? undefined : showControl} />
      <div className="calls-bar">
        {/* Keyed by the open call: opening or closing one resets the field to the filters, so a typed call id does not stay. */}
        <FilterBar key={openId ?? ''} facets={CALL_FACETS} value={filters} onChange={onFilter} placeholder="Filter or call id" />
        {phone && showControl}
      </div>
      {body}
      {openId && <CallPanel key={openId} id={openId} onClose={() => go(undefined, filters)} />}
    </div>
  );
}
