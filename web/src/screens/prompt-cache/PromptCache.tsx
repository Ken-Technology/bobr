// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt cache list: how well each operation uses its vendors' own prompt caches over the last 7 or
// 30 days, a row per lane (a variant of an operation on a vendor) under its tier. It reads GET
// /admin/v1/cache/report, /plans and /alerts. Until a route's task is merged it answers "is not built yet":
// the page then says prediction is not on this server, or leaves out the chips that route feeds. It is built
// like the Traces list; every row is loaded at once, so the browser filters them (useListTools). The address is
// the state: the filter, the range (?range=30d; the ?window= of an older link still opens its range), the sort
// (?sort=-calls: the rows of each tier in that order) and the row whose operation is open beside the list
// (#/prompt-cache/<operation>/<variant>/<vendor>; without the last two, the operation's first row).
import { useMemo, useState } from 'react';
import { ago, count, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { useColumns, useDensity } from '../../ui/columns';
import { type Column, DataTable, type Sort } from '../../ui/DataTable';
import { EntityLink, entityHref } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { HoverCard } from '../../ui/HoverCard';
import { Button, EmptyState, ErrorState } from '../../ui/kit';
import { type ListEmpty, ListBody } from '../../ui/ListBody';
import { countText, type ListField, useListTools } from '../../ui/listTools';
import { PeekLayout } from '../../ui/Peek';
import { RangeChip } from '../../ui/RangeChip';
import { SearchField } from '../../ui/SearchField';
import { Toolbar } from '../../ui/Toolbar';
import { sortOf, sortParam } from '../cache/data';
import { CacheScope } from '../cache/Responses';
import { footOf } from '../calls/ListKeys';
import { SendCall } from '../calls/SendCall';
import { pcChips, pcDayLabel, pcGroups, pcNotBuilt, pcPts, pcRangeOf, pcWindow, TIERS } from './data';
import { OperationPeek } from './OperationPeek';
import type { CacheAlertList, CachePlanList, CachePlanRecord, CacheReport, CacheReportRow, CacheTier, PcWindow } from './types';

const RANGES: { value: PcWindow; label: string }[] = [
  { value: '7d', label: 'Last 7 days' },
  { value: '30d', label: 'Last 30 days' },
];

const TIER: Record<CacheTier, { label: string; hint: string }> = {
  hot: { label: 'Hot', hint: 'predicted to read 80% or more' },
  warm: { label: 'Warm', hint: 'from 50%' },
  cold: { label: 'Cold', hint: 'under 50%' },
  none: { label: 'None', hint: 'no prompt cache, or prompts too short' },
  unknown: { label: 'Unknown', hint: 'under 50 calls in 7 days' },
};
const TIER_WORDS: Record<string, string> = Object.fromEntries(TIERS.map((t) => [t, TIER[t].label]));

// PcLane names a row: one variant of an operation on one vendor.
export interface PcLane { variant: string; vendor: string }

// pcLink is the list in range w, with operation open beside it when it is set, and lane the row of it that was
// opened. query is the address's own: with it the link keeps the filter and the sort the address holds. 7 days
// is the page's own range and is written as nothing; the ?window= of an older link is written as ?range=.
export function pcLink(w: PcWindow, operation?: string, query?: URLSearchParams, lane?: PcLane): string {
  const q = new URLSearchParams(query);
  q.delete('window');
  if (w === '7d') q.delete('range');
  else q.set('range', w);
  const path = !operation ? '#/prompt-cache' : lane ? href('prompt-cache', operation, lane.variant, lane.vendor) : href('prompt-cache', operation);
  const text = q.toString();
  return text ? `${path}?${text}` : path;
}

const planKey = (operation: string, variant: string) => `${operation}\u0000${variant}`;

// Lane is a row of the table: one variant of an operation on one vendor, as the report gives it, with what
// the operation's other rows and the two other routes say of it.
interface Lane extends CacheReportRow {
  many: boolean; // the operation runs more than one variant, so each row names its own
  below?: string; // the latest day the operation closed below its prediction
  chips: string[]; // the levers of this variant's plan in force
}

const keyOf = (r: Lane) => JSON.stringify([r.operation, r.variant, r.vendor, r.vendor_model]);
const share = (v: number | null) => (v === null ? '' : percent(v));
const byText = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
// byShare orders by a share or an error; a row with none comes before every row with one.
const byShare = (key: 'predicted_read' | 'achieved_read' | 'error_30d') => (a: Lane, b: Lane) => (a[key] ?? -1) - (b[key] ?? -1);
// points is a share in percent points, as a person types it in a filter: predicted:>=80.
const points = (v: number | null) => (v === null ? null : Math.round(v * 1000) / 10);
const asShare = (v: string) => percent(Number(v) / 100);

// The shares of a period are plain numbers at the right. On a phone a row is the name, then the vendor, the
// calls, the two shares and the error; the plan is in the peek. A header sorts the rows of each tier: the tiers
// keep their order. The first press on a number's header puts the highest first.
const COLUMNS: Column<Lane>[] = [
  {
    // The table makes the name the link to the operation's peek (rowHref) and cuts it at 320px; the amber chip
    // follows it, outside the link, and keeps its width.
    key: 'operation', header: 'Operation', cell: (r) => r.operation, sort: (a, b) => byText(a.operation, b.operation),
    after: (r) => r.below && <Chip tone="warn" title={`Closed ${pcDayLabel(r.below)} more than 10 points below its prediction`}>Below prediction</Chip>,
  },
  {
    key: 'vendor', header: 'Vendor', phoneLabel: false, sort: (a, b) => byText(a.vendor, b.vendor),
    cell: (r) => (
      <span className="pc-who">
        {r.many && <Chip size="sm" mono title={`Variant ${r.variant}`}>{r.variant}</Chip>}
        <EntityLink kind="vendor" name={r.vendor} card={(
          <HoverCard title={r.vendor} icon="vendor"
            rows={[['Vendor model', <span className="mono">{r.vendor_model}</span>], ['Computed', r.computed_at ? ago(r.computed_at) : 'Not computed yet']]}
            links={[{ label: 'Open vendor', href: entityHref('vendor', r.vendor) }]} />
        )} />
      </span>
    ),
  },
  { key: 'calls', header: 'Calls', align: 'right', cell: (r) => count(r.calls), sort: (a, b) => a.calls - b.calls, sortFirst: 'desc' },
  { key: 'predicted', header: 'Predicted', align: 'right', keep: true, cell: (r) => share(r.predicted_read), sort: byShare('predicted_read'), sortFirst: 'desc' },
  { key: 'achieved', header: 'Achieved', align: 'right', cell: (r) => share(r.achieved_read), sort: byShare('achieved_read'), sortFirst: 'desc' },
  { key: 'error', header: '30 d error', align: 'right', cell: (r) => (r.error_30d === null ? '' : pcPts(r.error_30d)), sort: byShare('error_30d'), sortFirst: 'desc' },
  {
    key: 'plan', header: 'Plan', phoneLabel: false, phone: 'hide',
    cell: (r) => (r.chips.length ? <span className="pc-chips">{r.chips.map((c) => <Chip key={c} className="pc-chip">{c}</Chip>)}</span> : ''),
  },
];

// What a person can filter by. A key is the parameter in the address, so none is "q" or a name in KEEP.
const FIELDS: ListField<Lane>[] = [
  { key: 'tier', label: 'Tier', values: TIERS, words: TIER_WORDS, many: true, negatable: true, get: (r) => r.tier },
  { key: 'vendor', label: 'Vendor', many: true, negatable: true, get: (r) => r.vendor },
  { key: 'variant', label: 'Variant', negatable: true, get: (r) => r.variant },
  { key: 'calls', label: 'Calls', number: true, format: (v) => count(Number(v)), get: (r) => r.calls },
  { key: 'predicted', label: 'Predicted', number: true, format: asShare, get: (r) => points(r.predicted_read) },
  { key: 'achieved', label: 'Achieved', number: true, format: asShare, get: (r) => points(r.achieved_read) },
];
const TEXT = (r: Lane) => [r.operation, r.vendor, r.vendor_model];
// A row is a variant of an operation on a vendor, so the list counts rows, and says how many operations they are.
const ROWS = ['row', 'rows'] as const;
const NOUN = ['operation', 'operations'] as const;
// The range and the sort are no part of the filter: they stay through a change of it.
const KEEP = ['range', 'window', 'sort'];
const SORT_KEYS = COLUMNS.filter((c) => c.sort).map((c) => c.key);
// The list's own order, which the address leaves out: by name in each tier, then by variant and vendor.
const BY_NAME: Sort = { key: 'operation', dir: 'asc' };
const REPORT = '/admin/v1/cache/report';

const operationsOf = (rows: readonly Lane[]) => [...new Set(rows.map((r) => r.operation))];

// ordered is rows in the table's sort, inside each tier: the tiers keep their order, so each has one band. The
// rows come by tier, then by name, variant and vendor, and the sort keeps the order of rows that tie.
function ordered(rows: Lane[], sort: Sort): Lane[] {
  const cmp = COLUMNS.find((c) => c.key === sort.key)?.sort;
  if (!cmp) return rows;
  const sign = sort.dir === 'desc' ? -1 : 1;
  return [...rows].sort((a, b) => TIERS.indexOf(a.tier) - TIERS.indexOf(b.tier) || sign * cmp(a, b));
}

// emptyOf is what the list says with no call in its range. Calls in the 30 days past make 7 days a narrowed
// list, and the one way on is the wider range; with none there either the page says what fills it.
function emptyOf(narrowed: boolean, wider: string): ListEmpty {
  if (narrowed) {
    return {
      icon: 'layers', title: 'No calls in this range',
      body: 'No operation sent a call in the last 7 days.',
      action: <Button variant="primary" href={wider}>Show the last 30 days</Button>,
    };
  }
  return {
    icon: 'layers', title: 'No calls yet',
    body: "A vendor's prompt cache is predicted for each operation that sent calls.",
    action: <Button variant="primary" href={href('operations')}>Open Operations</Button>,
  };
}

// variant and vendor name the row that was opened, when the address holds them.
export function PromptCache({ open, variant, vendor, query }: { open?: string; variant?: string; vendor?: string; query: URLSearchParams }) {
  const win = pcRangeOf(query);
  // now is fixed while the page is shown, so the range's query stays the same between renders.
  const [now] = useState(() => new Date());
  const { since, until } = pcWindow(win, now);
  const report = useApi<CacheReport>(REPORT, { since, until });
  const plans = useApi<CachePlanList>('/admin/v1/cache/plans');
  const alerts = useApi<CacheAlertList>('/admin/v1/cache/alerts', { since });

  // The rows in the page's order: the tier, the operation, then its variants and vendors (pcGroups). Each
  // carries its operation's alert and its variant's plan, so a column reads everything off the row.
  const lanes = useMemo(() => {
    if (!report.data) return undefined;
    const active = new Map<string, CachePlanRecord>();
    for (const p of plans.data?.plans ?? []) if (p.active) active.set(planKey(p.operation, p.variant), p);
    // below is the latest day each operation closed below its prediction.
    const below = new Map<string, string>();
    for (const a of alerts.data?.alerts ?? []) {
      if (a.type !== 'cache.below_prediction') continue;
      const day = below.get(a.operation);
      if (!day || a.day > day) below.set(a.operation, a.day);
    }
    return pcGroups(report.data.rows).flatMap((g) => g.operations.flatMap((op) => op.rows.map((r): Lane => {
      const plan = active.get(planKey(r.operation, r.variant));
      return { ...r, many: op.many, below: below.get(r.operation), chips: plan ? pcChips(plan.plan) : [] };
    })));
  }, [report.data, plans.data, alerts.data]);

  // The filter's own address holds the open row, so a filter changed beside a peek keeps the peek.
  const lane = open && variant !== undefined && vendor !== undefined ? { variant, vendor } : undefined;
  const here = open ? pcLink('7d', open, undefined, lane).slice(2) : 'prompt-cache';
  const tools = useListTools({ path: here, rows: lanes, fields: FIELDS, text: TEXT, noun: ROWS, keep: KEEP });
  const sortText = query.get('sort');
  const sort = useMemo(() => sortOf(sortText, SORT_KEYS, BY_NAME), [sortText]);
  const rows = useMemo(() => ordered(tools.rows, sort), [tools.rows, sort]);
  const cols = useColumns('prompt-cache', COLUMNS);
  const [density, setDensity] = useDensity('prompt-cache');
  // link is the list's address with its range, its sort and its filter, and what is open beside it; a patch
  // changes the range or the sort. to opens a row, and stay keeps what is open now.
  const link = (operation?: string, at?: PcLane, patch?: { range?: PcWindow; sort?: Sort }) => {
    const q = new URLSearchParams(query);
    const order = sortParam(patch?.sort ?? sort, BY_NAME);
    if (order) q.set('sort', order);
    else q.delete('sort');
    return pcLink(patch?.range ?? win, operation, q, at);
  };
  const to = (r: Lane) => link(r.operation, { variant: r.variant, vendor: r.vendor });
  const stay = (patch: { range?: PcWindow; sort?: Sort }) => link(open, lane, patch);

  // A tier's band: its name, how many operations it holds among the rows shown, and its hint.
  const bandOf = useMemo(() => {
    const ops = new Map<CacheTier, Set<string>>();
    for (const r of tools.rows) ops.set(r.tier, (ops.get(r.tier) ?? new Set<string>()).add(r.operation));
    const out = new Map<CacheTier, string>();
    for (const [tier, set] of ops) out.set(tier, `${TIER[tier].label} · ${countText(set.size, set.size, NOUN)} · ${TIER[tier].hint}`);
    return out;
  }, [tools.rows]);
  // The row marked open is the one the address names by its variant and vendor: the row that was pressed. An
  // address that names only the operation (a link from before a row was named) marks its first row. Previous
  // and Next walk the rows as the table draws them, so the position counts what is on screen; an operation the
  // rows do not show has neither.
  const at = !open ? -1 : rows.findIndex((r) => r.operation === open && (!lane || (r.variant === lane.variant && r.vendor === lane.vendor)));
  const active = at >= 0 ? rows[at] : undefined;
  const step = (i: number) => (at >= 0 && rows[i] ? () => replaceHash(to(rows[i])) : undefined);
  // The footer counts the rows, as the position does, and then says how many operations they are and the range.
  const shownOps = useMemo(() => operationsOf(tools.rows).length, [tools.rows]);
  const allOps = useMemo(() => operationsOf(lanes ?? []).length, [lanes]);

  // No call in the last 7 days. Before the page says "yet" it looks over the 30 days it can show: calls there
  // make this a narrowed list, not a project's first run. A look that failed is offered as the wider range too.
  const none = lanes !== undefined && lanes.length === 0;
  const month = useMemo(() => pcWindow('30d', now), [now]);
  const wider = useApi<CacheReport>(none && win === '7d' ? REPORT : null, month);
  const narrowed = win === '7d' && (wider.error !== undefined || (wider.data?.rows.length ?? 0) > 0);

  const rangeChip = <RangeChip value={win} options={RANGES} onChange={(w) => navigate(stay({ range: w === '30d' ? '30d' : '7d' }))} />;
  const toolbar = (
    <Toolbar label="Prompt cache" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}
      summary={`Prompt cache · ${RANGES.find((r) => r.value === win)!.label}`} onSummary={() => navigate(link())}>
      {rangeChip}
      <CacheScope value="prompt" />
      <SearchField {...tools.search} placeholder="Search operations" help />
      <FilterBuilder {...tools.builder} />
    </Toolbar>
  );

  // A failure of plans or alerts shows above the list; one that is not built only leaves out its chips.
  const side = [plans, alerts].filter((r) => r.error && !pcNotBuilt(r.error));
  const opRows = report.data?.rows.filter((r) => r.operation === open);

  return (
    <div className="pc">
      {/* The header's "Send a call", as on Calls: not beside an empty state, which has a filled button of its own. */}
      <SectionHeader tab="cache" actions={lanes?.length ? <SendCall header /> : undefined} />
      <PeekLayout toolbar={toolbar} peek={open ? (
        <OperationPeek operation={open} rows={opRows} since={since} until={until} plans={plans}
          position={at >= 0 ? `${count(at + 1)} of ${count(rows.length)}` : undefined} onPrev={step(at - 1)} onNext={step(at + 1)}
          onClose={() => navigate(link())} actions={rangeChip} />
      ) : undefined}>
        {side.map((r, i) => <ErrorState key={i} className="pc-side" error={r.error} onRetry={r.reload} />)}
        {pcNotBuilt(report.error) ? (
          <EmptyState className="pc-empty" icon="info" title="Prompt cache prediction is not on this server yet"
            action={<Button variant="primary" href={href('calls')}>Back to Calls</Button>}>
            This server does not predict vendor prompt caches yet.
          </EmptyState>
        ) : (
          <ListBody label="Operations" density={density} loading={(!report.data && !report.error) || (none && wider.loading)} error={report.error} onRetry={report.reload}
            {...tools.body} footer={footOf(`${countText(shownOps, allOps, NOUN)} · In the ${RANGES.find((r) => r.value === win)!.label.toLowerCase()}`, at >= 0)}
            empty={emptyOf(narrowed, link(undefined, undefined, { range: '30d' }))}>
            <DataTable label="Operations" rows={rows} columns={cols.columns} rowKey={keyOf} stickyHeader density={density}
              groupBy={(r) => bandOf.get(r.tier) ?? ''}
              sort={sort} onSort={(next) => navigate(stay({ sort: next }))} serverSort
              onRowClick={(r) => navigate(to(r))} rowHref={(r) => to(r)} activeKey={active && keyOf(active)} />
          </ListBody>
        )}
      </PeekLayout>
    </div>
  );
}
