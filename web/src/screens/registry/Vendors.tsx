// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The vendors: where each one is reached, which secret holds its key, what bobr does with its price changes, how
// many of the project's models route to each and the last upstream change bobr saw there (vendorSeen.ts), under
// one toolbar (search, Add filter, the columns and row-height menus), in a table that selects rows and opens each
// row on its status (vendorStatus.ts): one mark for the vendor's whole state, and after the name, in plain text, why
// it is not green. Header values are never shown; the screen has no need for them. A vendor's
// row opens its page (VendorPage.tsx). New vendor opens the presets as cards (VendorPreset.tsx), and the picked
// one fills the vendor form (VendorForm.tsx), which Edit and Privacy in a row's More menu open too; Mapping in
// the menu opens the Mapping drawer (VendorMapping.tsx). Ticked rows get the bulk actions of VendorsBulk.tsx.
// A row is one line: a long value is cut and whole in its tooltip, and the privacy claims past the first are a
// count. Under 1600px the least needed columns are left out by width, so the list does not scroll sideways. The
// order is in the address (?order=-models), as the filter is, and a created vendor opens its page.
import { useEffect, useMemo, useState } from 'react';
import type { ApiObject, VendorSpec } from '../../api/types';
import { count } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable, type Sort } from '../../ui/DataTable';
import { filterHref } from '../../ui/filter';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, Pill } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { MoreChip } from '../../ui/MoreChip';
import { MoreMenu } from '../../ui/MoreMenu';
import { SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { orderHref, orderOf, sortOf } from '../catalog/listOrder';
import { inboxHref } from '../inbox/links';
import { KIND_GROUP } from '../inbox/types';
import { useCapacity } from './Load';
import { claimBadges, editRole, type Registry, specOf, type VendorPrivacy } from './registry';
import { VendorEditor } from './VendorForm';
import { MappingEditor } from './VendorMapping';
import { VendorPresetPanel } from './VendorPreset';
import { useMedia } from './useMedia';
import { noPriceWhy, priceRule, projectPriceRule, RULE_SHORT, RULE_WORDS, vendorActions } from './VendorsBulk';
import { modelCount, seenWords, useUpstreamVendors, waitingKind } from './vendorSeen';
import { useVendorChecks, type VendorStatus, vendorStatus } from './vendorStatus';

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
// The list starts by name. The columns a header sorts by, as the address names them, and what stays in the address
// through a change of the filter.
const FIRST: Sort = { key: 'name', dir: 'asc' };
const SORTS = ['name', 'seen', 'models'];
const KEEP = ['order'];
// TIGHT is the width of a column that is as wide as its one line and no wider: what the row has left goes to
// Privacy, the column that gives way.
const TIGHT = '1%';
const byName = (a: ApiObject, b: ApiObject) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
// The widths under which the list leaves a column out: Key and headers under 1600px, On a price change under 1280px.
// The reason after a vendor's name and what waits at the vendor take the room one of them had, so a window from
// 1280px up reads the reason and the first privacy claim whole (the claim's short form: PrivacyBadges). With both
// gone the row fits a 1024px window with the sidebar beside it, where the reason is left to the mark's tooltip
// under 1152px (vendors-bulk.css).
// The holds of every vendor: the same filter on every draw, so useCapacity asks once and then every 30 seconds.
const ALL_HOLDS = {};
const NO_KEY = '(max-width: 1599px)';
const NO_PRICES = '(max-width: 1279px)';

// The list reads its filter from the address itself (useListTools); query is still passed by the screen.
export function VendorList({ r, query }: { r: Registry; query: URLSearchParams }) {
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
  const tools = useListTools({ path: 'vendors', rows: r.loading ? undefined : r.vendors, fields, text: vendorText, noun: NOUN, keep: KEEP });
  // The order lives there too: a header press writes it, and the first order (by name) is no parameter.
  const sort = sortOf(query.get('order'), SORTS, FIRST);
  // Rows that tie in a column stay in the order of their names, whichever way the column is sorted.
  const tie = (a: ApiObject, b: ApiObject) => (sort.dir === 'desc' ? -1 : 1) * byName(a, b);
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
  // Each vendor's status: how the last check of its model list went, read with the keys the vendor refuses (the
  // gateway's holds, every vendor's in one request, read again every 30 seconds as the vendor's page reads its own:
  // a hold lasts minutes, so one that ended or began while the list is open shows) and the change that waits for a
  // person. A server that reports no load, and a read that failed, leave the holds out.
  const checks = useVendorChecks();
  const holds = useCapacity(ALL_HOLDS).data?.holds;
  const statusOf = (name: string): VendorStatus =>
    vendorStatus(checks.of(name), checks.loaded, now, { vendor: name, holds, waiting: waitingKind(seen.get(name)) });
  // What a window narrower than the whole row leaves out, by width, as it already leaves out the host, and whose
  // models the count is of, under 1440px (vendors-bulk.css). What a vendor is set up with goes first, since its
  // page says it: the key's secret and headers (its Connection card), then what bobr does with its price changes
  // (its Prices card). Privacy, the last change and the count of the project's models stay at every width, with
  // the row's menu.
  const noKey = useMedia(NO_KEY);
  const noPrices = useMedia(NO_PRICES);

  const columns: Column<ApiObject>[] = [
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    {
      key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (o) => {
        const st = statusOf(o.name);
        return <StatusMark value={st.value} tone={st.tone} label={st.label} />;
      },
    },
    {
      // The row's title: plain text, which the table makes the row's link (rowHref). A mark that is not green says
      // why after the name, the row's state said once: plain text in the secondary tone, which opens the vendor's
      // page, where the rest is, or the inbox for a change that waits there. The mark carries the color, so the
      // reason is no pill.
      key: 'name', header: 'Vendor', hideable: false, phone: 'title', cell: (o) => o.name, sort: byName,
      after: (o) => {
        const st = statusOf(o.name);
        if (!st.why) return null;
        const kind = seen.get(o.name)?.last_change_kind ?? '';
        return <a className="ent vb-why" href={st.inbox ? inboxHref({ group: KIND_GROUP[kind], kind }) : href('vendors', o.name)} title={st.label}>{st.why}</a>;
      },
    },
    {
      // The adapter in plain text, as a kind is on every list, where it runs, and the host of its base URL, on one
      // line. A long host is cut, and under 1440px, where the row has no room for it, it is left to the cell's
      // tooltip and the vendor's page (vendors-bulk.css), and the header then says Adapter alone.
      key: 'adapter', header: <>Adapter <span className="vb-hosth">and host</span></>, label: 'Adapter and host', width: TIGHT, phone: 'line', phoneLabel: false,
      cell: (o) => {
        const v = specOf<VendorSpec>(o);
        const where = whereOf(v);
        return (
          <span className="vb-one vb-ad muted" title={[v.adapter, where, v.base_url].filter(Boolean).join(' · ')}>
            <span className="vb-kind">{v.adapter}</span>
            {where && <span className="vb-where">{where}</span>}
            {v.base_url && <span className="mono vb-cut vb-host" title={v.base_url}>{hostOf(v.base_url)}</span>}
          </span>
        );
      },
    },
    {
      // The secret that holds the key, and after it how many extra headers go with it ("+1", the kit's count, which
      // names them: a header's value is never shown): how bobr signs in to the vendor. The tooltip says it in words.
      key: 'key', header: 'Key and headers', width: TIGHT, phone: 'hide',
      cell: (o) => {
        const v = specOf<VendorSpec>(o);
        const n = Object.keys(v.headers ?? {}).length;
        return (
          <span className="vb-one" title={`${v.key_ref ? `Key from secret ${v.key_ref}` : 'No key'}. ${headersText(n)}.`}>
            {v.key_ref ? <span className="mono vb-cut">{v.key_ref}</span> : <span className="muted">No key</span>}
            <MoreChip hidden={Object.keys(v.headers ?? {})} noun={['header', 'headers']} />
          </span>
        );
      },
    },
    {
      // The first claim as a pill, and how many more: a vendor's page shows them all. This is the column that
      // gives way: it takes the room the others leave (width 100%), and its pill is cut where that is little.
      key: 'privacy', header: 'Privacy', width: '100%', phone: 'hide',
      cell: (o) => <span className="rg-priv"><span className="rg-priv-l">Privacy:</span><PrivacyBadges p={specOf<VendorSpec>(o).privacy} none="None declared" max={1} /></span>,
    },
    {
      // What bobr does when the vendor changes a price: the vendor's own rule, the project's, or why none applies.
      key: 'prices', header: 'On a price change', width: TIGHT, phone: 'hide',
      cell: (o) => {
        const spec = specOf<VendorSpec>(o);
        // No catalog reads faint, as the project's rule does: it is no setting of the vendor's, By hand is.
        const none = noPriceWhy(spec);
        if (none) return <span className={spec.catalog ? 'vb-nw' : 'faint vb-nw'} title={none.why}>{none.short}</span>;
        const own = priceRule(spec);
        return own
          ? <span className="vb-nw">{RULE_SHORT[own]}</span>
          : <span className="faint vb-nw" title={`The project's rule: ${RULE_WORDS[project]}`}>Project's rule</span>;
      },
    },
    {
      // The last change and, on its line, what became of one that is decided. One that waits on a person is the
      // row's state, which its mark and the words after its name say: here the change itself is the way to the
      // inbox, with no "Needs you" run into its time. A row whose reason is another (a refused key, a failing list
      // check) says the wait here, as the change's state: nothing else a sighted person reads in the row would. It
      // is the kit's amber state, its mark and "Needs you", first in the cell: what asks for a person is never the
      // quietest thing of its row.
      // Newest first on the first press; a vendor bobr saw nothing at comes last.
      key: 'seen', header: 'Last change', width: TIGHT, phone: 'line', phoneLabel: false, sortFirst: 'desc',
      sort: (a, b) => (seen.get(a.name)?.last_change_at ?? '').localeCompare(seen.get(b.name)?.last_change_at ?? '') || tie(a, b),
      cell: (o) => {
        if (!upstream.data) return '';
        const w = seenWords(seen.get(o.name), now);
        const open = seen.get(o.name)?.last_change_state === 'open';
        if (!w) return <span className="muted vb-nw">Nothing seen yet</span>;
        const kind = seen.get(o.name)?.last_change_kind ?? '';
        // said: the words after the vendor's name already say this change waits.
        const said = open && statusOf(o.name).inbox;
        return (
          <span className="vb-one" title={w.title || undefined}>
            {/* The link's name says the state of a change that waits, so a screen reader is not told it twice. */}
            {open && !said && <StatusMark tone="warn" word={w.state} size={14} aria-hidden="true" />}
            {open
              ? <a className="ent" href={inboxHref({ group: KIND_GROUP[kind], kind })} aria-label={`${w.text}: ${w.state}, open it in the inbox`}>{w.text}</a>
              : <span>{w.text}</span>}
            {w.state && !open && <span className="muted">{w.state}</span>}
          </span>
        );
      },
    },
    {
      // How many of the project's models route to the vendor, in any tier and lane. A phone leaves it to the
      // vendor's page, so its row stays two lines.
      key: 'models', header: <span><span className="vb-your">Your</span>{' '}<span className="vb-m">models</span></span>, label: 'Your models', width: TIGHT, align: 'right', phone: 'hide', sortFirst: 'desc',
      sort: (a, b) => modelCount(r.models, a.name) - modelCount(r.models, b.name) || tie(a, b),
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

  // made is the vendor a create just made. Its page opens once the list holds it, so the page never says there is
  // no such vendor while the list is read again. A failed reload opens it too: the page offers Try again.
  const [made, setMade] = useState<string>();
  const arrived = made !== undefined && (r.error !== undefined || r.vendors.some((o) => o.name === made));
  useEffect(() => {
    if (!arrived || !made) return;
    setMade(undefined);
    navigate(href('vendors', made));
  }, [arrived, made]);

  // Which columns show and how high the rows are is kept per list, in the browser. A window with no room for
  // every column leaves out the least needed, so the list never scrolls sideways for them: the columns menu
  // offers the ones the window has room for, and the vendor's page says the rest.
  const fits = columns.filter((c) => !(c.key === 'key' && noKey) && !(c.key === 'prices' && noPrices));
  const cols = useColumns('vendors', fits);
  const [density, setDensity] = useDensity('vendors');
  const about = 'A vendor is an AI provider bobr sends calls to: its address, and the secret that holds its key.';
  // read: every list answered. none: the project has no vendor, whatever filter the address holds.
  const read = !r.loading && r.error === undefined;
  const none = read && r.vendors.length === 0;

  return (
    <>
      {/* The page's one filled button, with the plus every create button has. It opens the presets as cards, with
          "Empty vendor" beside them. A project with no vendor has it in the empty state, so the header does not
          offer it a second time: it comes to the header with the first vendor, as on the Traces list. */}
      <SectionHeader tab="vendors" counts={{ models: read ? r.models.length : undefined, vendors: read ? r.vendors.length : undefined }}
        actions={admin && !none && <Button size="sm" variant="primary" icon="plus" onClick={() => setAdding(true)}>New vendor</Button>} />
      <Toolbar label="Vendors" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <SearchField {...tools.search} placeholder="Search vendors" help />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      {/* ListBody draws loading before an error, and the registry is loading until every list answered: a failed
          list must not sit under skeleton rows. A project with no vendor says so whatever filter the address
          holds: nothing is there to match, and the empty state holds New vendor, which the header then leaves out. */}
      <ListBody label="Vendors" className="vb-list" density={density}
        loading={r.loading && !r.error} error={r.error} onRetry={r.reload} {...tools.body}
        filtered={tools.body.filtered && !none}
        empty={{
          icon: 'vendor', title: 'No vendors yet',
          body: admin ? about : `${about} An admin adds one with New vendor.`,
          // Filled: with no vendor this is the page's one filled button, and the header draws none.
          action: admin ? <Button variant="primary" icon="plus" onClick={() => setAdding(true)}>New vendor</Button> : undefined,
        }}>
        <DataTable label="Vendors" rows={tools.rows} columns={cols.columns} rowKey={(o) => o.name} stickyHeader density={density}
          sort={sort} onSort={(next) => navigate(orderHref(window.location.hash, orderOf(next, FIRST)))} rowHref={(o) => href('vendors', o.name)}
          selected={actions.length ? sel.selected : undefined} onSelect={actions.length ? sel.onSelect : undefined} />
      </ListBody>
      {/* The bar of the ticked rows is docked under the list (dock: 'foot'). */}
      {bulk.bar}
      {bulk.banner}
      {bulk.drawer}
      {edit && (
        <VendorEditor key={edit.object?.name ?? edit.name ?? ''} object={edit.object} name={edit.name} initial={edit.initial} focus={edit.focus}
          onClose={() => setEdit(null)} onDeleted={() => r.reload()}
          // A new vendor opens its page, as a new operation does, once the list holds it; an edited one stays in
          // the list.
          onSaved={(saved) => {
            r.reload();
            if (!edit.object) setMade(saved.name);
          }} />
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

// PrivacyBadges shows what a vendor, route entry or key declares, as declared. max is for a line that holds one
// row: the first max claims are pills, and the rest the kit's count ("+2"), whose tooltip and name say them. On
// that line a pill names the claim alone ("Zero retention"), so it is never cut in a word, and its tooltip starts
// with the whole of it ("Zero retention on request").
export function PrivacyBadges({ p, none, max }: { p?: VendorPrivacy; none?: string; max?: number }) {
  const badges = claimBadges(p);
  if (!badges.length) return none ? <span className="muted">{none}</span> : null;
  const shown = max === undefined ? badges : badges.slice(0, max);
  const rest = badges.slice(shown.length).map((b) => b.text);
  return (
    <span className="rg-badges">
      {shown.map((b, i) => (max !== undefined && b.short
        ? <Pill key={`${i}-${b.text}`} tone="neutral" title={[b.text, b.title].filter(Boolean).join('. ')}>{b.short}</Pill>
        : <Pill key={`${i}-${b.text}`} tone="neutral" title={b.title}>{b.text}</Pill>))}
      <MoreChip hidden={rest} noun={['privacy claim', 'privacy claims']} />
    </span>
  );
}
