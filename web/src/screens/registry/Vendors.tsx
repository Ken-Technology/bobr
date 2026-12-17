// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The vendors: where each one is reached, which secret holds its key, what bobr does with its price changes, how
// many of the project's models route to each and the last upstream change bobr saw there (vendorSeen.ts), in a
// table that selects rows. Header values are never shown; the screen has no need for them. A vendor's row opens
// its page (VendorPage.tsx). New vendor opens the vendor form (VendorForm.tsx), and so do Edit and Privacy in a
// row's More menu; Add from preset fills it; Mapping in the menu opens the Mapping drawer (VendorMapping.tsx).
// Ticked rows get the bulk actions of VendorsBulk.tsx.
import { useState } from 'react';
import type { ApiObject, VendorSpec } from '../../api/types';
import { count } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import { FilterBar } from '../../ui/FilterBar';
import { type Facet, filterHref, type Filters, filtersFrom } from '../../ui/filter';
import { Button, Card, EmptyState, ErrorState, Pill } from '../../ui/kit';
import { MoreMenu } from '../../ui/MoreMenu';
import { inboxHref } from '../inbox/links';
import { KIND_GROUP } from '../inbox/types';
import { claimBadges, editRole, type Registry, specOf, type VendorPrivacy } from './registry';
import { VendorEditor } from './VendorForm';
import { MappingEditor } from './VendorMapping';
import { VendorPresetPanel } from './VendorPreset';
import { noPriceWhy, priceRule, projectPriceRule, RULE_SHORT, RULE_WORDS, vendorActions } from './VendorsBulk';
import { modelCount, seenWords, useUpstreamVendors } from './vendorSeen';

// whereOf is a vendor's platform, auth and region, the ones set: "vertex · us-central1", "aws_sigv4 · us-east-1".
export function whereOf(v: VendorSpec): string {
  return [v.platform, v.auth === 'header' ? '' : v.auth, v.region].filter(Boolean).join(' · ');
}

// headersText is how many extra headers a vendor sends: "No extra headers", "1 extra header", "2 extra headers".
export function headersText(n: number): string {
  return n === 0 ? 'No extra headers' : n === 1 ? '1 extra header' : `${count(n)} extra headers`;
}

// hostOf is a base URL's host, "fake-a.example.com", or the text as it is when it is no URL.
export function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

// matches is whether vendor o passes the filter: its adapter, and free text in its name or base URL.
function matches(o: ApiObject, f: Filters, q: string): boolean {
  const v = specOf<VendorSpec>(o);
  if (f.adapter && v.adapter !== f.adapter) return false;
  const t = q.toLowerCase();
  return !t || o.name.toLowerCase().includes(t) || (v.base_url ?? '').toLowerCase().includes(t);
}

export function VendorList({ r, query }: { r: Registry; query: URLSearchParams }) {
  const session = useSession();
  const admin = can(session, editRole('vendor'));
  // edit is the vendor the form is open on ({} for a new one, a name and a starting spec from a preset), and
  // the section it opens on.
  const [edit, setEdit] = useState<{ object?: ApiObject; name?: string; initial?: VendorSpec; focus?: 'privacy' } | null>(null);
  const [fromPreset, setFromPreset] = useState(false);
  const [mappingOf, setMappingOf] = useState<ApiObject | null>(null);
  const facets: Facet[] = [{ key: 'adapter', label: 'adapter', values: [...new Set(r.vendors.map((o) => specOf<VendorSpec>(o).adapter))].sort() }];
  const filters = filtersFrom(query, facets);
  const q = query.get('q') ?? '';
  const shown = r.vendors.filter((o) => matches(o, filters, q));
  // A new filter starts from nothing ticked; a vendor that leaves the list drops out.
  const sel = useSelection(JSON.stringify([filters, q]), shown.map((o) => o.name));
  // No action here is open to a read person. vendorActions gives the admin-only ones to an admin.
  const actions = can(session, 'change') ? vendorActions(r, admin) : [];
  const bulk = useBulk({ noun: 'vendors', actions, picked: shown.filter((o) => sel.selected.has(o.name)), onClear: sel.clear, reload: r.reload });
  const project = projectPriceRule(r);
  // Each vendor's last upstream change: while it loads, or when it fails, the column shows the empty dash.
  const upstream = useUpstreamVendors();
  const seen = new Map((upstream.data?.vendors ?? []).map((s) => [s.vendor, s]));
  const now = new Date();

  const columns: Column<ApiObject>[] = [
    {
      key: 'name', header: 'Vendor', cell: (o) => <a className="ent mono rg-name" href={href('vendors', o.name)}>{o.name}</a>,
      sort: (a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0),
    },
    {
      // How many of the project's models route to the vendor, in any tier and lane.
      key: 'models', header: 'Your models', align: 'right',
      cell: (o) => {
        const n = modelCount(r.models, o.name);
        // A count is a way to those models: the Models list filtered to the vendor.
        return n
          ? <a className="ent vb-nw" href={filterHref('models', { vendor: o.name })} aria-label={`Models that route to ${o.name}: ${count(n)}`}>{count(n)}</a>
          : <span className="faint vb-nw">{count(n)}</span>;
      },
    },
    {
      // The adapter, where it runs, and the host of its base URL, whose title is the whole URL.
      key: 'adapter', header: 'Adapter and host',
      cell: (o) => {
        const v = specOf<VendorSpec>(o);
        return (
          <span className="muted">
            {v.adapter}{whereOf(v) && <span className="vf-sub">{whereOf(v)}</span>}
            {v.base_url && <span className="mono vb-sub vb-host" title={v.base_url}>{hostOf(v.base_url)}</span>}
          </span>
        );
      },
    },
    {
      // The key, and under it the extra headers sent with it: how bobr signs in to the vendor.
      key: 'key', header: 'Key and headers',
      cell: (o) => {
        const v = specOf<VendorSpec>(o);
        return (
          <>
            <span className="rg-ell vb-nw" title={v.key_ref ? `Key from secret ${v.key_ref}` : undefined}>
              {v.key_ref ? <>secret <span className="mono">{v.key_ref}</span></> : <span className="muted">No key</span>}
            </span>
            <span className="muted vb-sub">{headersText(Object.keys(v.headers ?? {}).length)}</span>
          </>
        );
      },
    },
    {
      key: 'privacy', header: 'Privacy',
      cell: (o) => <span className="rg-priv"><span className="rg-priv-l">Privacy:</span><PrivacyBadges p={specOf<VendorSpec>(o).privacy} none="None declared" /></span>,
    },
    {
      key: 'prices', header: 'Price changes',
      cell: (o) => {
        const spec = specOf<VendorSpec>(o);
        // No catalog reads faint, as the project's rule does: it is no setting of the vendor's, By hand is.
        const none = noPriceWhy(spec);
        if (none) return <span className={spec.catalog ? 'vb-nw' : 'faint vb-nw'} title={none.why}>{none.short}</span>;
        const own = priceRule(spec);
        return own
          ? <span>{RULE_SHORT[own]}</span>
          : <span className="faint vb-nw" title={`The project's rule: ${RULE_WORDS[project]}`}>Project's rule</span>;
      },
    },
    {
      key: 'seen', header: 'Last change seen',
      cell: (o) => {
        if (!upstream.data) return '';
        const w = seenWords(seen.get(o.name), now);
        const open = seen.get(o.name)?.last_change_state === 'open';
        if (!w) return <span className="muted vb-nw">Nothing seen yet</span>;
        const kind = seen.get(o.name)?.last_change_kind ?? '';
        // The kind and the time each stay whole; where the list is tight, the time goes under the kind.
        return (
          <span title={w.title || undefined}>
            <span className="vb-nw">{w.kind},</span> <span className="vb-nw">{w.when}</span>
            {w.state && (open
              ? <span className="vb-sub"><a className="pill am vb-needs" href={inboxHref({ group: KIND_GROUP[kind], kind })}>{w.state}</a></span>
              : <span className="muted vb-sub">{w.state}</span>)}
          </span>
        );
      },
    },
  ];
  if (admin) {
    // One menu a row, at the right; on a phone, at the card's top right beside the name.
    columns.push({
      key: 'more', header: '', width: '56px', align: 'right', phoneAside: true,
      cell: (o) => (
        <MoreMenu label={`More for vendor ${o.name}`} items={[
          { key: 'edit', label: 'Edit', run: () => setEdit({ object: o }) },
          { key: 'privacy', label: 'Privacy', run: () => setEdit({ object: o, focus: 'privacy' }) },
          ...(specOf<VendorSpec>(o).adapter === 'mapped' ? [{ key: 'mapping', label: 'Mapping', run: () => setMappingOf(o) }] : []),
        ]} />
      ),
    });
  }

  let body;
  if (r.error) body = <ErrorState error={r.error} onRetry={r.reload} />;
  else if (r.loading) body = null;
  else if (!r.vendors.length) body = <EmptyState title="No vendors yet." />;
  else {
    body = (
      <div className="scroll">
        <div className="content rg-stack">
          {bulk.banner}
          <FilterBar facets={facets} value={filters} free={q} placeholder="Filter vendors"
            onChange={(f, free) => navigate(filterHref('vendors', { ...f, q: free }))} />
          <Card className="rg-list vb-list">
            {bulk.bar}
            <DataTable label="Vendors" rows={shown} columns={columns} rowKey={(o) => o.name} sort={{ key: 'name', dir: 'asc' }}
              onRowClick={(o) => navigate(href('vendors', o.name))}
              selected={actions.length ? sel.selected : undefined} onSelect={actions.length ? sel.onSelect : undefined}
              empty={<span>No vendors match. <a className="link" href={href('vendors')}>Clear the filter</a></span>} />
          </Card>
        </div>
      </div>
    );
  }
  return (
    <>
      <SectionHeader
        tab="vendors"
        actions={
          <>
            {admin && (
              <>
                <Button size="sm" onClick={() => setFromPreset(true)}>Add from preset</Button>
                <Button size="sm" onClick={() => setEdit({})}>New vendor</Button>
              </>
            )}
          </>
        }
      />
      {body}
      {bulk.drawer}
      {edit && (
        <VendorEditor key={edit.object?.name ?? edit.name ?? ''} object={edit.object} name={edit.name} initial={edit.initial} focus={edit.focus}
          onClose={() => setEdit(null)} onSaved={() => r.reload()} onDeleted={() => r.reload()} />
      )}
      {fromPreset && (
        <VendorPresetPanel onClose={() => setFromPreset(false)} onContinue={(name, spec) => {
          setFromPreset(false);
          setEdit({ name, initial: spec });
        }} />
      )}
      {mappingOf && <MappingEditor key={mappingOf.name} object={mappingOf} onClose={() => setMappingOf(null)} onSaved={() => r.reload()} />}
    </>
  );
}

// PrivacyBadges shows what a vendor, route entry or key declares, as declared.
export function PrivacyBadges({ p, none }: { p?: VendorPrivacy; none?: string }) {
  const badges = claimBadges(p);
  if (!badges.length) return none ? <span className="muted">{none}</span> : null;
  return <span className="rg-badges">{badges.map((b, i) => <Pill key={`${i}-${b.text}`} tone="neutral" title={b.title}>{b.text}</Pill>)}</span>;
}
