// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The response cache screen: for the last 24 hours, 7 days or 30 days, what the cache saved over the
// whole project and by operation, from GET /admin/v1/cache/stats. A row opens the operation's drawer.
// It shows operations, counts, reasons and money, never a request's or an answer's text.
import { type ReactNode, useMemo } from 'react';
import { count, money, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { Card, CardHeader, EmptyState, ErrorState, Segmented } from '../../ui/kit';
import { type CrRow, type CrWindowName, crBytes, crHours, crRow, crRows, crTotals, crWindow, notBuilt, reasonWords, WINDOWS, windowOf } from './data';
import { Drawer } from './Drawer';
import type { CacheStats } from './types';

// The two parts of Calls > Cache: this screen and the prompt cache's, which shows the same row
// under its header.
export const CACHE_TABS = [
  { value: 'responses', label: 'Responses', href: '#/cache' },
  { value: 'prompt', label: 'Prompt cache', href: '#/prompt-cache' },
];

// link is the screen's address: the window, and the operation whose drawer is open.
function link(win: CrWindowName, operation?: string): string {
  return (operation ? href('cache', operation) : '#/cache') + `?window=${win}`;
}

const rate = (r: number | null) => (r === null ? '-' : percent(r));

export function Responses({ open, query }: { open?: string; query: URLSearchParams }) {
  const win = windowOf(query.get('window'));
  // On this screen the Responses tab keeps the window.
  const tabs = CACHE_TABS.map((t) => (t.value === 'responses' ? { ...t, href: link(win) } : t));
  // The window ends when it was chosen, so the request stays the same until another is chosen.
  const range = useMemo(() => crWindow(win, new Date()), [win]);
  const stats = useApi<CacheStats>('/admin/v1/cache/stats', range);
  const missing = notBuilt(stats.error);

  let body: ReactNode = null;
  if (missing) {
    body = (
      <EmptyState title="The response cache's stats are not on this server yet.">
        This bobr does not report what the response cache saved. The numbers show here once it does.
      </EmptyState>
    );
  } else if (stats.error) {
    body = <ErrorState error={stats.error} onRetry={stats.reload} />;
  } else if (stats.data) {
    body = <View stats={stats.data} open={open} onOpen={(op) => navigate(link(win, op))} />;
  }

  return (
    <div className="cr">
      <SectionHeader
        tab="cache"
        actions={<Segmented<CrWindowName> label="Window" value={win} options={WINDOWS} onChange={(w) => navigate(link(w, open))} />}
      />
      <SubTabs label="Cache" value="responses" tabs={tabs} />
      <div className="scroll">
        <div className="content">{body}</div>
      </div>
      {open && !missing && (
        <Drawer
          key={open}
          operation={open}
          range={range}
          row={stats.data && crRow(stats.data, open)}
          loaded={stats.data !== undefined}
          onClose={() => navigate(link(win))}
          onPurged={stats.reload}
        />
      )}
    </div>
  );
}

function View({ stats, open, onOpen }: { stats: CacheStats; open?: string; onOpen(operation: string): void }) {
  const t = crTotals(stats);
  const rows = crRows(stats);
  return (
    <>
      <div className="cr-figs">
        <Figure label="Hit rate" value={rate(t.hitRate)} />
        <Figure label="Saved" value={money(t.savedUSD)} />
        <Figure label="Time saved" value={crHours(t.savedHours)} />
        <Figure label="Entries" value={count(t.entries)} />
        <Figure label="Size" value={crBytes(t.bytes)} />
      </div>
      <Card>
        <CardHeader title="By operation" />
        {rows.length ? <Table rows={rows} open={open} onOpen={onOpen} /> : (
          <EmptyState className="cr-empty" title="No call used the response cache in this window.">
            Open an operation under <a className="link" href={href('operations')}>Operations</a>, press Edit on its Settings card, and turn on Response cache under Cache.
          </EmptyState>
        )}
      </Card>
    </>
  );
}

function Figure({ label, value }: { label: string; value: string }) {
  return (
    <div className="cr-fig">
      <div className="lb">{label}</div>
      <div className="val">{value}</div>
    </div>
  );
}

// partShare is the row's partial calls as a part of its calls, "6.0%", or nothing when it has none.
const partShare = (r: CrRow) => (r.partials > 0 && r.calls > 0 ? percent(r.partials / r.calls) : '');

// summary is what a screen reader says for a row, since the column names are not read with its cells.
function summary(r: CrRow): string {
  const bypass = r.topReason ? `${count(r.bypasses)} bypasses, most for ${reasonWords(r.topReason)}` : `${count(r.bypasses)} bypasses`;
  return `${r.operation}: ${count(r.calls)} calls, ${count(r.hits)} hits, ${count(r.misses)} misses, ${bypass}, `
    + `${count(r.refreshes)} refreshes, ${count(r.partials)} partial${partShare(r) && ` (${partShare(r)})`}, hit rate ${rate(r.hitRate)}, saved ${money(r.savedUSD)}`;
}

function Table({ rows, open, onOpen }: { rows: CrRow[]; open?: string; onOpen(operation: string): void }) {
  return (
    <div className="cr-table">
      <div className="cr-tr cr-th" aria-hidden="true">
        <span>Operation</span>
        <span>Calls</span>
        <span>Hits</span>
        <span>Misses</span>
        <span>Bypasses</span>
        <span>Refreshes</span>
        <span>Partial</span>
        <span>Hit rate</span>
        <span>Saved</span>
      </div>
      <ul aria-label="Operations">
        {rows.map((r) => (
          <li key={r.operation}>
            <button
              type="button"
              className={r.operation === open ? 'cr-tr on' : 'cr-tr'}
              aria-label={summary(r)}
              aria-expanded={r.operation === open}
              onClick={() => onOpen(r.operation)}
            >
              <span className="cr-op mono" title={r.operation}>{r.operation}</span>
              <span data-k="Calls">{count(r.calls)}</span>
              <span data-k="Hits">{count(r.hits)}</span>
              <span data-k="Misses">{count(r.misses)}</span>
              <span className="cr-by" data-k="Bypasses">
                {count(r.bypasses)}
                {r.topReason && <small className="cr-note cr-why" title={r.topReason}>{reasonWords(r.topReason)}</small>}
              </span>
              <span data-k="Refreshes">{count(r.refreshes)}</span>
              <span data-k="Partial">
                {count(r.partials)}
                {partShare(r) && <small className="cr-note"> · {partShare(r)}</small>}
              </span>
              <span data-k="Hit rate">{rate(r.hitRate)}</span>
              <span className="cr-saved" data-k="Saved">{money(r.savedUSD)}</span>
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}
