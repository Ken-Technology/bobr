// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The tenants list: every tenant seen in the ledger in the last 30 days, and every tenant with a live key, a
// stored pick or a quota, with its spend split by who paid, its quota, its keys and its picks. It is built the way
// a list page is built: the section header, a Toolbar (the search, Add filter, then columns and row height), a
// ListBody for the loading, failed, empty and filtered states and the count, and the shared table with the
// tenant's state as a status mark first. The search and the filters live in the address (useListTools), so a link
// keeps them. An admin ticks tenants and sets or removes one quota on all of them, from the bar docked under the
// list; a tenant takes no other action, having no object behind it.
import { type ReactNode, useMemo, useState } from 'react';
import type { ApiObject, SpendReport } from '../../api/types';
import { count, money } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { SendCall } from '../calls/SendCall';
import { type Quota, QuotaCell, useQuotas } from '../keys/quota';
import { quotaAction, removeQuotaAction } from '../keys/QuotaDrawer';
import {
  isNotBuilt, type Pick, refusal, since30, SPEND_WORD, STATE_WORD, summarize, type TenantKeyItem, type TenantRow, type TenantState, tenantState, useAll, useStale,
} from './tenants';

// Listed is a row of the list: the tenant with its quota and the state its mark draws. quotas says whether the
// quotas were read: without them the Quota cell has no value, where a tenant without one says "No quota".
type Listed = TenantRow & { quota?: Quota; quotas: boolean; state: TenantState };

const usd = (n?: number) => (n === undefined ? undefined : money(n));
// A value not known (undefined) sorts under every known one.
const num = (n?: number) => n ?? -1;
const tenantOf = (r: TenantRow) => r.tenant;
const NOUN = ['tenant', 'tenants'] as const;

// counted is a count with what is wrong with some of it beside it in quiet words: "1 failing", "1 stale". The row's
// mark has the color, so these have none. The number comes first for a reader and a phone's line; on a wide screen
// the sheet puts it at the cell's right edge, so the numbers of a column line up.
function counted(n: number, flagged: number, word: string, title: string): ReactNode {
  if (!flagged) return count(n);
  return <span className="tn-cnt">{count(n)} <span className="tn-flag" title={title}>{count(flagged)} {word}</span></span>;
}

// columns are the list's columns. keysKnown and picksKnown say whether those reads answered.
function columns(o: { keysKnown: boolean; picksKnown: boolean }): Column<Listed>[] {
  return [
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    { key: 'state', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (r) => <StatusMark tone={r.state.tone} label={r.state.label} /> },
    // The name is text alone: the table makes it the row's link (rowHref) and cuts a long one with an ellipsis,
    // keeping the privacy chip after it whole.
    { key: 'tenant', header: 'Tenant', hideable: false, phone: 'title', cell: tenantOf, sort: (a, b) => (a.tenant < b.tenant ? -1 : a.tenant > b.tenant ? 1 : 0),
      after: (r) => r.privacy && <Chip size="sm" title="An override for this tenant sets a privacy requirement">privacy</Chip> },
    // The three numbers have one name each, here and on the tenant's page (tenants.ts, SPEND_WORD): what the
    // tenant spent, the part the operator's keys paid and the part its own keys paid. Keys is a count.
    { key: 'cost', header: SPEND_WORD.all, align: 'right', phone: 'end', sortFirst: 'desc', cell: (r) => usd(r.costUSD), sort: (a, b) => num(a.costUSD) - num(b.costUSD) },
    { key: 'operator', header: SPEND_WORD.operator, align: 'right', phone: 'hide', sortFirst: 'desc', cell: (r) => usd(r.operatorUSD), sort: (a, b) => num(a.operatorUSD) - num(b.operatorUSD) },
    { key: 'paid', header: SPEND_WORD.tenant, align: 'right', phone: 'hide', sortFirst: 'desc', cell: (r) => usd(r.tenantUSD), sort: (a, b) => num(a.tenantUSD) - num(b.tenantUSD) },
    // The quota's bar and words say what they are, so a phone's line takes no label.
    { key: 'quota', header: 'Quota', phone: 'line', phoneLabel: false, sortFirst: 'desc',
      cell: (r) => (r.quotas ? <QuotaCell q={r.quota} /> : undefined), sort: (a, b) => (a.quota?.share ?? -1) - (b.quota?.share ?? -1) },
    { key: 'keys', header: 'Keys', align: 'right', phone: 'line', sortFirst: 'desc', sort: (a, b) => a.keys - b.keys,
      cell: (r) => (o.keysKnown ? counted(r.keys, r.failingKeys, 'failing', 'Its last call on the key failed') : undefined) },
    { key: 'picks', header: 'Picks', align: 'right', phone: 'line', sortFirst: 'desc', sort: (a, b) => a.picks - b.picks,
      cell: (r) => (o.picksKnown ? counted(r.picks, r.stalePicks, 'stale', "The operation no longer allows the pick's model") : undefined) },
  ];
}

// FIELDS are what Add filter offers. A key is also the field's parameter in the address (#/tenants?status=failing),
// so none is "q". A tenant is any text a call names: one with a colon in it ("eu:north") is still found as text,
// since a word before a colon that is no field here is a plain word.
const STATES = Object.keys(STATE_WORD);
const FIELDS: ListField<Listed>[] = [
  { key: 'status', label: 'Status', values: STATES, words: STATE_WORD, first: 'failing', negatable: true, many: true, get: (r) => r.state.state },
  { key: 'quota', label: 'Quota', values: ['set', 'none'], words: { set: 'Set', none: 'No quota' }, get: (r) => (r.quotas ? (r.quota ? 'set' : 'none') : undefined) },
  { key: 'privacy', label: 'Privacy', values: ['required', 'none'], words: { required: 'Required', none: 'Not required' }, get: (r) => (r.privacy ? 'required' : 'none') },
  { key: 'spend', label: SPEND_WORD.all, number: true, format: (v) => money(Number(v)), get: (r) => r.costUSD },
  { key: 'keys', label: 'Keys', number: true, get: (r) => r.keys },
  { key: 'picks', label: 'Picks', number: true, get: (r) => r.picks },
];
const tenantText = (r: Listed) => r.tenant;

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
  const [density, setDensity] = useDensity('tenants');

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
  const rows = useMemo<Listed[] | undefined>(() => {
    if (!ready) return undefined;
    const byTenant = new Map(quotas.data?.flatMap((q) => (q.tenant !== undefined ? [[q.tenant, q] as const] : [])));
    return summarize({
      spend: spend.error ? undefined : (spend.data?.rows ?? []),
      tenantPaid: paid.error ? undefined : (paid.data?.rows ?? []),
      keys: keys.items,
      picks: picks.items,
      overrides: overrides.data ?? [],
      stale,
      quotaTenants: [...byTenant.keys()],
    }).map((r) => ({ ...r, quota: byTenant.get(r.tenant), quotas: !!quotas.data, state: tenantState(r, byTenant.get(r.tenant)) }));
  }, [ready, spend.error, spend.data, paid.error, paid.data, keys.items, picks.items, overrides.data, stale, quotas.data]);
  const tools = useListTools({ path: 'tenants', rows, fields: FIELDS, text: tenantText, noun: NOUN });
  const table = useMemo(() => columns({ keysKnown: !keys.error, picksKnown: !picks.error }), [keys.error, picks.error]);
  const cols = useColumns('tenants', table);
  // none: every read answered and no tenant is known. The empty state then stands in for the toolbar and the list.
  const none = !!rows && rows.length === 0;

  // The search and the filters are the selection's scope: a change of one starts the ticks from nothing.
  const sel = useSelection(tools.scope, tools.rows.map(tenantOf));
  const picked = tools.rows.filter((r) => sel.selected.has(r.tenant));
  // Set quota and Remove quota are a tenant's only actions, and only an admin writes budgets.
  const bulk = useBulk<Listed>({
    noun: 'tenants',
    actions: admin ? [
      quotaAction<Listed>({ field: 'tenant', nameOf: tenantOf, quotas: quotas.data ?? [] }),
      removeQuotaAction<Listed>({ field: 'tenant', nameOf: tenantOf, quotas: quotas.data ?? [] }),
    ] : [],
    picked, onClear: sel.clear, reload: quotas.reload, dock: 'foot',
  });

  return (
    <>
      <SectionHeader tab="tenants" />
      {notes.length > 0 && <div className="tn-notes">{notes.map((n) => <p key={n} className="tn-note">{n}</p>)}</div>}
      {!none && (
        <Toolbar label="Tenants" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
          <SearchField {...tools.search} placeholder="Search tenants" help />
          <FilterBuilder {...tools.builder} />
        </Toolbar>
      )}
      <ListBody label="Tenants" density={density} loading={loading && !failed.length} error={failed[0]?.error} onRetry={() => failed.forEach((f) => f.retry())}
        {...tools.body} filtered={!none && tools.filtered}
        empty={{
          icon: 'users', title: 'No tenants in the last 30 days',
          body: 'A call names its tenant in the X-Bobr-Tenant header.',
          action: <SendCall />,
        }}>
        <DataTable label="Tenants" rows={tools.rows} columns={cols.columns} rowKey={tenantOf} rowHref={(r) => href('tenants', r.tenant)} stickyHeader density={density}
          {...(admin ? { selected: sel.selected, onSelect: sel.onSelect } : {})} />
      </ListBody>
      {/* The bar of the ticked rows is docked under the list (the kit's dock "foot"). */}
      {admin && bulk.bar}
      {bulk.drawer}
      {bulk.banner}
    </>
  );
}
