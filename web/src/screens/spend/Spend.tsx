// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The spend screen: this month against the same days of last month, day by day, and split by group,
// operation, model, vendor, tenant, caller (the key or person that made the call) or variant. It reads
// GET /admin/v1/spend twice, once per month, and sums the rows, except for calls: a call that fell back
// is on two vendors' rows, so the count comes from the total. For the current month, a card under the figures lists
// the budgets near a limit (NearLimit.tsx).
// The daily chart is the kit's chart card, as the dashboards draw one: a title, a line under it, an expand control
// that opens the same spend large on the Overview dashboard, and the legend under the plot. In the running month it
// draws the days up to today, and today, a day still open, as the kit draws an open bucket.
// Under the header is one toolbar: the month (previous, a menu of the last twelve, next) where a list has its range,
// then the filter, built from the two keys the report takes. Both live in the address. The breakdown is the kit's
// table in a card, with its columns menu and row height beside the dimension it is split by.
import { type ReactNode, useRef } from 'react';
import type { SpendReport } from '../../api/types';
import { count, dateShort, money, NONE, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { ChartCard } from '../../ui/ChartCard';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink, type EntityKind } from '../../ui/EntityLink';
import { type Filters, filtersFrom, termOf } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Button, Card, CardHeader, Icon, IconButton, Segmented } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { fromAddress, toAddress } from '../../ui/listTools';
import { RangeChip } from '../../ui/RangeChip';
import { Toolbar } from '../../ui/Toolbar';
import { adhocHref } from '../dashboards/adhoc';
import { DEFAULT_RANGE } from '../dashboards/address';
import { QUICKSTART } from '../quickstart/Quickstart';
import { Chart } from './Chart';
import { NearLimit } from './NearLimit';
import {
  callsLink, changeText, dailyCost, deltaText, isoMidnight, type KeyTotal, type Month, monthOf, nextMonth, previousMonth, type Row, sameDays, shareText, totalsByKey,
} from './data';

type By = 'group' | 'operation' | 'model' | 'vendor' | 'tenant' | 'caller' | 'variant';
// many is the dimension's plural, as the breakdown's states and its count say it.
const BY: { value: By; label: string; many: string }[] = [
  { value: 'group', label: 'Group', many: 'Groups' },
  { value: 'operation', label: 'Operation', many: 'Operations' },
  { value: 'model', label: 'Model', many: 'Models' },
  { value: 'vendor', label: 'Vendor', many: 'Vendors' },
  { value: 'tenant', label: 'Tenant', many: 'Tenants' },
  { value: 'caller', label: 'Caller', many: 'Callers' },
  { value: 'variant', label: 'Variant', many: 'Variants' },
];
// A key opens its calls only when the calls list filters by its dimension (#/calls?group=, ?operation=, ?model=,
// ?vendor=, ?tenant=): a caller and a variant have no such filter.
const OPENS: readonly By[] = ['group', 'operation', 'model', 'vendor', 'tenant'];
const opens = (b: By) => OPENS.includes(b);
// What the spend report filters by. A field's key is the report's parameter and the address's.
const FIELDS: FilterField[] = [
  { key: 'group', label: 'Group' },
  { key: 'operation', label: 'Operation' },
];
// MONTHS is how many months the month menu lists, this month first.
const MONTHS = 12;
const DAY = 86_400_000;

function sum<T>(items: T[], f: (t: T) => number): number {
  return items.reduce((s, t) => s + f(t), 0);
}

// short is a day of m as "Nov 23"; dateShort reads local time, so it gets a local date.
function short(m: Month, day: number): string {
  return dateShort(new Date(m.start.getUTCFullYear(), m.start.getUTCMonth(), day).toISOString());
}

// Total is the month's total, which counts each call once. The demo's fixtures and an older server send
// none, and the screen then sums the rows.
type Total = SpendReport['total'] | undefined;

// Shown is the last answer the screen drew, kept while the next one loads so the page does not blank. filtered says
// whether that answer was asked with a filter: an answer with no rows is "nothing matches" or "no spend" by it, not
// by the filter the address has by now.
interface Shown { by: By; month: string; filtered: boolean; cur: Row[]; curTotal: Total; prev: Row[] }

// emptyOf is what a month with no spend says, and the one way on. With nothing in the month before either, the
// current month is a project that has made no call yet: it is sent to the quickstart.
function emptyOf(month: Month, prevMonth: Month, isCurrent: boolean, prevSpent: boolean, toPrev: () => void, toNow: () => void): ListEmpty {
  if (!isCurrent) {
    return { icon: 'dollar', title: `No spend in ${month.long}`, body: 'No call went through the gateway that month.',
      action: <Button onClick={toNow}>Back to this month</Button> };
  }
  if (prevSpent) {
    return { icon: 'dollar', title: `No spend in ${month.name} yet`, body: 'Calls made this month show here with what they cost.',
      action: <Button onClick={toPrev}>See {prevMonth.name}</Button> };
  }
  return { icon: 'dollar', title: 'No spend yet', body: 'Every call that goes through the gateway shows here with what it cost.',
    action: <Button variant="primary" href={QUICKSTART}>Send your first call</Button> };
}

export function Spend({ query }: { query: URLSearchParams }) {
  const now = new Date();
  const month = monthOf(query.get('month'), now);
  const prevMonth = previousMonth(month);
  const thisMonth = monthOf(null, now);
  const isCurrent = month.key === thisMonth.key;
  const byParam = query.get('by');
  const by: By = BY.some((b) => b.value === byParam) ? (byParam as By) : 'group';
  const key = query.get('key') || undefined;
  const filters = filtersFrom(query, FIELDS);

  const ask = (m: Month) => ({ by, interval: 'day', since: isoMidnight(m.start), until: isoMidnight(m.end), ...filters });
  const cur = useApi<SpendReport>('/admin/v1/spend', ask(month));
  const prev = useApi<SpendReport>('/admin/v1/spend', ask(prevMonth));

  const last = useRef<Shown | null>(null);
  if (cur.data && prev.data) {
    last.current = { by, month: month.key, filtered: Object.keys(filters).length > 0, cur: cur.data.rows, curTotal: cur.data.total, prev: prev.data.rows };
  }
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

  // The builder holds the filter as one text, "group:support operation:support.reply"; the address holds each value
  // under its key, as it always has.
  const onFilter = (text: string) => {
    const next = toAddress(text, '', FIELDS).filters;
    go(Object.fromEntries(FIELDS.map((f) => [f.key, next[f.key]])));
  };
  const clearFilter = () => go(Object.fromEntries(FIELDS.map((f) => [f.key, undefined])));

  // The month menu: this month and the eleven before it, and the shown month when it is older.
  const months: Month[] = [thisMonth];
  while (months.length < MONTHS) months.push(previousMonth(months[months.length - 1]));
  if (!months.some((m) => m.key === month.key)) months.push(month);

  const error = cur.error ?? prev.error;
  const empty = emptyOf(month, prevMonth, isCurrent, !!shown?.prev.length, () => toMonth(prevMonth), () => toMonth(thisMonth));
  // The column holds the page, or one state in its place: the first read on its way, a read that failed, or a month
  // with nothing to show and nothing to compare it with.
  let state = true;
  let body: ReactNode;
  if (error || !shown) {
    body = <ListBody label="Spend" loading={!error} error={error} onRetry={() => { cur.reload(); prev.reload(); }} count={0} />;
  } else if (!shown.cur.length && !shown.prev.length && !shown.filtered) {
    body = <ListBody label="Spend" count={0} empty={empty} />;
  } else {
    state = false;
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
        empty={empty}
        filtered={shown.filtered}
        onClear={clearFilter}
        onBy={(b) => go({ by: b === 'group' ? undefined : b, key: undefined })}
        onKey={(k) => go({ key: k === key ? undefined : k })}
        segBy={by}
      />
    );
  }

  return (
    <div className="spend">
      <SectionHeader tab="spend" />
      <Toolbar label="Spend">
        <span className="sp-month" role="group" aria-label="Month">
          <IconButton icon="chevr" label="Previous month" className="sp-step sp-back" onClick={() => toMonth(prevMonth)} />
          <RangeChip label="Month" value={month.key} options={months.map((m) => ({ value: m.key, label: m.long }))}
            onChange={(k) => toMonth(monthOf(k, now))} />
          <IconButton icon="chevr" label="Next month" className="sp-step" disabled={isCurrent} onClick={() => toMonth(nextMonth(month))} />
        </span>
        <FilterBuilder fields={FIELDS} value={fromAddress(filters, '', FIELDS)} onChange={onFilter} />
      </Toolbar>
      <div className="scroll">
        {/* The kit's wide column: it starts at the toolbar's left edge at every width. */}
        <div className={state ? 'content wide sp-col sp-state' : 'content wide sp-col'}>{body}</div>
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
  empty: ListEmpty; // what the breakdown says when the month has no spend
  filtered: boolean; // the rows were asked with a filter
  onClear(): void; // takes the filter away
  onBy(b: By): void;
  onKey(k: string): void;
}

// PAGE is the kind of page a breakdown key opens, for the dimensions whose names have one: a caller and a variant
// have none.
const PAGE: Partial<Record<By, EntityKind>> = { group: 'group', operation: 'operation', model: 'model', vendor: 'vendor', tenant: 'tenant' };

function View({ month, prevMonth, isCurrent, now, by, segBy, selected, filters, cur, curTotal, prev, empty, filtered, onClear, onBy, onKey }: ViewProps) {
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

      <DailyChart month={month} prevMonth={prevMonth} today={today} now={now} by={by} selected={key} filters={filters}
        current={curDays} previous={prevDays} />

      <div className="spend-gap" />

      <Breakdown
        by={by}
        rows={totalsByKey(cur)}
        prev={totalsByKey(prev, today)}
        total={total}
        prevShort={prevShort}
        selected={key}
        link={opens(by) ? (k) => callsLink(month.start, month.end, { ...filters, [by]: k }) : undefined}
        onKey={onKey}
        empty={empty}
        filtered={filtered}
        onClear={onClear}
        picker={phone ? (
          // Seven options do not fit a phone's width as a pill: there the picker is a select.
          <select className="input sp-by" aria-label="Break down by" value={segBy} onChange={(e) => onBy(e.target.value as By)}>
            {BY.map((b) => <option key={b.value} value={b.value}>{b.label}</option>)}
          </select>
        ) : (
          <Segmented<By> label="Break down by" value={segBy} options={BY} onChange={onBy} />
        )}
      />
    </>
  );
}

// HOUR is an hour in milliseconds.
const HOUR = 3_600_000;

// DailyChart is the month day by day against the month before, in the kit's chart card. A past month draws all its
// days; the running month draws the days up to today, and today is open: the kit joins it with a dashed segment
// and says "so far". The month before is the same days, the dashed gray line. A day opens its calls, by a press on
// the plot or the reading's link, of the key on the chart when the call list filters by its dimension. The key is
// named in the card's header as its record's tag, or as a plain chip when it has no page (a caller, a variant).
// The card writes no total: the month's is the page's headline, and a key's is its row of the breakdown.
function DailyChart({ month, prevMonth, today, now, by, selected: key, filters, current, previous }: {
  month: Month; prevMonth: Month; today?: number; now: Date; by: By; selected?: string; filters: Filters; current: number[]; previous: number[];
}) {
  const cur = today === undefined ? current : current.slice(0, today);
  const page = key === undefined ? undefined : PAGE[by];
  const canOpen = key === undefined || opens(by);
  const scoped = key === undefined ? filters : { ...filters, [by]: key };
  const dayLink = (d: number) => {
    const since = new Date(month.start.getTime() + (d - 1) * DAY);
    return callsLink(since, new Date(since.getTime() + DAY), scoped);
  };
  // Expand opens the same spend large on the Overview dashboard: the month up to now, the page's filter and the key.
  const until = new Date(Math.min(month.end.getTime(), Math.floor(now.getTime() / HOUR) * HOUR + HOUR)).toISOString().replace(/\.\d+Z$/, 'Z');
  const where = Object.entries(scoped).filter(([, v]) => v).map(([k, v]) => termOf({ key: k, op: 'eq', values: [v] })).join(' ');
  return (
    <ChartCard className="sp-daily" title="Daily spend" subtitle={`${month.name} against ${prevMonth.name}, per day`}
      expandHref={adhocHref({ name: 'overview', range: DEFAULT_RANGE, since: isoMidnight(month.start), until, where }, { measure: 'cost_usd', by })}
      actions={key === undefined ? undefined : page ? <EntityLink kind={page} name={key} variant="tag" /> : <Chip outline>{key}</Chip>}>
      <Chart
        days={month.days}
        start={month.start}
        current={cur}
        previous={previous}
        label={(d) => short(month, d)}
        previousLabel={(d) => short(prevMonth, d)}
        monthName={month.name}
        previousName={prevMonth.name}
        today={today}
        ariaLabel={`Daily spend${key === undefined ? '' : ` of ${key}`}, ${month.long} against ${prevMonth.long}`}
        dayHref={canOpen ? dayLink : undefined}
        onOpen={canOpen ? (d) => navigate(dayLink(d)) : undefined}
      />
    </ChartCard>
  );
}

function failed(n: number): string {
  return n === 1 ? '1 failed attempt' : `${count(n)} failed attempts`;
}

// The others row and a row with no key (calls refused before they had one) have nothing to select, and the calls
// list cannot filter for an empty value, so they have no link either.
const plain = (t: KeyTotal) => t.others || t.key === '';

// Breakdown is the card under the chart: the month's keys of one dimension, the costliest first, in the kit's table.
// Its header holds what the table is split by (picker), then which columns show and how tall the rows are. The table
// is in the server's order and has no sort. The row of the key on the chart is marked with a class of this screen
// (sp-on), which the sheet tints: DataTable's activeKey would scroll the page to it when the address names a key.
function Breakdown({ by, rows, prev, total, prevShort, selected, link, onKey, empty, filtered, onClear, picker }: {
  by: By;
  rows: KeyTotal[];
  prev: KeyTotal[];
  total: number;
  prevShort: string;
  selected?: string;
  link?: (key: string) => string; // none when the calls list cannot filter by the dimension
  onKey(key: string): void;
  empty: ListEmpty;
  filtered: boolean;
  onClear(): void;
  picker: ReactNode;
}) {
  const dim = BY.find((b) => b.value === by)!;
  const [density, setDensity] = useDensity('spend');
  const page = PAGE[by];
  const before = new Map(prev.filter((t) => !t.others).map((t) => [t.key, t.cost]));
  // The four totals keep a width of their own, so they stand together at the right and the name has the rest.
  const columns: Column<KeyTotal>[] = [
    { key: 'name', header: dim.label, hideable: false,
      cell: (t) => (plain(t) ? <span className="muted">{t.others ? 'Others' : `No ${by}`}</span> : (
        // The row's own name is plain text, not a tag: a link to its page for a record that has one (EntityLink's
        // text variant, its default), and words for a caller and a variant, which have none.
        page ? <EntityLink kind={page} name={t.key} className="sp-key" title={t.key} /> : <span className="sp-key" title={t.key}>{t.key}</span>
      )) },
    { key: 'calls', header: 'Calls', align: 'right', width: '112px', phone: 'line', phoneLabel: true,
      cell: (t) => (plain(t) || !link ? count(t.calls) : <a className="spend-num" href={link(t.key)} aria-label={`Calls of ${t.key}`}>{count(t.calls)}</a>) },
    { key: 'spend', header: 'Spend', align: 'right', width: '132px', phone: 'end', phoneLabel: false, cell: (t) => money(t.cost) },
    { key: 'share', header: 'Share', align: 'right', width: '132px', phone: 'line', phoneLabel: true,
      cell: (t) => {
        const share = total > 0 ? t.cost / total : 0;
        // A share too small to write is "<0.1%" (shareText), never the "0.0%" of a key that spent nothing.
        return <span className="sp-share"><span className="sp-bar"><i style={{ width: `${Math.min(100, share * 100)}%` }} /></span><span className="sp-share-n">{shareText(t.cost, total)}</span></span>;
      } },
    // A change too large to compare reads "over 1,000%", with the number in its tooltip (changeText).
    { key: 'change', header: `vs ${prevShort}`, align: 'right', width: '116px', phone: 'line', phoneLabel: true,
      cell: (t) => {
        if (t.others) return null;
        const c = changeText(t.cost, before.get(t.key) ?? 0);
        return c.exact ? <span className="sp-chg" title={c.exact}>{c.text}</span> : c.text;
      } },
    // The button that shows a key on the daily chart has a column of its own, so the header says what the icon does.
    // A phone row has no header: there the button says it itself (sp-pick's words).
    { key: 'chart', header: 'Chart', align: 'right', width: '80px', phone: 'line', phoneLabel: false,
      cell: (t) => (plain(t) ? <span /> : (
        <Button size="sm" variant="ghost" icon="chart" className="sp-pick" aria-label={`Show ${t.key} on the chart`} title={`Show ${t.key} on the chart`}
          aria-pressed={t.key === selected} onClick={() => onKey(t.key)}><span className="sp-pick-w">Chart</span></Button>
      )) },
  ];
  const cols = useColumns('spend', columns);
  // The footer counts the keys: the others row and a row with no key are rows, not keys. ListBody says its count
  // whenever that is not under the total, so the keys are both. A breakdown of only such rows has rows and no key
  // to count: it passes no count, which draws the table with no footer and never the empty state.
  const keys = rows.filter((t) => !plain(t)).length;
  const counted = rows.length === 0 ? 0 : keys || undefined;
  return (
    <Card>
      <CardHeader title="Breakdown">
        {picker}
        <span className="sp-tools">
          <ColumnsMenu {...cols.menu} />
          <LayoutMenu density={density} onDensity={setDensity} />
        </span>
      </CardHeader>
      <ListBody className="sp-bd" label={dim.many} density={density} count={counted} total={counted}
        noun={[dim.label.toLowerCase(), dim.many.toLowerCase()]} filtered={filtered} onClear={onClear} empty={empty}>
        <DataTable label={`Spend by ${dim.label.toLowerCase()}`} rows={rows} columns={cols.columns}
          rowKey={(t) => (t.others ? '\u0000others' : t.key)} density={density}
          rowClass={(t) => (!plain(t) && t.key === selected ? 'sp-on' : undefined)} />
      </ListBody>
    </Card>
  );
}
