// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The tenants list: every tenant seen in the ledger in the last 30 days, and every tenant with a
// live key or a stored pick, with its spend split by who paid, its quota, its keys and its picks. An admin
// ticks tenants and sets one quota on all of them from the bar; a tenant takes no other action, having no
// object behind it. A filter in the address narrows the list by tenant.
import { type ReactNode, useMemo, useState } from 'react';
import type { ApiObject, SpendReport } from '../../api/types';
import { count, money } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import type { Facet } from '../../ui/filter';
import { FilterBar } from '../../ui/FilterBar';
import { Card, EmptyState, ErrorState, Pill, Status } from '../../ui/kit';
import { matchesText, useListFilter } from '../../ui/listFilter';
import { type Quota, QuotaCell, useQuotas } from '../keys/quota';
import { quotaAction, removeQuotaAction } from '../keys/QuotaDrawer';
import { isNotBuilt, type Pick, refusal, since30, summarize, type TenantKeyItem, type TenantRow, useAll, useStale } from './tenants';

const usd = (n?: number) => (n === undefined ? '-' : money(n));

function keysText(r: TenantRow, known: boolean): ReactNode {
  if (!known) return '-';
  if (!r.failingKeys) return <span className={r.keys ? undefined : 'muted'}>{count(r.keys)}</span>;
  return <>{count(r.keys)} · <Status tone="warn">{count(r.failingKeys)} failing</Status></>;
}

function picksText(r: TenantRow, known: boolean): ReactNode {
  if (!known) return '-';
  if (!r.stalePicks) return <span className={r.picks ? undefined : 'muted'}>{count(r.picks)}</span>;
  return <>{count(r.picks)} · <Pill tone="amber">{count(r.stalePicks)} stale</Pill></>;
}

// A value not known (undefined) sorts under every known one.
const num = (n?: number) => n ?? -1;
const tenantOf = (r: TenantRow) => r.tenant;

// columns are the list's columns. keysKnown and picksKnown say whether those reads answered; quotas is each
// tenant's quota, undefined while the quotas load or when they could not be read.
function columns(o: { keysKnown: boolean; picksKnown: boolean; quotas?: Map<string, Quota> }): Column<TenantRow>[] {
  return [
    {
      key: 'tenant', header: 'Tenant', sort: (a, b) => (a.tenant < b.tenant ? -1 : a.tenant > b.tenant ? 1 : 0),
      cell: (r) => (
        <span className="tn-tname">
          <a className="ent mono tn-name" href={href('tenants', r.tenant)}>{r.tenant}</a>
          {r.privacy && <Pill tone="neutral" title="An override for this tenant sets a privacy requirement">privacy</Pill>}
        </span>
      ),
    },
    { key: 'cost', header: 'Spend, 30 days', align: 'right', phoneAside: true, cell: (r) => usd(r.costUSD), sort: (a, b) => num(a.costUSD) - num(b.costUSD) },
    { key: 'operator', header: 'Operator', align: 'right', hidePhone: true, cell: (r) => usd(r.operatorUSD), sort: (a, b) => num(a.operatorUSD) - num(b.operatorUSD) },
    { key: 'paid', header: 'Tenant keys', align: 'right', hidePhone: true, cell: (r) => usd(r.tenantUSD), sort: (a, b) => num(a.tenantUSD) - num(b.tenantUSD) },
    {
      key: 'quota', header: 'Quota',
      cell: (r) => (o.quotas ? <QuotaCell q={o.quotas.get(r.tenant)} /> : '-'),
      sort: (a, b) => (o.quotas?.get(a.tenant)?.share ?? -1) - (o.quotas?.get(b.tenant)?.share ?? -1),
    },
    { key: 'keys', header: 'Keys', cell: (r) => keysText(r, o.keysKnown), sort: (a, b) => a.keys - b.keys },
    { key: 'picks', header: 'Picks', cell: (r) => picksText(r, o.picksKnown), sort: (a, b) => a.picks - b.picks },
  ];
}

// A tenant has no state to filter by: the filter is text, matched against the tenant.
const FACETS: Facet[] = [];

export function Tenants() {
  // Computed once, so the queries stay the same and do not read again on each render.
  const [since] = useState(() => since30());
  const spend = useApi<SpendReport>('/admin/v1/spend', { by: 'tenant', since, limit: 1000 });
  const paid = useApi<SpendReport>('/admin/v1/spend', { by: 'tenant', since, limit: 1000, payer: 'tenant' });
  const keys = useAll<TenantKeyItem>('/admin/v1/tenant-keys', 'keys');
  const picks = useAll<Pick>('/admin/v1/picks', 'picks');
  const overrides = useApi<ApiObject[]>('/admin/v1/objects/override');
  const stale = useStale(picks.items);
  const admin = can(useSession(), 'admin');
  const quotas = useQuotas();

  const keysStub = isNotBuilt(keys.error);
  const picksStub = isNotBuilt(picks.error);
  const failed = [
    !keysStub && keys.error && { error: keys.error, retry: keys.reload },
    !picksStub && picks.error && { error: picks.error, retry: picks.reload },
    overrides.error && { error: overrides.error, retry: overrides.reload },
  ].filter((f): f is { error: unknown; retry: () => void } => !!f);

  const notes: string[] = [];
  if (spend.error) notes.push(`Spend by tenant could not be read: ${refusal(spend.error)}`);
  else if (paid.error) notes.push(`The payer split could not be read: ${refusal(paid.error)}`);
  if (keysStub) notes.push('Tenant keys are not built yet.');
  if (picksStub) notes.push('Stored picks are not built yet.');
  if (keys.more) notes.push('Showing the first 10,000 keys.');
  if (picks.more) notes.push('Showing the first 10,000 picks.');
  if (quotas.error) notes.push(`Quotas could not be read: ${refusal(quotas.error)}`);

  const loading = spend.loading || paid.loading || keys.loading || picks.loading || overrides.loading;
  const ready = !failed.length && !loading;
  // The rows once every read answered; none while one reads or when one failed. The quotas are not waited
  // for: their column shows no value until they come, and a tenant with only a quota joins then.
  const rows = useMemo(() => (ready ? summarize({
    spend: spend.error ? undefined : (spend.data?.rows ?? []),
    tenantPaid: paid.error ? undefined : (paid.data?.rows ?? []),
    keys: keys.items,
    picks: picks.items,
    overrides: overrides.data ?? [],
    stale,
    quotaTenants: quotas.data?.flatMap((q) => (q.tenant !== undefined ? [q.tenant] : [])),
  }) : []), [ready, spend.error, spend.data, paid.error, paid.data, keys.items, picks.items, overrides.data, stale, quotas.data]);
  const byTenant = useMemo(
    () => (quotas.data ? new Map(quotas.data.flatMap((q) => (q.tenant !== undefined ? [[q.tenant, q] as const] : []))) : undefined),
    [quotas.data],
  );
  const cols = useMemo(() => columns({ keysKnown: !keys.error, picksKnown: !picks.error, quotas: byTenant }), [keys.error, picks.error, byTenant]);
  const filter = useListFilter('tenants', FACETS);
  const shown = useMemo(() => rows.filter((r) => matchesText(filter.q, r.tenant)), [rows, filter.q]);
  const ids = useMemo(() => shown.map(tenantOf), [shown]);
  const sel = useSelection(filter.scope, ids);
  const picked = shown.filter((r) => sel.selected.has(r.tenant));
  // Set quota and Remove quota are a tenant's only actions, and only an admin writes budgets.
  const bulk = useBulk({
    noun: 'tenants',
    actions: admin ? [
      quotaAction<TenantRow>({ field: 'tenant', nameOf: tenantOf, quotas: quotas.data ?? [] }),
      removeQuotaAction<TenantRow>({ field: 'tenant', nameOf: tenantOf, quotas: quotas.data ?? [] }),
    ] : [],
    picked, onClear: sel.clear, reload: quotas.reload,
  });

  let body: ReactNode = null;
  if (failed.length) {
    body = <ErrorState error={failed[0].error} onRetry={() => failed.forEach((f) => f.retry())} />;
  } else if (ready) {
    body = rows.length ? (
      <>
        <div className="tn-filter">
          <FilterBar facets={FACETS} value={filter.filters} free={filter.q} placeholder="Filter tenants" onChange={filter.onChange} />
        </div>
        <Card className="tn-list">
          {bulk.bar}
          <DataTable
            label="Tenants" rows={shown} columns={cols} rowKey={tenantOf}
            selected={admin ? sel.selected : undefined} onSelect={admin ? sel.onSelect : undefined}
            // The tenant is a link; the rest of the row opens it too.
            onRowClick={(r) => navigate(href('tenants', r.tenant))}
            empty={<EmptyState title="No tenants match." action={<a className="link" href={filter.clear}>Clear the filter</a>} />}
          />
        </Card>
      </>
    ) : (
      <EmptyState title="No tenants in the last 30 days.">A call names its tenant in the X-Bobr-Tenant header.</EmptyState>
    );
  }

  return (
    <>
      <SectionHeader tab="tenants" counts={{ tenants: ready ? rows.length : undefined }} />
      <div className="scroll">
        <div className="content">
          {bulk.banner}
          {notes.map((n) => <p key={n} className="tn-note">{n}</p>)}
          {body}
        </div>
      </div>
      {bulk.drawer}
    </>
  );
}
