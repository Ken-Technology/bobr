// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The response cache list: for a range of time (the last hour to all time, or a custom one), what the cache
// saved over the whole project and by operation, from GET /admin/v1/cache/stats. It is built like the Traces
// list: the toolbar, ListBody, DataTable, and the operation open beside the list in a peek. Every operation is
// loaded at once, so the browser filters them (useListTools). The address is the state: the filter, the range
// (?range=, or ?since= and ?until= for a custom one; the ?window= of an older link still opens its range) and
// the sort (?sort=calls, ?sort=-calls for the highest first).
// It shows operations, counts, reasons and money, never a request's or an answer's text.
import { useMemo } from 'react';
import { count, money, NONE, percent, totalDecimals } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { useColumns, useDensity } from '../../ui/columns';
import { type Column, DataTable, type Sort } from '../../ui/DataTable';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, EmptyState, Segmented } from '../../ui/kit';
import { type ListEmpty, ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { PeekLayout } from '../../ui/Peek';
import { RangeChip } from '../../ui/RangeChip';
import { SearchField } from '../../ui/SearchField';
import { StatTile } from '../../ui/StatTile';
import { Toolbar } from '../../ui/Toolbar';
import { footOf } from '../../ui/ListKeys';
import { SendCall } from '../calls/SendCall';
import {
  CR_RANGES, type CrRange, type CrRangeName, type CrRow, type CrTotals, crBytes, crHours, crHref, crRange, crRow, crRows, crTotals, notBuilt,
  rangeFoot, rangeLabel, rangeOf, rangeWords, REASON_WORDS, sortOf, widerOf,
} from './data';
import { OperationPeek } from './OperationPeek';
import type { CacheStats } from './types';

// The two lists of Calls > Cache: this one and the prompt cache's.
const SCOPES = [
  { value: 'responses', label: 'Responses', href: '#/cache' },
  { value: 'prompt', label: 'Prompt cache', href: '#/prompt-cache' },
];

// CacheScope is the switch between the two lists, in each one's toolbar: the header's tabs are the page's only
// row of tabs. The lists have different ranges and filters, so neither is carried over. The kit places it where
// a list's scope stands: first in the row, and on a phone in the Filters sheet under "Show", so a phone's
// toolbar is the search and Filters as every list's is. Beside an open peek it is hidden, as the rest of the
// toolbar but its search is.
export function CacheScope({ value }: { value: 'responses' | 'prompt' }) {
  return (
    <Segmented<string> className="pk-hide" label="Scope" value={value} options={SCOPES}
      onChange={(v) => v !== value && navigate(SCOPES.find((s) => s.value === v)!.href)} />
  );
}

// rate is a hit rate as a cell: nothing when no call could hit, which the table draws as a dash.
const rate = (r: number | null) => (r === null ? '' : percent(r));
// partShare is the row's partial calls as a part of its calls, "6.0%", or nothing when it has none.
const partShare = (r: CrRow) => (r.partials > 0 && r.calls > 0 ? percent(r.partials / r.calls) : '');
const by = (key: 'calls' | 'hits' | 'misses' | 'bypasses' | 'refreshes' | 'partials' | 'savedUSD') => (a: CrRow, b: CrRow) => a[key] - b[key];

// The totals of a period are plain numbers at the right, not chips; the first press on a total's header puts
// the highest first. On a phone a row is the name with what it saved, then calls, hits, misses and the hit
// rate, each with its label.
const COLUMNS: Column<CrRow>[] = [
  { key: 'operation', header: 'Operation', cell: (r) => r.operation, sort: (a, b) => (a.operation < b.operation ? -1 : a.operation > b.operation ? 1 : 0) },
  { key: 'calls', header: 'Calls', align: 'right', cell: (r) => count(r.calls), sort: by('calls'), sortFirst: 'desc' },
  { key: 'hits', header: 'Hits', align: 'right', cell: (r) => count(r.hits), sort: by('hits'), sortFirst: 'desc' },
  { key: 'misses', header: 'Misses', align: 'right', cell: (r) => count(r.misses), sort: by('misses'), sortFirst: 'desc' },
  // The count alone, so every row is one line: the reasons, each with its count, are in the operation's peek.
  { key: 'bypasses', header: 'Bypasses', align: 'right', phone: 'hide', cell: (r) => count(r.bypasses), sort: by('bypasses'), sortFirst: 'desc' },
  { key: 'refreshes', header: 'Refreshes', align: 'right', phone: 'hide', cell: (r) => count(r.refreshes), sort: by('refreshes'), sortFirst: 'desc' },
  {
    key: 'partials', header: 'Partial', align: 'right', phone: 'hide', sort: by('partials'), sortFirst: 'desc',
    cell: (r) => <>{count(r.partials)}{partShare(r) && <small className="cr-note"> · {partShare(r)}</small>}</>,
  },
  // Placed by name: unplaced, a column past the table's sixth is left off a phone.
  { key: 'rate', header: 'Hit rate', align: 'right', phone: 'line', cell: (r) => rate(r.hitRate), sort: (a, b) => (a.hitRate ?? -1) - (b.hitRate ?? -1), sortFirst: 'desc' },
  { key: 'saved', header: 'Saved', align: 'right', keep: true, phone: 'end', cell: (r) => money(r.savedUSD), sort: by('savedUSD'), sortFirst: 'desc' },
];

// What a person can filter by. A key is the parameter in the address, so none is "q" or a name in KEEP. The
// rates are in percent points, as a person types them: rate:>=50.
const whole = (v: string) => count(Number(v));
const FIELDS: ListField<CrRow>[] = [
  {
    key: 'reason', label: 'Bypass reason', values: Object.keys(REASON_WORDS), words: REASON_WORDS, many: true, negatable: true,
    get: (r) => r.reasons.map(([code]) => code),
  },
  { key: 'calls', label: 'Calls', number: true, format: whole, get: (r) => r.calls },
  { key: 'hits', label: 'Hits', number: true, format: whole, get: (r) => r.hits },
  { key: 'misses', label: 'Misses', number: true, format: whole, get: (r) => r.misses },
  { key: 'bypasses', label: 'Bypasses', number: true, format: whole, get: (r) => r.bypasses },
  { key: 'rate', label: 'Hit rate', number: true, format: (v) => percent(Number(v) / 100), get: (r) => (r.hitRate === null ? null : Math.round(r.hitRate * 1000) / 10) },
  { key: 'saved', label: 'Saved', number: true, format: (v) => money(Number(v)), get: (r) => r.savedUSD },
];
const TEXT = (r: CrRow) => r.operation;
const NOUN = ['operation', 'operations'] as const;
// The range and the sort are no part of the filter: they stay through a change of it.
const KEEP = ['range', 'window', 'since', 'until', 'sort'];
const SORT_KEYS = COLUMNS.filter((c) => c.sort).map((c) => c.key);
// columnsAt are the columns with what each operation saved written to digits decimals: the kit's totalDecimals
// over the rows shown, so every row of the column has one precision.
const columnsAt = (digits: number): Column<CrRow>[] => COLUMNS.map((c) => (c.key === 'saved' ? { ...c, cell: (r) => money(r.savedUSD, digits) } : c));
const STATS = '/admin/v1/cache/stats';
const ALL_TIME: CrRange = { value: 'all' };
const keyOf = (r: CrRow) => r.operation;

// ordered is rows in the table's sort. crRows gives them by saved USD and then by name, and the sort keeps
// the order of rows that tie, so they stay by name.
function ordered(rows: CrRow[], sort: Sort): CrRow[] {
  const cmp = COLUMNS.find((c) => c.key === sort.key)?.sort;
  if (!cmp) return rows;
  const sign = sort.dir === 'desc' ? -1 : 1;
  return [...rows].sort((a, b) => sign * cmp(a, b));
}

const FIGURES: { label: string; of(t: CrTotals): string }[] = [
  { label: 'Hit rate', of: (t) => rate(t.hitRate) || NONE },
  { label: 'Saved', of: (t) => money(t.savedUSD) },
  { label: 'Time saved', of: (t) => crHours(t.savedHours) },
  { label: 'Entries', of: (t) => count(t.entries) },
  { label: 'Size', of: (t) => crBytes(t.bytes) },
];

// emptyOf is what the list says with no operation in its range. ever says the cache was used at some time:
// the range is then what hides it, and the one way on is a wider range. Never used, or with no wider range to
// look in, the page says how to turn the cache on.
function emptyOf(range: CrRange, ever: boolean, wider: (to: CrRangeName) => string): ListEmpty {
  const to = widerOf(range);
  if (!ever || !to) {
    return {
      icon: 'stack', title: 'No cached calls yet',
      body: 'Open an operation, press Edit on its Settings card, and turn on Response cache under Cache.',
      action: <Button variant="primary" href={href('operations')}>Open Operations</Button>,
    };
  }
  return {
    icon: 'stack', title: 'No cached calls in this range',
    body: `No call used the response cache in ${rangeWords(range)}.`,
    action: <Button variant="primary" href={wider(to)}>{to === 'all' ? 'Show all time' : 'Show the last 30 days'}</Button>,
  };
}

export function Responses({ open, query }: { open?: string; query: URLSearchParams }) {
  const picked = rangeOf(query);
  const { value, since, until } = picked;
  // A range that ends now ends when it was chosen, so the request stays the same until another is chosen.
  const range = useMemo(() => crRange({ value, since, until }, new Date()), [value, since, until]);
  const stats = useApi<CacheStats>(STATS, range);
  const missing = notBuilt(stats.error);
  const all = useMemo(() => (stats.data ? crRows(stats.data) : undefined), [stats.data]);
  // The filter's own address holds the open operation, so a filter changed beside a peek keeps the peek.
  const tools = useListTools({ path: open ? href('cache', open).slice(2) : 'cache', rows: all, fields: FIELDS, text: TEXT, noun: NOUN, keep: KEEP });
  const sortText = query.get('sort');
  const sort = useMemo(() => sortOf(sortText, SORT_KEYS), [sortText]);
  const rows = useMemo(() => ordered(tools.rows, sort), [tools.rows, sort]);
  const cols = useColumns('cache', useMemo(() => columnsAt(totalDecimals(rows.map((r) => r.savedUSD))), [rows]));
  const [density, setDensity] = useDensity('cache');
  // to is the list's address with its range, its sort and its filter, operation open beside it; a patch changes
  // the range or the sort.
  const to = (operation?: string, patch?: { range?: CrRange; sort?: Sort }) => crHref(query, { range: picked, sort, operation, ...patch });
  // Previous and Next walk the rows as the table draws them, in place of the address; an operation the table
  // does not list has neither.
  const at = open ? rows.findIndex((r) => r.operation === open) : -1;
  const step = (i: number) => (at >= 0 && rows[i] ? () => replaceHash(to(rows[i].operation)) : undefined);

  // No operation used the cache in the range. Before the page says "yet" it looks over all time: a cache used
  // before the range is a narrowed list, not a project's first run. All time itself has nowhere wider to look.
  const none = all !== undefined && all.length === 0;
  const allTime = useMemo(() => crRange(ALL_TIME, new Date()), [range]);
  const looking = none && value !== 'all';
  const ever = useApi<CacheStats>(looking ? STATS : null, allTime);
  const used = looking && ever.data !== undefined && crRows(ever.data).length > 0;
  // A look that failed says nothing of the past, so the page says neither "in this range" nor "yet": the error
  // stands in the list's place, and its "Try again" asks the look again.
  const lookFailed = looking ? ever.error : undefined;

  // The custom range is one more row of the chip, with its dates.
  const options = value === 'dates' ? [...CR_RANGES, { value: 'dates', label: rangeLabel(picked), since, until }] : CR_RANGES;
  const rangeChip = (
    <RangeChip value={value} options={options}
      onCustom={(from, till) => navigate(to(open, { range: { value: 'dates', since: from, until: till } }))}
      onChange={(v) => v !== 'dates' && navigate(to(open, { range: { value: CR_RANGES.find((r) => r.value === v)?.value ?? '7d' } }))} />
  );
  const toolbar = (
    <Toolbar label="Response cache" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}
      summary={`Response cache · ${rangeLabel(picked)}`} onSummary={() => navigate(to())}>
      {rangeChip}
      <CacheScope value="responses" />
      <SearchField {...tools.search} placeholder="Search operations" help />
      <FilterBuilder {...tools.builder} />
    </Toolbar>
  );

  // The figures are the whole range's, whatever the filter. ListBody draws its children only when it has rows
  // to show: then the tiles go in it, above the table, and scroll away with the rows; while the list loads or
  // when nothing matches the filter they stand above it. A range with no operation has none, as five tiles of
  // nothing say nothing, and neither has a failed request. Beside an open peek they are hidden.
  const totals = stats.data && crTotals(stats.data);
  const tiles = !stats.error && !none && (
    <div className="cr-tiles pk-hide">
      {FIGURES.map((f) => <StatTile key={f.label} label={f.label} loading={!totals} value={totals ? f.of(totals) : NONE} />)}
    </div>
  );
  const listed = stats.data !== undefined && tools.count > 0;

  return (
    <div className="cr">
      {/* The header's "Send a call", as on Calls: not beside an empty state, which has a filled button of its own. */}
      <SectionHeader tab="cache" actions={all?.length ? <SendCall header /> : undefined} />
      <PeekLayout toolbar={toolbar} peek={open && !missing ? (
        <OperationPeek operation={open} range={range} row={stats.data && crRow(stats.data, open)} loaded={stats.data !== undefined}
          position={at >= 0 ? `${count(at + 1)} of ${count(rows.length)}` : undefined} onPrev={step(at - 1)} onNext={step(at + 1)}
          onClose={() => navigate(to())} onPurged={stats.reload} actions={rangeChip} />
      ) : undefined}>
        {missing ? (
          <EmptyState className="cr-state" icon="info" title="Response cache stats are not on this server yet"
            action={<Button variant="primary" href={href('calls')}>Back to Calls</Button>}>
            This server does not report what the response cache saved yet.
          </EmptyState>
        ) : (
          <>
            {!listed && tiles}
            <ListBody label="Operations" density={density} loading={(!stats.data && !stats.error) || (looking && ever.loading)}
              error={stats.error ?? lookFailed} onRetry={stats.error === undefined && lookFailed !== undefined ? ever.reload : stats.reload}
              {...tools.body} footer={footOf(rangeFoot(picked), at >= 0)} empty={emptyOf(picked, used, (wider) => to(undefined, { range: { value: wider } }))}>
              {tiles}
              <DataTable label="Operations" rows={rows} columns={cols.columns} rowKey={keyOf} stickyHeader density={density}
                sort={sort} onSort={(next) => navigate(to(open, { sort: next }))} serverSort
                onRowClick={(r) => navigate(to(r.operation))} rowHref={(r) => to(r.operation)} activeKey={open} />
            </ListBody>
          </>
        )}
      </PeekLayout>
    </div>
  );
}
