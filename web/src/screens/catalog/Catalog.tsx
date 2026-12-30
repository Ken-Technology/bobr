// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The catalog list, #/catalog, built the way the Traces list is (screens/traces/TraceList.tsx): the section header,
// one toolbar (the search, Add filter, then columns and row height) and the list's body with the table. Families
// and Review are tabs of Models beside Catalog (shell/sections.ts), the one way to them: the toolbar draws no
// switch of its own. The server filters the list and pages it by cursor, fifty identities at a time, so the
// address is the state: each field's value under its key, the free text under q and the order under order. What
// changed in the last week is a filter of the page's own in the toolbar, a chip that is on or off (changed=week in
// the address): on, the list holds the identities the week's changes name, under the lines that say what changed.
// A phone has it in the toolbar's Filters sheet, as every filter. A row also says what the project has of its
// identity, from the project's own data: the vendors that list it, the model that is it and what that model bills.
//
// The server orders the list and takes no order of a person's choosing, so Released and Context sort in the
// browser, once the whole list is here (no page left to load): a sort of the fifty rows of one page would put
// the newest of them first, not the newest of the catalog.
import { useMemo, useState } from 'react';
import { api, ApiError, type Query } from '../../api/client';
import type { ApiObject, ModelSpec } from '../../api/types';
import { count, NONE, tokens } from '../../lib/format';
import { useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { href, navigate, useRoute } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable, type Sort } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { filterHref, type Filters, termOf } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { MoreChip } from '../../ui/MoreChip';
import { useListFilter } from '../../ui/listFilter';
import { fromAddress, readListText, toAddress } from '../../ui/listTools';
import { SEARCH_FORMS, SearchField } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { included, listPrices, type Price, rateSpan } from '../registry/price';
import { specOf } from '../registry/registry';
import { changeText, dayText, identityHref, notBuilt, retryable, subjectText } from './catalog';
import { orderHref, orderOf, sortOf } from './listOrder';
import type { CatalogDiff, CatalogModel, CatalogModelList, ListingList } from './types';

const PATH = '/admin/v1/catalog/models';
const PAGE = 50;
const WEEK_TITLE = 'Changed this week';
// CHANGED is the filter's parameter in the address and WEEK_VALUE its one value: #/catalog?changed=week.
const CHANGED = 'changed';
const WEEK_VALUE = 'week';
const SHOWN = 6; // lines of the week's changes before "and N more"
const WEEK = 7 * 86400 * 1000;
const STATUSES = ['ga', 'preview', 'deprecated', 'retired'];
// FIELDS are what the server filters by, each by one exact value. A field's key is its parameter in the address:
// an identity's Facts and the Families page link here with family. A status reads as the app's one status
// vocabulary words it (ui/status.ts): ga is "Available".
const FIELDS: FilterField[] = [
  { key: 'lab', label: 'Lab' },
  { key: 'family', label: 'Family' },
  { key: 'provider', label: 'Provider' },
  { key: 'status', label: 'Status', values: STATUSES, words: Object.fromEntries(STATUSES.map((s) => [s, statusOf(s).word])) },
];
// What a typed term the server cannot hold is answered with: it takes no "is not", no prefix and no second value.
const ONE_VALUE = 'The catalog filters by one exact value, such as lab:acme.';
// So the search help names the one form of typed filter this server takes.
const HELP = [SEARCH_FORMS.exact];

// StatusText is a catalog status as the app's one status mark with its word beside it, and the status as stored on
// hover; the dash every empty value shows with none. It uses the kit's mark only: a model's page draws it too,
// through Facts.
export function StatusText({ status }: { status?: string }) {
  return status ? <StatusMark value={status} word size={14} title={status} /> : <span className="none">{NONE}</span>;
}

// useWeek reads the catalog diff of the last seven days.
function useWeek() {
  // Once per mount: a new time on each render would be a new query, and useApi would ask forever.
  const [since] = useState(() => new Date(Date.now() - WEEK).toISOString());
  return useApi<CatalogDiff>('/admin/v1/catalog/diff', { since, limit: 500 });
}
type Week = ReturnType<typeof useWeek>;

const changesOf = (week: Week) => week.data?.changes ?? [];
const howMany = (n: number) => `${count(n)} ${n === 1 ? 'change' : 'changes'}`;
const weekError = (error: unknown) => (
  <span className="field-err" role="alert">{error instanceof ApiError ? error.message : 'Something went wrong.'}</span>
);

// WeekLines are the week's changes, one a line, the first six: an identity's line is a link to its page.
function WeekLines({ changes }: { changes: CatalogDiff['changes'] }) {
  return (
    <>
      <ul className="ct-lines">
        {changes.slice(0, SHOWN).map((c, i) => {
          const { identity } = subjectText(c.subject);
          const text = changeText(c);
          return <li key={i}>{identity ? <a className="ent" href={identityHref(identity)}>{text}</a> : text}</li>;
        })}
      </ul>
      {changes.length > SHOWN && <p className="ct-note">and {changes.length - SHOWN} more</p>}
    </>
  );
}

// WeekToggle is the week's changes as a filter in the toolbar: a chip that is on or off, with how many changes the
// week holds after its words. It is no button of the kit's, so the toolbar places it with the page's quick filters,
// before the search. While the diff is read, and on a server without the diff route, it is not drawn.
function WeekToggle({ week, on, onToggle }: { week: Week; on: boolean; onToggle(): void }) {
  const n = changesOf(week).length;
  return (
    <button type="button" className={on ? 'ct-chg on' : 'ct-chg'} aria-pressed={on} aria-label={n ? `${WEEK_TITLE}, ${howMany(n)}` : WEEK_TITLE}
      title={on ? 'Show every identity' : 'Show only the identities that changed this week'} onClick={onToggle}>
      {WEEK_TITLE}
      {n > 0 && <span className="ct-chg-n">{count(n)}</span>}
    </button>
  );
}

// WeekPanel is the lines under the toolbar while the filter is on: what changed, or that nothing did, or why the
// diff was not read.
function WeekPanel({ week }: { week: Week }) {
  const changes = changesOf(week);
  return (
    <section className="ct-week" aria-label={WEEK_TITLE}>
      {week.error ? weekError(week.error) : changes.length ? <WeekLines changes={changes} /> : 'Nothing changed in the catalog this week.'}
    </section>
  );
}

// The list's columns, a constant so useColumns gets the same array on every render. The status is the mark first
// in the row, its word the mark's name; two statuses share the amber mark, so a row that is not Available also
// says which in a chip after its identity, outside the row's link. The identity is the row's link, in the code
// font, cut by the table when it is long. A phone row is the mark, the identity and the release date, then the
// family and the context window. The family is the chip a model's own page draws for it (its icon, the name in the
// code font), a link to the catalog filtered by it; the release date is written as the app writes a date, the stored day in
// its hover.
const COLUMNS: Column<CatalogModel>[] = [
  // The icon column is as narrow as its icon, so its header is for a screen reader (the kit's sr) and the columns menu.
  { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
    cell: (m) => <StatusMark value={m.status} /> },
  { key: 'id', header: 'Identity', hideable: false, mono: true, cell: (m) => m.id,
    // ct-word: the status is a word, so it leaves the column's code font.
    after: (m) => (m.status && m.status !== 'ga' ? <Chip size="sm" className="ct-word">{statusOf(m.status).word}</Chip> : null) },
  // Under 1280px the identity's page says when it was released and its context, and under 1152px its family too
  // (the identity's own name starts with it), so the list does not scroll sideways (Column.from).
  { key: 'family', header: 'Family', phone: 'line', phoneLabel: false, from: 1152,
    cell: (m) => (m.family
      ? <Chip outline mono size="sm" icon="book" href={filterHref('catalog', { family: m.family })} aria-label={`Catalog family ${m.family}`}>{m.family}</Chip>
      : null) },
  { key: 'released', header: 'Released', phone: 'end', from: 1280,
    cell: (m) => (m.release_date ? <span className="ct-day" title={m.release_date}>{dayText(m.release_date)}</span> : null) },
  { key: 'context', header: 'Context', align: 'right', phone: 'line', phoneLabel: true, from: 1280,
    cell: (m) => (m.context_window ? tokens(m.context_window) : null) },
];

// Own is what the project has of one identity: its vendors whose own list holds the identity now, by name, and its
// models whose catalog is the identity.
interface Own { vendors: string[]; models: ApiObject[] }
const NOTHING: Own = { vendors: [], models: [] };
const MATCHED = { matched: 'true' };
const PRICE_HELP = "What your model of this identity bills per 1M tokens. Each vendor's own price is on the identity's page.";

// useOwn reads what the project has of every identity, in three requests for the whole list: the vendors' matched
// listings, the project's vendors (a deleted vendor's listings stay on the server, so a listing counts only while
// its vendor is still one of the project's) and its models. A read that fails leaves its cells empty: the catalog
// itself is whole without them.
function useOwn(): (id: string) => Own {
  const listings = useApi<ListingList>('/admin/v1/catalog/listings', MATCHED);
  const vendors = useObjects('vendor').data;
  const models = useObjects('model').data;
  return useMemo(() => {
    const own = new Map<string, Own>();
    const of = (id: string) => own.get(id) ?? own.set(id, { vendors: [], models: [] }).get(id)!;
    const project = new Set((vendors ?? []).map((o) => o.name));
    for (const l of listings.data?.listings ?? []) {
      if (l.model_id && !l.gone_since && project.has(l.vendor) && !of(l.model_id).vendors.includes(l.vendor)) of(l.model_id).vendors.push(l.vendor);
    }
    for (const o of models ?? []) {
      const id = specOf<ModelSpec>(o).catalog;
      if (id) of(id).models.push(o);
    }
    for (const o of own.values()) {
      o.vendors.sort();
      o.models.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    }
    return (id: string) => own.get(id) ?? NOTHING;
  }, [listings.data, vendors, models]);
}

const IN = (p: Price) => [p.input];
const OUT = (p: Price) => [p.output];

// NAMED is how many vendors or models a row names: the rest are a count that names them in its tooltip, as the
// vendor list counts a vendor's privacy claims, so the row fits a 1280px window however many of them an identity
// has. The identity's page has every offer and every model.
const NAMED = 2;

// tags are a row's records of one kind: the kit's tag for each of the first NAMED, a link, then the kit's count of
// the rest.
function tags(kind: 'vendor' | 'model', names: string[]) {
  if (!names.length) return null;
  const rest = names.slice(NAMED);
  return (
    <span className="ct-tags">
      {names.slice(0, NAMED).map((n) => <EntityLink key={n} kind={kind} name={n} variant="tag" />)}
      <MoreChip hidden={rest} noun={[kind, `${kind}s`]} />
    </span>
  );
}

// ownColumns are the columns of what the project has, between the family and the release date. A vendor and a
// model are the kit's tags for their kinds, each a link, as the Models list draws a route's vendors and every list
// a model. The price is the project's model's own, as the Models list writes it (rounded to the cent, a range when
// two models of the identity bill differently): a plain number at the right. An identity the project has no model
// of has no price here: its offers, a price for each vendor, are on its page. A phone row keeps the model on its
// second line and leaves the vendors and the price to the identity's page.
function ownColumns(own: (id: string) => Own): Column<CatalogModel>[] {
  const rate = (m: CatalogModel, pick: (p: Price) => (number | undefined)[]) =>
    rateSpan(own(m.id).models.flatMap((o) => listPrices(specOf<ModelSpec>(o)).prices).filter((p) => !included(p)), pick) ?? null;
  return [
    { key: 'vendors', header: 'Vendors', phone: 'hide', help: 'The vendors of this project whose own list has the identity now.',
      cell: (m) => tags('vendor', own(m.id).vendors) },
    { key: 'model', header: 'Your model', phone: 'line', phoneLabel: false,
      cell: (m) => tags('model', own(m.id).models.map((o) => o.name)) },
    { key: 'in', header: 'In, per 1M', align: 'right', phone: 'hide', help: PRICE_HELP, cell: (m) => rate(m, IN) },
    { key: 'out', header: 'Out, per 1M', align: 'right', phone: 'hide', cell: (m) => rate(m, OUT) },
  ];
}

// withOwn puts the project's columns after the family.
function withOwn(columns: Column<CatalogModel>[], own: (id: string) => Own): Column<CatalogModel>[] {
  const at = columns.findIndex((c) => c.key === 'family') + 1;
  return [...columns.slice(0, at), ...ownColumns(own), ...columns.slice(at)];
}

// The columns a person can sort by, once the whole list is loaded: the newest release and the largest context
// first on the first press. A row with no value sorts as the oldest and the smallest.
const SORTS = ['released', 'context'];
const SORTED: Column<CatalogModel>[] = COLUMNS.map((c): Column<CatalogModel> => {
  if (c.key === 'released') {
    return { ...c, sortFirst: 'desc', sort: (a, b) => ((a.release_date ?? '') < (b.release_date ?? '') ? -1 : (a.release_date ?? '') > (b.release_date ?? '') ? 1 : 0) };
  }
  if (c.key === 'context') return { ...c, sortFirst: 'desc', sort: (a, b) => (a.context_window ?? 0) - (b.context_window ?? 0) };
  return c;
});
// SERVER is the order the server sends, the list's first: no order in the address, and no column to sort by.
const SERVER: Sort = { key: '', dir: 'asc' };
// The order is no part of the filter: it stays through a change of the filter and through Clear filters.
const KEEP = { keep: ['order'] };

interface More { key: string; models: CatalogModel[]; next: string; error?: unknown }

export function CatalogList() {
  // The filter lives in the address: one exact value per field under its key, the free text under q.
  const list = useListFilter('catalog', FIELDS, KEEP);
  const { query } = useRoute();
  const { filters, q } = list;
  const ask: Query = { ...(q ? { q } : {}), ...filters, limit: PAGE };
  const key = JSON.stringify(ask);
  const first = useApi<CatalogModelList>(PATH, ask);
  const [more, setMore] = useState<More | null>(null);
  const [busy, setBusy] = useState(false);
  const [density, setDensity] = useDensity('catalog');
  const week = useWeek();
  // The week's filter: nothing while the diff is read or on a server without it. The address asks for it
  // (changed=week); it narrows the rows once the diff is here, and a diff that was not read narrows nothing.
  const hasWeek = !week.loading && !notBuilt(week.error);
  const asked = query.get(CHANGED) === WEEK_VALUE;
  const changedOn = asked && hasWeek && week.data !== undefined;
  // The identities the week's changes name: a change of an offer names no identity, and is in the lines alone.
  const changed = useMemo(
    () => new Set((week.data?.changes ?? []).map((c) => subjectText(c.subject).identity).filter((id): id is string => id !== undefined)),
    [week.data],
  );

  // The pages Load more added, while the search they belong to is the current one.
  const added = more?.key === key ? more : null;
  const loaded = [...(first.data?.models ?? []), ...(added?.models ?? [])];
  // The server filters by its fields and the text; the week's filter is the browser's, over the pages loaded.
  const models = changedOn ? loaded.filter((m) => changed.has(m.id)) : loaded;
  const next = added ? added.next : (first.data?.next_cursor ?? '');
  // The headers sort once every identity of the filter is here; until then the rows keep the server's order,
  // whatever the address asks for.
  const whole = first.data !== undefined && next === '';
  const own = useOwn();
  // The same array until the list is whole or the project's data changes, as useColumns asks.
  const columns = useMemo(() => withOwn(whole ? SORTED : COLUMNS, own), [whole, own]);
  const cols = useColumns('catalog', columns);
  const sort = whole ? sortOf(query.get('order'), SORTS, SERVER) : SERVER;

  // The search field holds the text being typed. The address, and with it the request, changes when the text is
  // settled (Enter, or the focus leaving the field), not on every keystroke. When the address changes under the
  // field (Back, a link, Clear filters) the field follows it.
  const [typed, setTyped] = useState(q);
  const [seen, setSeen] = useState(q);
  const [refused, setRefused] = useState<string>();
  if (seen !== q) {
    setSeen(q);
    setTyped(q);
    setRefused(undefined);
  }
  // The fields' values as the filter builder reads them: "lab:acme status:ga".
  const terms = fromAddress(filters, '', FIELDS);
  // go writes the filter into the address, a step of the history: the fields, the text and whether the week's
  // filter is on, which stays through a change of the others. The order stays too, as it does through a clear.
  const go = (f: Filters, text: string, weekOn = asked) =>
    navigate(filterHref('catalog', { order: query.get('order') ?? '', ...f, q: text, [CHANGED]: weekOn ? WEEK_VALUE : '' }));
  // commit settles the typed text. A key:value word of a field joins the address as that field's value, where the
  // builder shows it as a chip, and leaves the search field; the other words are q. A term its field refuses, or
  // one the server cannot hold, is said under the field and changes nothing.
  const commit = (text: string) => {
    const read = readListText(text, FIELDS);
    const loose = read.terms.some((t) => t.negate || t.op !== 'eq' || t.values.length !== 1 || t.values[0] === '')
      || new Set(read.terms.map((t) => t.key)).size < read.terms.length;
    if (read.errors.length || loose) {
      setRefused(read.errors.length ? read.errors.join(' ') : ONE_VALUE);
      return;
    }
    const to = toAddress(read.terms.map(termOf).join(' '), read.search, FIELDS);
    setTyped(to.q);
    if (to.q !== q || read.terms.length) go({ ...filters, ...to.filters }, to.q);
  };

  const loadMore = async () => {
    setBusy(true);
    const have = added?.models ?? [];
    try {
      const l = await api.get<CatalogModelList>(PATH, { ...ask, cursor: next });
      setMore({ key, models: [...have, ...(l.models ?? [])], next: l.next_cursor ?? '' });
    } catch (error) {
      setMore({ key, models: have, next, error });
    } finally {
      setBusy(false);
    }
  };
  // The first page asks again only when that can help; a later page that failed is asked for again as it was.
  const again = () => {
    setMore(null);
    first.reload();
  };
  const retry = first.error === undefined ? () => void loadMore() : retryable(first.error) ? again : undefined;

  return (
    <>
      <SectionHeader tab="catalog" />
      {/* The week's filter is no chip of the builder's, so the page counts it for a phone's Filters button and
          clears it with the rest. */}
      <Toolbar label="Identities" filters={asked && hasWeek ? 1 : 0} onClear={() => navigate(list.clear)}
        canClear={list.filtering || (asked && hasWeek)}
        end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        {hasWeek && <WeekToggle week={week} on={asked} onToggle={() => go(filters, q, !asked)} />}
        <SearchField placeholder="Search the catalog" value={typed} error={refused} onCommit={commit} help={HELP}
          onChange={(text) => {
            setTyped(text);
            setRefused(undefined);
          }} />
        <FilterBuilder fields={FIELDS} value={terms}
          onChange={(text) => {
            const to = toAddress(text, q, FIELDS);
            go(to.filters, to.q);
          }} />
      </Toolbar>
      {/* The lines are under the toolbar while the filter is on. A diff that was not read says so without a press. */}
      {hasWeek && (asked || week.error !== undefined) && <WeekPanel week={week} />}
      <ListBody label="Identities" className="ct-list" noun={['identity', 'identities']} density={density}
        loading={(first.loading && !first.data) || (asked && week.loading)}
        error={first.error ?? added?.error} onRetry={retry}
        count={models.length} filtered={list.filtering || changedOn} onClear={() => navigate(list.clear)}
        empty={{
          icon: 'book', title: 'The catalog is empty',
          body: 'The catalog fills when bobr checks its sources, and someone with the change role can check them now.',
          action: <Button href={href('upstream')}>Open Upstream changes</Button>,
        }}
        onMore={next ? () => void loadMore() : undefined} busy={busy}>
        {/* A header press is a step of the history, as on the Traces list: Back undoes the sort. */}
        <DataTable label="Identities" rows={models} columns={cols.columns} rowKey={(m) => m.id} stickyHeader density={density}
          rowHref={(m) => identityHref(m.id)} sort={sort} onSort={(to) => navigate(orderHref(window.location.hash, orderOf(to, SERVER)))} />
      </ListBody>
    </>
  );
}
