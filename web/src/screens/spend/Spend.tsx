// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The spend screen: this month against the same days of last month, day by day, and split by group,
// operation, model, vendor, tenant, caller (the key or person that made the call) or variant. It reads
// GET /admin/v1/spend twice, once per month, and sums the rows, except for calls: a call that fell back
// is on two vendors' rows, so the count comes from the total. For the current month, a card under the figures lists
// the budgets near a limit (NearLimit.tsx).
import { type ReactNode, useRef, useState } from 'react';
import type { SpendReport } from '../../api/types';
import { count, dateShort, money, NONE, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { EntityLink, type EntityKind } from '../../ui/EntityLink';
import { FilterBar } from '../../ui/FilterBar';
import { type Facet, type Filters, filtersFrom } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, Icon, IconButton, Segmented } from '../../ui/kit';
import { CALL_FACETS } from '../calls/calls';
import { Chart } from './Chart';
import { NearLimit } from './NearLimit';
import {
  callsLink, dailyCost, deltaText, isoMidnight, type KeyTotal, type Month, monthOf, nextMonth, previousMonth, type Row, sameDays, totalsByKey,
} from './data';

type By = 'group' | 'operation' | 'model' | 'vendor' | 'tenant' | 'caller' | 'variant';
const BY: { value: By; label: string }[] = [
  { value: 'group', label: 'Group' },
  { value: 'operation', label: 'Operation' },
  { value: 'model', label: 'Model' },
  { value: 'vendor', label: 'Vendor' },
  { value: 'tenant', label: 'Tenant' },
  { value: 'caller', label: 'Caller' },
  { value: 'variant', label: 'Variant' },
];
// A key opens its calls only when the calls screen filters by its dimension: variant and caller are not
// among them.
const opens = (b: By) => CALL_FACETS.some((f) => f.key === b);
const FACETS: Facet[] = [
  { key: 'group', label: 'group' },
  { key: 'operation', label: 'operation' },
];
const DAY = 86_400_000;

function sum<T>(items: T[], f: (t: T) => number): number {
  return items.reduce((s, t) => s + f(t), 0);
}

// short is a day of m as "Nov 23"; dateShort reads local time, so it gets a local date.
function short(m: Month, day: number): string {
  return dateShort(new Date(m.start.getUTCFullYear(), m.start.getUTCMonth(), day).toISOString());
}

// change is "+8.4%" or "−2.6%" for cur against prev, or nothing when prev is 0.
function change(cur: number, prev: number): string {
  return prev > 0 ? deltaText(cur / prev - 1) : '';
}

// Total is the month's total, which counts each call once. The demo's fixtures and an older server send
// none, and the screen then sums the rows.
type Total = SpendReport['total'] | undefined;

// Shown is the last answer the screen drew, kept while the next one loads so the page does not blank.
interface Shown { by: By; month: string; cur: Row[]; curTotal: Total; prev: Row[] }

export function Spend({ query }: { query: URLSearchParams }) {
  const now = new Date();
  const month = monthOf(query.get('month'), now);
  const prevMonth = previousMonth(month);
  const thisMonth = monthOf(null, now);
  const isCurrent = month.key === thisMonth.key;
  const byParam = query.get('by');
  const by: By = BY.some((b) => b.value === byParam) ? (byParam as By) : 'group';
  const key = query.get('key') || undefined;
  const filters = filtersFrom(query, FACETS);
  const [free, setFree] = useState('');

  const ask = (m: Month) => ({ by, interval: 'day', since: isoMidnight(m.start), until: isoMidnight(m.end), ...filters });
  const cur = useApi<SpendReport>('/admin/v1/spend', ask(month));
  const prev = useApi<SpendReport>('/admin/v1/spend', ask(prevMonth));

  const last = useRef<Shown | null>(null);
  if (cur.data && prev.data) last.current = { by, month: month.key, cur: cur.data.rows, curTotal: cur.data.total, prev: prev.data.rows };
  const shown = last.current?.month === month.key ? last.current : null;

  // at is this screen's address with changes to the hash query; undefined removes a parameter.
  const at = (changes: Record<string, string | undefined>) => {
    const q = new URLSearchParams(query);
    for (const [k, v] of Object.entries(changes)) {
      if (v === undefined || v === '') q.delete(k);
      else q.set(k, v);
    }
    const s = q.toString();
    return '#/spend' + (s ? `?${s}` : '');
  };
  const go = (changes: Record<string, string | undefined>) => navigate(at(changes));
  const toMonth = (m: Month) => go({ month: m.key === thisMonth.key ? undefined : m.key });

  const onFilter = (next: Filters, text: string) => {
    setFree(text);
    go(Object.fromEntries(FACETS.map((f) => [f.key, next[f.key]])));
  };

  const error = cur.error ?? prev.error;
  let body: ReactNode = null;
  if (error) {
    body = <ErrorState error={error} onRetry={() => { cur.reload(); prev.reload(); }} />;
  } else if (shown) {
    body = (
      <View
        month={month}
        prevMonth={prevMonth}
        isCurrent={isCurrent}
        now={now}
        by={shown.by}
        selected={key}
        filters={filters}
        cur={shown.cur}
        curTotal={shown.curTotal}
        prev={shown.prev}
        clearHref={Object.keys(filters).length ? at(Object.fromEntries(FACETS.map((f) => [f.key, undefined]))) : undefined}
        onBy={(b) => go({ by: b === 'group' ? undefined : b, key: undefined })}
        onKey={(k) => go({ key: k === key ? undefined : k })}
        segBy={by}
      />
    );
  }

  return (
    <div className="spend">
      <SectionHeader
        tab="spend"
        actions={
          <>
            <IconButton icon="chevr" label="Previous month" className="spend-back" onClick={() => toMonth(prevMonth)} />
            <Button size="sm" icon="cal" onClick={() => toMonth(thisMonth)}>{month.long}</Button>
            <IconButton icon="chevr" label="Next month" disabled={isCurrent} onClick={() => toMonth(nextMonth(month))} />
          </>
        }
      />
      <div className="scroll">
        <div className="content">
          <div className="spend-filter">
            <FilterBar facets={FACETS} value={filters} free={free} onChange={onFilter} placeholder="Filter spend" />
            {free.trim() !== '' && <p className="spend-hint">Filter with group: or operation:.</p>}
          </div>
          {body}
        </div>
      </div>
    </div>
  );
}

interface ViewProps {
  month: Month;
  prevMonth: Month;
  isCurrent: boolean;
  now: Date;
  by: By; // the dimension of the rows shown
  segBy: By; // the dimension asked, which the control shows while its rows load
  selected?: string;
  filters: Filters;
  cur: Row[];
  curTotal: Total;
  prev: Row[];
  clearHref?: string; // the address without the filter, when one is set
  onBy(b: By): void;
  onKey(k: string): void;
}

// PAGE is the kind of page a breakdown key opens, for the dimensions whose names have one: a caller and a variant
// have none.
const PAGE: Partial<Record<By, EntityKind>> = { group: 'group', operation: 'operation', model: 'model', vendor: 'vendor', tenant: 'tenant' };

function View({ month, prevMonth, isCurrent, now, by, segBy, selected, filters, cur, curTotal, prev, clearHref, onBy, onKey }: ViewProps) {
  const phone = usePhone();
  const today = isCurrent ? now.getUTCDate() : undefined;
  const total = sum(cur, (r) => r.cost_usd);
  const prevTotal = sum(prev, (r) => r.cost_usd);
  const prevSame = today === undefined ? prevTotal : sum(totalsByKey(prev, today), (t) => t.cost);
  const prevShort = prevMonth.name.slice(0, 3);
  const monthLink = callsLink(month.start, month.end, filters);

  // The same days of last month, "on Oct 1–23", or the whole month, "in October". The month before may
  // be shorter: on Dec 31 its same days end on Nov 30.
  const when = today ? `on ${sameDays(prevMonth, today)}` : `in ${prevMonth.name}`;
  const against = prevSame > 0
    ? <><b>{deltaText(total / prevSame - 1)}</b> against {money(prevSame)} {when}</>
    : <>Nothing spent {when}</>;

  const hasWasted = cur.some((r) => r.wasted_cost_usd !== undefined);
  const wasted = sum(cur, (r) => r.wasted_cost_usd ?? 0);
  const calls = curTotal ? curTotal.calls : sum(cur, (r) => r.calls);
  const unpriced = curTotal ? curTotal.unpriced_calls : sum(cur, (r) => r.unpriced_calls ?? 0);

  const key = selected;
  const page = key === undefined ? undefined : PAGE[by];
  const curDays = dailyCost(cur, month, key);
  const prevDays = dailyCost(prev, prevMonth, key);
  // The projection reads only the days that ended: today's running total moves with every load, a day that ended
  // does not. On the 1st none has ended, so it shows a dash.
  const closed = today === undefined ? [] : dailyCost(cur, month).slice(0, today - 1);
  const projected = closed.length ? money((sum(closed, (v) => v) / closed.length) * month.days) : NONE;

  return (
    <>
      <div className="spend-stats">
        <div className="stat">
          <div className="lb">{isCurrent ? 'Spent this month' : `Spent in ${month.long}`}</div>
          <div className="big"><a className="spend-num" href={monthLink}>{money(total)}</a></div>
          <div className="dl">{against}</div>
        </div>
        {isCurrent ? (
          <div className="stat">
            <div className="lb">Projected for {month.name}</div>
            <div className="mid">{projected}</div>
            <div className="dl">{prevMonth.name} closed at {money(prevTotal)}</div>
          </div>
        ) : (
          <div className="stat">
            <div className="lb">Calls</div>
            <div className="mid">{count(calls)}</div>
            <div className="dl">
              <a className="spend-num" href={callsLink(month.start, month.end, { ...filters, status: 'error' })}>
                {failed(sum(cur, (r) => r.errors))}
              </a>
            </div>
          </div>
        )}
        {hasWasted && (
          <div className="stat">
            <div className="lb">Spent on failed attempts</div>
            <div className="mid"><a className="spend-num" href={callsLink(month.start, month.end, { ...filters, status: 'error' })}>{money(wasted)}</a></div>
            {total > 0 && <div className="dl">{percent(wasted / total)} of spend</div>}
          </div>
        )}
      </div>
      {unpriced > 0 && (
        <p className="spend-unpriced">
          <Icon name="info" size={14} />
          {unpriced === 1 ? '1 call had no price and counts as $0.' : `${count(unpriced)} calls had no price and count as $0.`}
        </p>
      )}
      {isCurrent && <NearLimit />}

      <Card>
        <CardHeader title={key === undefined ? 'Daily spend' : <>Daily spend: {page ? <EntityLink kind={page} name={key} preview={false} /> : <span className="mono">{key}</span>}</>}>
          <div className="spend-legend">
            <span><i />{month.name}</span>
            <span><i className="prev" />{prevMonth.name}</span>
          </div>
        </CardHeader>
        <Chart
          days={month.days}
          current={today === undefined ? curDays : curDays.slice(0, today)}
          previous={prevDays}
          label={(d) => short(month, d)}
          previousLabel={(d) => short(prevMonth, d)}
          monthName={month.name}
          previousName={prevMonth.name}
          today={today}
          ariaLabel={`Daily spend${key === undefined ? '' : ` of ${key}`}, ${month.long} against ${prevMonth.long}`}
          onOpen={key !== undefined && !opens(by) ? undefined : (d) => {
            const since = new Date(month.start.getTime() + (d - 1) * DAY);
            navigate(callsLink(since, new Date(since.getTime() + DAY), key === undefined ? filters : { ...filters, [by]: key }));
          }}
        />
      </Card>

      <div className="spend-gap" />

      <Card>
        <CardHeader title="Breakdown">
          {phone ? (
            // Seven options do not fit a phone's width as a pill: there the picker is a select.
            <select className="input" aria-label="Break down by" value={segBy} onChange={(e) => onBy(e.target.value as By)}>
              {BY.map((b) => <option key={b.value} value={b.value}>{b.label}</option>)}
            </select>
          ) : (
            <Segmented<By> label="Break down by" value={segBy} options={BY} onChange={onBy} />
          )}
        </CardHeader>
        <Breakdown
          by={by}
          rows={totalsByKey(cur)}
          prev={totalsByKey(prev, today)}
          total={total}
          prevShort={prevShort}
          selected={key}
          link={opens(by) ? (k) => callsLink(month.start, month.end, { ...filters, [by]: k }) : undefined}
          onKey={onKey}
          empty={clearHref ? `No calls in ${isCurrent ? month.name : month.long} match this filter.`
            : isCurrent ? `No calls in ${month.name} yet.` : `No calls in ${month.long}.`}
          clearHref={clearHref}
        />
      </Card>
    </>
  );
}

function failed(n: number): string {
  return n === 1 ? '1 failed attempt' : `${count(n)} failed attempts`;
}

function Breakdown({ by, rows, prev, total, prevShort, selected, link, onKey, empty, clearHref }: {
  by: By;
  rows: KeyTotal[];
  prev: KeyTotal[];
  total: number;
  prevShort: string;
  selected?: string;
  link?: (key: string) => string; // none when the calls screen cannot filter by the dimension
  onKey(key: string): void;
  empty: string;
  clearHref?: string;
}) {
  if (!rows.length) {
    return <EmptyState className="spend-empty" title={empty} action={clearHref && <a className="link" href={clearHref}>Clear the filter</a>} />;
  }
  const before = new Map(prev.filter((t) => !t.others).map((t) => [t.key, t.cost]));
  return (
    <div className="spend-bd">
      <div className="tr th">
        <span>{BY.find((b) => b.value === by)!.label}</span>
        <span>Calls</span>
        <span>Spend</span>
        <span>Share</span>
        <span>vs {prevShort}</span>
      </div>
      {rows.map((t) => {
        const share = total > 0 ? t.cost / total : 0;
        const on = !t.others && t.key === selected;
        // A row with no key (calls refused before they had one) has nothing to select, and the calls
        // list cannot filter for an empty value, so it has no link either.
        const plain = t.others || t.key === '';
        return (
          <div key={t.others ? '\u0000others' : t.key} className={on ? 'tr on' : 'tr'}>
            {plain ? (
              <span className="nm muted">{t.others ? 'Others' : `No ${by}`}</span>
            ) : (
              <span className="nm">
                {link
                  ? <a className="ent mono spend-key" href={link(t.key)} title={t.key}>{t.key}</a>
                  : <span className="mono spend-key" title={t.key}>{t.key}</span>}
                <IconButton icon="chart" label={`Show ${t.key} on the chart`} className="spend-pick" aria-pressed={on} onClick={() => onKey(t.key)} />
              </span>
            )}
            <span className="muted">
              {plain || !link ? count(t.calls) : <a className="spend-num" href={link(t.key)} aria-label={`Calls of ${t.key}`}>{count(t.calls)}</a>}
            </span>
            <span>{money(t.cost)}</span>
            <span className="share"><span className="bar"><i style={{ width: `${Math.min(100, share * 100)}%` }} /></span>{percent(share)}</span>
            <span className="muted">{t.others ? '' : change(t.cost, before.get(t.key) ?? 0)}</span>
          </div>
        );
      })}
    </div>
  );
}
