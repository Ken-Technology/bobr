// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The response cache list: for the last 24 hours, 7 days or 30 days, what the cache saved over the whole
// project and by operation, from GET /admin/v1/cache/stats. It is built like the Traces list: the toolbar,
// ListBody, DataTable, and the operation open beside the list in a peek. Every operation is loaded at once, so
// the browser filters them (useListTools) and the filter lives in the address.
// It shows operations, counts, reasons and money, never a request's or an answer's text.
import { useMemo, useState } from 'react';
import { count, money, NONE, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { useColumns, useDensity } from '../../ui/columns';
import { type Column, DataTable, type Sort } from '../../ui/DataTable';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { EmptyState, Segmented } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { PeekLayout } from '../../ui/Peek';
import { RangeChip } from '../../ui/RangeChip';
import { SearchField } from '../../ui/SearchField';
import { StatTile } from '../../ui/StatTile';
import { Toolbar } from '../../ui/Toolbar';
import {
  type CrRow, type CrTotals, type CrWindowName, crBytes, crHours, crRow, crRows, crTotals, crWindow, notBuilt, REASON_WORDS, reasonWords, windowOf,
} from './data';
import { OperationPeek } from './OperationPeek';
import type { CacheStats } from './types';

// The two lists of Calls > Cache: this one and the prompt cache's.
const SCOPES = [
  { value: 'responses', label: 'Responses', href: '#/cache' },
  { value: 'prompt', label: 'Prompt cache', href: '#/prompt-cache' },
];

// CacheScope is the switch between the two lists, in each one's toolbar: the header's tabs are the page's only
// row of tabs. The lists have different ranges and filters, so neither is carried over. Beside an open peek it
// is hidden, as the rest of the toolbar but its search is.
export function CacheScope({ value }: { value: 'responses' | 'prompt' }) {
  return (
    <Segmented<string> className="pk-hide" label="Scope" value={value} options={SCOPES}
      onChange={(v) => v !== value && navigate(SCOPES.find((s) => s.value === v)!.href)} />
  );
}

const RANGES: { value: CrWindowName; label: string }[] = [
  { value: '24h', label: 'Last 24 hours' },
  { value: '7d', label: 'Last 7 days' },
  { value: '30d', label: 'Last 30 days' },
];

// link is the list's address in range win, with operation open beside it. It keeps what else the address
// holds, which is the filter; with none it is the address the page has always had.
function link(query: URLSearchParams, win: CrWindowName, operation?: string): string {
  const q = new URLSearchParams(query);
  q.set('window', win);
  return `${operation ? href('cache', operation) : '#/cache'}?${q}`;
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
  {
    key: 'bypasses', header: 'Bypasses', align: 'right', width: '168px', phone: 'hide', sort: by('bypasses'), sortFirst: 'desc',
    // The top reason is a line under the count, wrapping in its column: its words run longer than the column.
    cell: (r) => <>{count(r.bypasses)}{r.topReason && <small className="cr-note cr-why" title={r.topReason}>{reasonWords(r.topReason)}</small>}</>,
  },
  { key: 'refreshes', header: 'Refreshes', align: 'right', phone: 'hide', cell: (r) => count(r.refreshes), sort: by('refreshes'), sortFirst: 'desc' },
  {
    key: 'partials', header: 'Partial', align: 'right', phone: 'hide', sort: by('partials'), sortFirst: 'desc',
    cell: (r) => <>{count(r.partials)}{partShare(r) && <small className="cr-note"> · {partShare(r)}</small>}</>,
  },
  // Placed by name: unplaced, a column past the table's sixth is left off a phone.
  { key: 'rate', header: 'Hit rate', align: 'right', phone: 'line', cell: (r) => rate(r.hitRate), sort: (a, b) => (a.hitRate ?? -1) - (b.hitRate ?? -1), sortFirst: 'desc' },
  { key: 'saved', header: 'Saved', align: 'right', keep: true, phone: 'end', cell: (r) => money(r.savedUSD), sort: by('savedUSD'), sortFirst: 'desc' },
];

// What a person can filter by. A key is the parameter in the address, so none is "q" or "window". The rates
// are in percent points, as a person types them: rate:>=50.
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
const KEEP = ['window'];

const BY_SAVED: Sort = { key: 'saved', dir: 'desc' };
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

export function Responses({ open, query }: { open?: string; query: URLSearchParams }) {
  const win = windowOf(query.get('window'));
  // The range ends when it was chosen, so the request stays the same until another is chosen.
  const range = useMemo(() => crWindow(win, new Date()), [win]);
  const stats = useApi<CacheStats>('/admin/v1/cache/stats', range);
  const missing = notBuilt(stats.error);
  const all = useMemo(() => (stats.data ? crRows(stats.data) : undefined), [stats.data]);
  // The filter's own address holds the open operation, so a filter changed beside a peek keeps the peek.
  const tools = useListTools({ path: open ? href('cache', open).slice(2) : 'cache', rows: all, fields: FIELDS, text: TEXT, noun: NOUN, keep: KEEP });
  const [sort, setSort] = useState<Sort>(BY_SAVED);
  const rows = useMemo(() => ordered(tools.rows, sort), [tools.rows, sort]);
  const cols = useColumns('cache', COLUMNS);
  const [density, setDensity] = useDensity('cache');
  const to = (operation?: string) => link(query, win, operation);
  // Previous and Next walk the rows as the table draws them, in place of the address; an operation the table
  // does not list has neither.
  const at = open ? rows.findIndex((r) => r.operation === open) : -1;
  const step = (i: number) => (at >= 0 && rows[i] ? () => replaceHash(to(rows[i].operation)) : undefined);

  const rangeChip = <RangeChip value={win} options={RANGES} onChange={(w) => navigate(link(query, windowOf(w), open))} />;
  const toolbar = (
    <Toolbar label="Response cache" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}
      summary={`Response cache · ${RANGES.find((r) => r.value === win)!.label}`} onSummary={() => navigate(to())}>
      {rangeChip}
      <CacheScope value="responses" />
      <SearchField {...tools.search} placeholder="Search operations" help />
      <FilterBuilder {...tools.builder} />
    </Toolbar>
  );

  // The figures are the whole range's, whatever the filter. ListBody draws its children only when it has rows
  // to show: then the tiles go in it, above the table, and scroll away with the rows; in every other state
  // (loading, empty, nothing matches) they stand above it. A failed request has none. Beside an open peek they
  // are hidden.
  const totals = stats.data && crTotals(stats.data);
  const tiles = !stats.error && (
    <div className="cr-tiles pk-hide">
      {FIGURES.map((f) => <StatTile key={f.label} label={f.label} loading={!totals} value={totals ? f.of(totals) : NONE} />)}
    </div>
  );
  const listed = stats.data !== undefined && tools.count > 0;

  return (
    <div className="cr">
      <SectionHeader tab="cache" />
      <PeekLayout toolbar={toolbar} peek={open && !missing ? (
        <OperationPeek operation={open} range={range} row={stats.data && crRow(stats.data, open)} loaded={stats.data !== undefined}
          position={at >= 0 ? `${count(at + 1)} of ${count(rows.length)}` : undefined} onPrev={step(at - 1)} onNext={step(at + 1)}
          onClose={() => navigate(to())} onPurged={stats.reload} actions={rangeChip} />
      ) : undefined}>
        {missing ? (
          <EmptyState className="cr-state" icon="info" title="The response cache's stats are not on this server yet.">
            This bobr does not report what the response cache saved. The numbers show here once it does.
          </EmptyState>
        ) : (
          <>
            {!listed && tiles}
            <ListBody label="Operations" density={density} loading={!stats.data && !stats.error} error={stats.error} onRetry={stats.reload}
              {...tools.body}
              empty={{
                icon: 'stack', title: 'No cached calls in this range',
                body: 'Open an operation, press Edit on its Settings card, and turn on Response cache under Cache.',
                action: <a className="btn out" href={href('operations')}>Open Operations</a>,
              }}>
              {tiles}
              <DataTable label="Operations" rows={rows} columns={cols.columns} rowKey={keyOf} stickyHeader density={density}
                sort={sort} onSort={setSort} serverSort
                onRowClick={(r) => navigate(to(r.operation))} rowHref={(r) => to(r.operation)} activeKey={open} />
            </ListBody>
          </>
        )}
      </PeekLayout>
    </div>
  );
}
