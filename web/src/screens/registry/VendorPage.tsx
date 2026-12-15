// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A vendor's page, #/vendors/<name>: how bobr connects to it, its limits and load across the models that route
// to it, the models it lists, how its prices are set, and its history. Limits are set on each model's route;
// this page only shows them. A key's value is never shown, only the secret it comes from.
import { Fragment, type ReactNode, useState } from 'react';
import { ApiError } from '../../api/client';
import type { ApiObject, ModelSpec, RouteVendor, VendorSpec } from '../../api/types';
import { ago, count, dateShort, money } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { type Column, DataTable } from '../../ui/DataTable';
import { callsHref } from '../../ui/EntityLink';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill, Segmented } from '../../ui/kit';
import { WhereUsed } from '../../ui/WhereUsed';
import { type CapacityMember, isNotBuilt } from '../capacity/capacity';
import { identityHref, notBuilt } from '../catalog/catalog';
import type { Listing, ListingList } from '../catalog/types';
import { Changes } from './Changes';
import { HoldList, LoadMeter, tierName, useCapacity } from './Load';
import { byName, editRole, type Registry, specOf, syncRoute } from './registry';
import { limitsText } from './RouteTiers';
import { type EditTarget, SpecEditor } from './SpecEditor';
import { UnreadUseProp, useUsage } from './usage';
import { VendorMappingPanel } from './VendorMapping';
import { headersText, PrivacyBadges, VendorPrivacyForm, whereOf } from './Vendors';

const WEEK = 7 * 86_400_000;

export type ListingState = 'new' | 'gone' | 'listed';

// listingState is a listed model's state: gone once the vendor stopped listing it, new for 7 days after bobr
// first saw it, else listed.
export function listingState(l: Pick<Listing, 'first_seen' | 'gone_since'>, now: Date): ListingState {
  if (l.gone_since) return 'gone';
  return now.getTime() - Date.parse(l.first_seen) < WEEK ? 'new' : 'listed';
}

// Entry is one route entry of a project model on this vendor: the model, the entry's place in the model's live
// route, and the entry.
interface Entry { model: string; tier: number; v: RouteVendor }

// entriesOf is every live (sync) route entry of the project's models that names vendor, by model name, then in
// route order.
function entriesOf(r: Registry, vendor: string): Entry[] {
  return [...r.models].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0)).flatMap((o) =>
    syncRoute(specOf<ModelSpec>(o).route ?? []).flatMap((t, tier) =>
      (t.vendors ?? []).filter((v) => v.vendor === vendor).map((v) => ({ model: o.name, tier, v }))));
}

// usersOf is, for each of the vendor's ids, the project models that send it calls on any lane (sync, flex or
// batch), by model name: an id a model uses only for batch is still in this project.
function usersOf(r: Registry, vendor: string): Map<string, string[]> {
  const out = new Map<string, string[]>();
  for (const o of [...r.models].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))) {
    for (const t of specOf<ModelSpec>(o).route ?? []) {
      for (const v of t.vendors ?? []) {
        if (v.vendor !== vendor) continue;
        const models = out.get(v.vendor_model) ?? [];
        if (!models.includes(o.name)) out.set(v.vendor_model, [...models, o.name]);
      }
    }
  }
  return out;
}

const modelLink = (m: string) => <a className="mono rg-mlink" href={href('models', m)}>{m}</a>;

// VendorProps is the line under the header: the vendor's calls and spend of the last 7 days, the project models
// that route to it, and its version.
function VendorProps({ o, name, models }: { o: ApiObject; name: string; models: number }) {
  const use = useUsage('vendor');
  const u = use.of(name);
  return (
    <dl className="props">
      {use.error ? <UnreadUseProp /> : u && (
        <>
          <div><dt>Calls, 7 days</dt><dd><a className="rg-mlink" href={callsHref({ vendor: name, since: use.since })}>{count(u.calls)}</a></dd></div>
          <div><dt>Spend, 7 days</dt><dd>{money(u.cost)}</dd></div>
        </>
      )}
      <div><dt>Models</dt><dd>{models ? `${count(models)} in this project` : 'None in this project'}</dd></div>
      <div><dt>Version</dt><dd>v{o.version}</dd></div>
      <div><dt>Updated</dt><dd>{o.updated_by}, {ago(o.updated_at)}</dd></div>
    </dl>
  );
}

// Connection is where bobr reaches the vendor and with what: never a key's or a header's value.
function Connection({ v }: { v: VendorSpec }) {
  const headers = Object.keys(v.headers ?? {}).length;
  const where = whereOf(v);
  const row = (label: string, value: ReactNode, className?: string) => (
    <div className="rg-kvr"><dt>{label}</dt><dd className={className}>{value}</dd></div>
  );
  return (
    <Card>
      <CardHeader title="Connection" />
      <div className="cb">
        <dl className="kv rg-conn">
          {row('Adapter', <><span className="mono">{v.adapter}</span>{where && <span className="vf-sub muted">{where}</span>}</>)}
          {row('Base URL', v.base_url, 'mono rg-url')}
          {row('Key', v.key_ref ? <>From secret <span className="mono">{v.key_ref}</span></> : <span className="muted">No key</span>)}
          {row('Headers', `${headersText(headers)}${headers === 0 ? '' : headers === 1 ? ', value hidden' : ', values hidden'}`)}
          {row('Privacy', <PrivacyBadges p={v.privacy} none="None declared" />)}
        </dl>
      </div>
    </Card>
  );
}

// Prices says how the catalog may set the vendor's prices, in words. A catalog block with no prices setting lets
// prices come from the catalog, as "catalog" does, and the project's price_change rule (ask unless set) says
// whether a change is written or waits in the inbox, so the card says "may"; "manual" is never written; a
// vendor with no block gets none from it.
function Prices({ v }: { v: VendorSpec }) {
  const c = v.catalog;
  let lines: ReactNode[] = [];
  if (c) {
    lines = [
      c.prices === 'manual' ? 'Prices are set by hand' : 'Prices may come from the catalog',
      c.provider && <>Catalog provider <span className="mono">{c.provider}</span></>,
      c.list === 'off' ? 'No model list' : c.list && <>Model list from <span className="mono">{c.list}</span></>,
    ].filter(Boolean);
  }
  return (
    <Card>
      <CardHeader title="Prices" />
      <div className="cb">
        {lines.length ? (
          <ul className="rg-lines">{lines.map((l, i) => <li key={i}>{l}</li>)}</ul>
        ) : (
          <p className="rg-plain muted">This vendor has no catalog settings.</p>
        )}
      </div>
    </Card>
  );
}

interface LoadRow extends Entry { m?: CapacityMember }

// LimitsAndLoad is one row per route entry of every project model on this vendor: the limits the entry sets next
// to the load the gateway sees now, read again every 30 seconds, then the vendor's holds.
function LimitsAndLoad({ r, name }: { r: Registry; name: string }) {
  const cap = useCapacity({ vendor: name });
  const now = new Date();
  const off = cap.error !== undefined && isNotBuilt(cap.error);
  const members = cap.data?.members ?? [];
  const rows: LoadRow[] = entriesOf(r, name).map((e) => ({
    ...e, m: members.find((x) => x.model === e.model && x.vendor === name && x.vendor_model === e.v.vendor_model),
  }));
  // With an earlier answer the table keeps its load, under a line that says the refresh failed.
  const failed = cap.error !== undefined && !off && (
    <p className="ld-note" role="alert">
      Could not {cap.data ? 'refresh' : 'read'} live load{cap.error instanceof ApiError ? `: ${cap.error.message}` : '.'}
      <Button size="xs" onClick={cap.reload}>Try again</Button>
    </p>
  );
  const columns: Column<LoadRow>[] = [
    { key: 'model', header: 'Model', cell: (e) => modelLink(e.model) },
    { key: 'id', header: 'Vendor id', mono: true, cell: (e) => e.v.vendor_model },
    { key: 'place', header: 'Place', cell: (e) => <span className="ld-nw">{tierName(e.tier)}</span> },
    { key: 'limits', header: 'Limits', cell: (e) => limitsText(e.v.limits) },
    {
      key: 'load', header: 'Load now',
      cell: (e) => (e.m ? <LoadMeter m={e.m} /> : cap.data || cap.error !== undefined ? <span className="muted">Not measured</span> : ''),
    },
    { key: '429', header: 'Last 429', cell: (e) => (!e.m ? '' : e.m.last_rate_limit_at ? ago(e.m.last_rate_limit_at, now) : 'None in the last hour') },
  ];
  const holds = cap.data?.holds ?? [];
  return (
    <Card className="rg-gap">
      <CardHeader title="Limits and load" />
      <div className="ld">
        {off && <p className="ld-note">This server does not report live load.</p>}
        {failed}
        <DataTable label="Limits and load" rows={rows} columns={columns} rowKey={(e) => `${e.model}/${e.tier}/${e.v.vendor_model}`}
          empty={`No model in this project routes to ${name}.`} />
      </div>
      {holds.length > 0 && <div className="rg-holds"><HoldList holds={holds} now={now} /></div>}
      <p className="ld-note">Limits are set on each model's route.</p>
    </Card>
  );
}

type ListFilter = 'all' | 'project' | 'new' | 'gone';
const LIST_FILTERS: { value: ListFilter; label: string }[] = [
  { value: 'all', label: 'All' }, { value: 'project', label: 'In this project' }, { value: 'new', label: 'New' }, { value: 'gone', label: 'Gone' },
];

// VendorListings is the vendor's own model list, as bobr last read it: each listed id, the catalog model it
// matched, the project models that route to that id on this vendor (on any lane), and whether it is new or gone.
// Without r the card stands alone and names no project model.
export function VendorListings({ vendor, r }: { vendor: string; r?: Registry }) {
  const list = useApi<ListingList>('/admin/v1/catalog/listings', { vendor });
  const [filter, setFilter] = useState<ListFilter>('all');
  const now = new Date();
  const users = r ? usersOf(r, vendor) : new Map<string, string[]>();
  const usedBy = (l: Listing) => users.get(l.vendor_model) ?? [];
  const all = [...(list.data?.listings ?? [])].sort((a, b) => (a.vendor_model < b.vendor_model ? -1 : a.vendor_model > b.vendor_model ? 1 : 0));
  const rows = all.filter((l) => filter === 'all' || (filter === 'project' ? usedBy(l).length > 0 : listingState(l, now) === filter));
  const columns: Column<Listing>[] = [
    { key: 'id', header: 'Vendor id', mono: true, cell: (l) => l.vendor_model },
    {
      key: 'catalog', header: 'Catalog model',
      cell: (l) => (l.model_id ? <a className="mono rg-mlink" href={identityHref(l.model_id)}>{l.model_id}</a> : <span className="muted">Not matched</span>),
    },
    {
      key: 'project', header: 'In this project',
      cell: (l) => {
        const used = usedBy(l);
        return used.length ? used.map((m, i) => <Fragment key={m}>{i > 0 && ', '}{modelLink(m)}</Fragment>) : '-';
      },
    },
    { key: 'first', header: 'First seen', hidePhone: true, cell: (l) => dateShort(l.first_seen) },
    {
      key: 'state', header: 'State',
      cell: (l) => {
        const s = listingState(l, now);
        if (s === 'new') return <Pill tone="green">New</Pill>;
        if (s === 'gone') return <Pill tone="amber">Gone since {dateShort(l.gone_since!)}</Pill>;
        return <span className="muted">Listed</span>;
      },
    },
  ];
  let body: ReactNode = null;
  if (list.error !== undefined && notBuilt(list.error)) body = <p className="rg-note">This server does not read vendors' model lists.</p>;
  else if (list.error !== undefined) body = <ErrorState error={list.error} onRetry={list.reload} />;
  else if (list.data) {
    body = (
      <DataTable label={`Models ${vendor} lists`} rows={rows} columns={columns} rowKey={(l) => l.vendor_model}
        empty={all.length ? 'No listed model matches this filter.' : 'bobr has not read a model list from this vendor.'} />
    );
  }
  return (
    <Card className="rg-gap">
      <CardHeader title={<>Models <span className="mono">{vendor}</span> lists</>}>
        <Segmented<ListFilter> label="Show" value={filter} options={LIST_FILTERS} onChange={setFilter} />
      </CardHeader>
      {body}
    </Card>
  );
}

// VendorPage is one vendor. A person who may edit vendors gets the vendor list's buttons, opening its editors.
export function VendorPage({ r, name }: { r: Registry; name: string }) {
  const session = useSession();
  const [edit, setEdit] = useState<EditTarget | null>(null);
  const [privacyOf, setPrivacyOf] = useState<ApiObject | null>(null);
  const [mappingOf, setMappingOf] = useState<ApiObject | null>(null);
  const o = byName(r.vendors, name);
  const v = specOf<VendorSpec>(o);
  const actions = o && can(session, editRole('vendor')) ? (
    <>
      <Button size="sm" aria-label={`Edit privacy of vendor ${name}`} onClick={() => setPrivacyOf(o)}>Privacy</Button>
      <Button size="sm" aria-label={`Edit vendor ${name}`} onClick={() => setEdit({ kind: 'vendor', object: o })}>Edit</Button>
      {v.adapter === 'mapped' && <Button size="sm" aria-label={`Mapping of vendor ${name}`} onClick={() => setMappingOf(o)}>Mapping</Button>}
    </>
  ) : undefined;
  const header = <PageHeader icon="vendor" crumbs={[{ label: 'Vendors', href: href('vendors') }]} title={<span className="mono">{name}</span>} actions={actions} />;
  if (r.error) return <>{header}<ErrorState error={r.error} onRetry={r.reload} /></>;
  if (r.loading) return header;
  if (!o) {
    return (
      <>
        {header}
        <EmptyState title={`No vendor named ${name}.`} action={<a className="link" href={href('vendors')}>All vendors</a>} />
      </>
    );
  }
  const models = new Set(entriesOf(r, name).map((e) => e.model)).size;
  return (
    <>
      {header}
      <div className="scroll">
        <div className="content">
          <VendorProps o={o} name={name} models={models} />
          <div className="two rg-top">
            <Connection v={v} />
            <Prices v={v} />
          </div>
          <LimitsAndLoad r={r} name={name} />
          <VendorListings vendor={name} r={r} />
          <div className="rg-gap">
            <WhereUsed kind="vendor" name={name} />
          </div>
          <div className="rg-gap">
            <Changes kind="vendor" name={name} title="History" version={o.version} onReverted={r.reload} />
          </div>
        </div>
      </div>
      {privacyOf && <VendorPrivacyForm object={privacyOf} onClose={() => setPrivacyOf(null)} onNext={setEdit} />}
      {edit && <SpecEditor {...edit} onClose={() => setEdit(null)} onSaved={r.reload} />}
      {mappingOf && <VendorMappingPanel key={mappingOf.name} object={mappingOf} onClose={() => setMappingOf(null)} onSaved={r.reload} />}
    </>
  );
}
