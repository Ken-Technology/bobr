// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt cache list: how well each operation uses its vendors' own prompt caches over the last 7 or
// 30 days, a row per lane (a variant of an operation on a vendor) under its tier. It reads GET
// /admin/v1/cache/report, /plans and /alerts. Until a route's task is merged it answers "is not built yet":
// the page then says prediction is not on this server, or leaves out the chips that route feeds. It is built
// like the Traces list; every row is loaded at once, so the browser filters them (useListTools) and the filter
// lives in the address. A row opens its operation beside the list.
import { useMemo, useState } from 'react';
import { ago, count, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { useColumns, useDensity } from '../../ui/columns';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink, entityHref } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { HoverCard } from '../../ui/HoverCard';
import { EmptyState, ErrorState } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { countText, type ListField, useListTools } from '../../ui/listTools';
import { PeekLayout } from '../../ui/Peek';
import { RangeChip } from '../../ui/RangeChip';
import { SearchField } from '../../ui/SearchField';
import { Toolbar } from '../../ui/Toolbar';
import { CacheScope } from '../cache/Responses';
import { pcChips, pcDayLabel, pcGroups, pcNotBuilt, pcPts, pcWindow, TIERS } from './data';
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

// pcLink is the list in range w, with operation open beside it when it is set. query is the address's own:
// with it the link keeps the filter the address holds.
export function pcLink(w: PcWindow, operation?: string, query?: URLSearchParams): string {
  const q = new URLSearchParams(query);
  q.set('window', w);
  return `${operation ? href('prompt-cache', operation) : '#/prompt-cache'}?${q}`;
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
// points is a share in percent points, as a person types it in a filter: predicted:>=80.
const points = (v: number | null) => (v === null ? null : Math.round(v * 1000) / 10);
const asShare = (v: string) => percent(Number(v) / 100);

// The shares of a period are plain numbers at the right. On a phone a row is the name, then the vendor, the
// calls, the two shares and the error; the plan is in the peek.
const COLUMNS: Column<Lane>[] = [
  {
    key: 'operation', header: 'Operation',
    // The table makes the cell the link to the operation's peek (rowHref). It cuts a string by itself; this
    // cell is not one, so the name is cut here and the chip keeps its width.
    cell: (r) => (
      <span className="pc-name">
        <span className="pc-nm" title={r.operation}>{r.operation}</span>
        {r.below && <Chip tone="warn" className="pc-below" title={`Closed ${pcDayLabel(r.below)} more than 10 points below its prediction`}>Below prediction</Chip>}
      </span>
    ),
  },
  {
    key: 'vendor', header: 'Vendor', phoneLabel: false,
    cell: (r) => (
      <span className="pc-who">
        {r.many && <Chip size="sm" mono title={`Variant ${r.variant}`}>{r.variant}</Chip>}
        <EntityLink kind="vendor" name={r.vendor} variant="tag" card={(
          <HoverCard title={r.vendor} icon="vendor"
            rows={[['Vendor model', <span className="mono">{r.vendor_model}</span>], ['Computed', r.computed_at ? ago(r.computed_at) : 'Not computed yet']]}
            links={[{ label: 'Open vendor', href: entityHref('vendor', r.vendor) }]} />
        )} />
      </span>
    ),
  },
  { key: 'calls', header: 'Calls', align: 'right', cell: (r) => count(r.calls) },
  { key: 'predicted', header: 'Predicted', align: 'right', keep: true, cell: (r) => share(r.predicted_read) },
  { key: 'achieved', header: 'Achieved', align: 'right', cell: (r) => share(r.achieved_read) },
  { key: 'error', header: '30 d error', align: 'right', cell: (r) => (r.error_30d === null ? '' : pcPts(r.error_30d)) },
  {
    key: 'plan', header: 'Plan', phoneLabel: false, phone: 'hide',
    cell: (r) => (r.chips.length ? <span className="pc-chips">{r.chips.map((c) => <Chip key={c} className="pc-chip">{c}</Chip>)}</span> : ''),
  },
];

// What a person can filter by. A key is the parameter in the address, so none is "q" or "window".
const FIELDS: ListField<Lane>[] = [
  { key: 'tier', label: 'Tier', values: TIERS, words: TIER_WORDS, many: true, negatable: true, get: (r) => r.tier },
  { key: 'vendor', label: 'Vendor', many: true, negatable: true, get: (r) => r.vendor },
  { key: 'variant', label: 'Variant', negatable: true, get: (r) => r.variant },
  { key: 'calls', label: 'Calls', number: true, format: (v) => count(Number(v)), get: (r) => r.calls },
  { key: 'predicted', label: 'Predicted', number: true, format: asShare, get: (r) => points(r.predicted_read) },
  { key: 'achieved', label: 'Achieved', number: true, format: asShare, get: (r) => points(r.achieved_read) },
];
const TEXT = (r: Lane) => [r.operation, r.vendor, r.vendor_model];
const NOUN = ['operation', 'operations'] as const;
const KEEP = ['window'];

const operationsOf = (rows: readonly Lane[]) => [...new Set(rows.map((r) => r.operation))];

export function PromptCache({ open, query }: { open?: string; query: URLSearchParams }) {
  const win: PcWindow = query.get('window') === '30d' ? '30d' : '7d';
  // now is fixed while the page is shown, so the range's query stays the same between renders.
  const [now] = useState(() => new Date());
  const { since, until } = pcWindow(win, now);
  const report = useApi<CacheReport>('/admin/v1/cache/report', { since, until });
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

  // The filter's own address holds the open operation, so a filter changed beside a peek keeps the peek.
  const tools = useListTools({ path: open ? href('prompt-cache', open).slice(2) : 'prompt-cache', rows: lanes, fields: FIELDS, text: TEXT, noun: NOUN, keep: KEEP });
  const cols = useColumns('prompt-cache', COLUMNS);
  const [density, setDensity] = useDensity('prompt-cache');
  const to = (operation?: string) => pcLink(win, operation, query);

  // A tier's band: its name, how many operations it holds among the rows shown, and its hint.
  const bandOf = useMemo(() => {
    const ops = new Map<CacheTier, Set<string>>();
    for (const r of tools.rows) ops.set(r.tier, (ops.get(r.tier) ?? new Set<string>()).add(r.operation));
    const out = new Map<CacheTier, string>();
    for (const [tier, set] of ops) out.set(tier, `${TIER[tier].label} · ${countText(set.size, set.size, NOUN)} · ${TIER[tier].hint}`);
    return out;
  }, [tools.rows]);
  // Previous and Next walk the operations of the rows shown, each once, at its first row; that row is the one
  // marked open. An operation the rows do not show has neither.
  const order = useMemo(() => operationsOf(tools.rows), [tools.rows]);
  const total = useMemo(() => operationsOf(lanes ?? []).length, [lanes]);
  const at = open ? order.indexOf(open) : -1;
  const step = (i: number) => (at >= 0 && order[i] ? () => replaceHash(to(order[i])) : undefined);
  const first = open ? tools.rows.find((r) => r.operation === open) : undefined;

  const rangeChip = <RangeChip value={win} options={RANGES} onChange={(w) => navigate(pcLink(w === '30d' ? '30d' : '7d', open, query))} />;
  const toolbar = (
    <Toolbar label="Prompt cache" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}
      summary={`Prompt cache · ${RANGES.find((r) => r.value === win)!.label}`} onSummary={() => navigate(to())}>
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
      <SectionHeader tab="cache" />
      <PeekLayout toolbar={toolbar} peek={open ? (
        <OperationPeek operation={open} rows={opRows} since={since} until={until} plans={plans}
          position={at >= 0 ? `${count(at + 1)} of ${count(order.length)}` : undefined} onPrev={step(at - 1)} onNext={step(at + 1)}
          onClose={() => navigate(to())} actions={rangeChip} />
      ) : undefined}>
        {side.map((r, i) => <ErrorState key={i} className="pc-side" error={r.error} onRetry={r.reload} />)}
        {pcNotBuilt(report.error) ? (
          <EmptyState className="pc-empty" icon="info" title="Prediction is not on this server yet">
            This server does not predict vendor prompt caches yet. The page fills in once it does.
          </EmptyState>
        ) : (
          <ListBody label="Operations" density={density} loading={!report.data && !report.error} error={report.error} onRetry={report.reload}
            {...tools.body} count={order.length} total={total}
            empty={{
              icon: 'layers', title: 'No calls in this range',
              body: "A vendor's prompt cache is predicted for each operation that sent calls. None did in this range.",
              action: <a className="btn out" href={href('operations')}>Open Operations</a>,
            }}>
            <DataTable label="Operations" rows={tools.rows} columns={cols.columns} rowKey={keyOf} stickyHeader density={density}
              groupBy={(r) => bandOf.get(r.tier) ?? ''}
              onRowClick={(r) => navigate(to(r.operation))} rowHref={(r) => to(r.operation)} activeKey={first && keyOf(first)} />
          </ListBody>
        )}
      </PeekLayout>
    </div>
  );
}
