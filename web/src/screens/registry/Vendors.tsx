// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The vendors: where each one is reached, which secret holds its key, what bobr does with its price changes, how
// many of the project's models route to each and the last upstream change bobr saw there (vendorSeen.ts), under
// one toolbar (search, Add filter, the columns and row-height menus), in a table that selects rows and opens each
// row on its status (vendorStatus.ts). Header values are never shown; the screen has no need for them. A vendor's
// row opens its page (VendorPage.tsx). New vendor opens the presets as cards (VendorPreset.tsx), and the picked
// one fills the vendor form (VendorForm.tsx), which Edit and Privacy in a row's More menu open too; Mapping in
// the menu opens the Mapping drawer (VendorMapping.tsx). Ticked rows get the bulk actions of VendorsBulk.tsx.
import { useMemo, useState } from 'react';
import type { ApiObject, VendorSpec } from '../../api/types';
import { count } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { filterHref } from '../../ui/filter';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, Pill } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { MoreMenu } from '../../ui/MoreMenu';
import { SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { inboxHref } from '../inbox/links';
import { KIND_GROUP } from '../inbox/types';
import { claimBadges, editRole, type Registry, specOf, type VendorPrivacy } from './registry';
import { VendorEditor } from './VendorForm';
import { MappingEditor } from './VendorMapping';
import { VendorPresetPanel } from './VendorPreset';
import { noPriceWhy, priceRule, projectPriceRule, RULE_SHORT, RULE_WORDS, vendorActions } from './VendorsBulk';
import { modelCount, seenWords, useUpstreamVendors } from './vendorSeen';
import { useVendorChecks, vendorStatus } from './vendorStatus';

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

// What the plain words of the search look in, and the rows' word for the count. Both are the same on every draw,
// as useListTools asks.
const vendorText = (o: ApiObject) => [o.name, specOf<VendorSpec>(o).base_url];
const NOUN = ['vendor', 'vendors'] as const;

// The list reads its filter from the address itself (useListTools); query is still passed by the screen.
export function VendorList({ r }: { r: Registry; query: URLSearchParams }) {
  const session = useSession();
  const admin = can(session, editRole('vendor'));
  // edit is the vendor the form is open on ({} for a new one, a name and a starting spec from a preset), and
  // the section it opens on.
  const [edit, setEdit] = useState<{ object?: ApiObject; name?: string; initial?: VendorSpec; focus?: 'privacy' } | null>(null);
  // adding is the New vendor sheet: the presets as cards, with "Empty vendor" beside them.
  const [adding, setAdding] = useState(false);
  const [mappingOf, setMappingOf] = useState<ApiObject | null>(null);
  // The one field of the filter: the adapters this project's vendors use. useListTools wants the same list on
  // every draw, so it is built again only when the adapters change.
  const adapters = [...new Set(r.vendors.map((o) => specOf<VendorSpec>(o).adapter))].sort().join(' ');
  const fields = useMemo<ListField<ApiObject>[]>(
    () => [{ key: 'adapter', label: 'Adapter', values: adapters ? adapters.split(' ') : undefined, get: (o) => specOf<VendorSpec>(o).adapter }],
    [adapters],
  );
  // The filter lives in the address: the adapter under its key, the plain words under q.
  const tools = useListTools({ path: 'vendors', rows: r.loading ? undefined : r.vendors, fields, text: vendorText, noun: NOUN });
  // A new filter starts from nothing ticked; a vendor that leaves the list drops out.
  const sel = useSelection(tools.scope, tools.rows.map((o) => o.name));
  // No action here is open to a read person. vendorActions gives the admin-only ones to an admin.
  const actions = can(session, 'change') ? vendorActions(r, admin) : [];
  const bulk = useBulk({ noun: 'vendors', actions, picked: tools.rows.filter((o) => sel.selected.has(o.name)), onClear: sel.clear, reload: r.reload, dock: 'foot' });
  const project = projectPriceRule(r);
  // Each vendor's last upstream change: while it loads, or when it fails, the column shows the empty dash.
  const upstream = useUpstreamVendors();
  const seen = new Map((upstream.data?.vendors ?? []).map((s) => [s.vendor, s]));
  const now = new Date();
  // Each vendor's status: how the last check of its model list went.
  const checks = useVendorChecks();

  const columns: Column<ApiObject>[] = [
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    {
      key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (o) => {
        const st = vendorStatus(checks.of(o.name), checks.loaded, now);
        return <StatusMark value={st.value} label={st.label} />;
      },
    },
    {
      // The row's title: plain text, which the table makes the row's link (rowHref).
      key: 'name', header: 'Vendor', hideable: false, phone: 'title', cell: (o) => o.name,
      sort: (a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0),
    },
    {
      // The adapter as a tag, where it runs, and the host of its base URL, whose title is the whole URL.
      key: 'adapter', header: 'Adapter and host', phone: 'line', phoneLabel: false,
      cell: (o) => {
        const v = specOf<VendorSpec>(o);
        return (
          <span className="muted">
            <Chip size="sm" outline>{v.adapter}</Chip>{whereOf(v) && <span className="vf-sub">{whereOf(v)}</span>}
            {v.base_url && <span className="mono vb-sub vb-host" title={v.base_url}>{hostOf(v.base_url)}</span>}
          </span>
        );
      },
    },
    {
      // The key, and under it the extra headers sent with it: how bobr signs in to the vendor.
      key: 'key', header: 'Key and headers', phone: 'hide',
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
      key: 'privacy', header: 'Privacy', phone: 'hide',
      cell: (o) => <span className="rg-priv"><span className="rg-priv-l">Privacy:</span><PrivacyBadges p={specOf<VendorSpec>(o).privacy} none="None declared" /></span>,
    },
    {
      key: 'prices', header: 'Price changes', phone: 'hide',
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
      key: 'seen', header: 'Last change', phone: 'line', phoneLabel: true,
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
    {
      // How many of the project's models route to the vendor, in any tier and lane.
      key: 'models', header: 'Your models', align: 'right', phone: 'line', phoneLabel: true,
      cell: (o) => {
        const n = modelCount(r.models, o.name);
        // A count is a way to those models: the Models list filtered to the vendor.
        return n
          ? <a className="ent vb-nw" href={filterHref('models', { vendor: o.name })} aria-label={`Models that route to ${o.name}: ${count(n)}`}>{count(n)}</a>
          : <span className="faint vb-nw">{count(n)}</span>;
      },
    },
  ];
  if (admin) {
    // One menu a row, at the right. An empty header: the columns menu names it Actions, and it cannot be hidden.
    // On a phone it ends the row's first line.
    columns.push({
      key: 'more', header: '', label: 'Actions', hideable: false, width: '56px', align: 'right', phone: 'end',
      cell: (o) => (
        <MoreMenu label={`More for vendor ${o.name}`} items={[
          { key: 'edit', label: 'Edit', run: () => setEdit({ object: o }) },
          { key: 'privacy', label: 'Privacy', run: () => setEdit({ object: o, focus: 'privacy' }) },
          ...(specOf<VendorSpec>(o).adapter === 'mapped' ? [{ key: 'mapping', label: 'Mapping', run: () => setMappingOf(o) }] : []),
        ]} />
      ),
    });
  }

  // Which columns show and how high the rows are is kept per list, in the browser.
  const cols = useColumns('vendors', columns);
  const [density, setDensity] = useDensity('vendors');
  const about = 'A vendor is an AI provider bobr sends calls to: its address, and the secret that holds its key.';

  return (
    <>
      {/* The page's one filled button. It opens the presets as cards, with "Empty vendor" beside them. */}
      <SectionHeader tab="vendors" counts={{ models: r.loading || r.error !== undefined ? undefined : r.models.length, vendors: r.loading || r.error !== undefined ? undefined : r.vendors.length }} actions={admin && <Button size="sm" variant="primary" onClick={() => setAdding(true)}>New vendor</Button>} />
      <Toolbar label="Vendors" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <SearchField {...tools.search} placeholder="Search vendors" help />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      {/* ListBody draws loading before an error, and the registry is loading until every list answered: a failed
          list must not sit under skeleton rows. */}
      <ListBody label="Vendors" className="vb-list" density={density}
        loading={r.loading && !r.error} error={r.error} onRetry={r.reload} {...tools.body}
        empty={{
          icon: 'vendor', title: 'No vendors yet',
          body: admin ? about : `${about} An admin adds one with New vendor.`,
          // Outline: the header holds the page's filled button.
          action: admin ? <Button onClick={() => setAdding(true)}>New vendor</Button> : undefined,
        }}>
        <DataTable label="Vendors" rows={tools.rows} columns={cols.columns} rowKey={(o) => o.name} stickyHeader density={density}
          sort={{ key: 'name', dir: 'asc' }} rowHref={(o) => href('vendors', o.name)}
          selected={actions.length ? sel.selected : undefined} onSelect={actions.length ? sel.onSelect : undefined} />
      </ListBody>
      {/* The bar of the ticked rows is docked under the list (dock: 'foot'). */}
      {bulk.bar}
      {bulk.banner}
      {bulk.drawer}
      {edit && (
        <VendorEditor key={edit.object?.name ?? edit.name ?? ''} object={edit.object} name={edit.name} initial={edit.initial} focus={edit.focus}
          onClose={() => setEdit(null)} onSaved={() => r.reload()} onDeleted={() => r.reload()} />
      )}
      {adding && (
        <VendorPresetPanel onClose={() => setAdding(false)}
          onScratch={() => {
            setAdding(false);
            setEdit({});
          }}
          onContinue={(name, spec) => {
            setAdding(false);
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
