// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The catalog list, #/catalog, built the way the Traces list is (screens/traces/TraceList.tsx): the section header,
// one toolbar (the catalog's scope, the search, Add filter, then columns and row height) and the list's body with
// the table. The server filters the list and pages it by cursor, fifty identities at a time, so the address is the
// state: each field's value under its key, the free text under q and the order under order. What changed in the
// last week is one line above the toolbar that unfolds.
//
// The server orders the list and takes no order of a person's choosing, so Released and Context sort in the
// browser, once the whole list is here (no page left to load): a sort of the fifty rows of one page would put
// the newest of them first, not the newest of the catalog.
import { useState } from 'react';
import { api, ApiError, type Query } from '../../api/client';
import { count, NONE, tokens } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate, useRoute } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable, type Sort } from '../../ui/DataTable';
import { filterHref, termOf } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Section } from '../../ui/form';
import { Button, Segmented } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { useListFilter } from '../../ui/listFilter';
import { fromAddress, readListText, toAddress } from '../../ui/listTools';
import { SEARCH_FORMS, SearchField } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { CATALOG_TABS, changeText, dayText, identityHref, notBuilt, retryable, subjectText } from './catalog';
import { orderHref, orderOf, sortOf } from './listOrder';
import type { CatalogDiff, CatalogModel, CatalogModelList } from './types';

const PATH = '/admin/v1/catalog/models';
const PAGE = 50;
const WEEK_TITLE = 'Changed since last week';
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

// WeekChanges is the catalog diff of the last seven days: one line above the toolbar, the kit's folding section,
// which unfolds into the changes, so the list under it keeps its height; closed, a chip says how many there are.
// A week with no change, and a diff that could not be read, say so on the line. A server without the diff route
// shows nothing.
function WeekChanges() {
  // Once per mount: a new time on each render would be a new query, and useApi would ask forever.
  const [since] = useState(() => new Date(Date.now() - WEEK).toISOString());
  const diff = useApi<CatalogDiff>('/admin/v1/catalog/diff', { since, limit: 500 });
  if (diff.loading || notBuilt(diff.error)) return null;
  const changes = diff.data?.changes ?? [];
  if (diff.error || !changes.length) {
    return (
      <section className="ct-week" aria-label={WEEK_TITLE}>
        <div className="ct-week-h">
          <span className="ct-week-t">{WEEK_TITLE}</span>
          {diff.error
            ? <span className="field-err" role="alert">{diff.error instanceof ApiError ? diff.error.message : 'Something went wrong.'}</span>
            : 'Nothing changed in the catalog this week.'}
        </div>
      </section>
    );
  }
  return (
    <div className="ct-week">
      <Section fold defaultOpen={false} title={WEEK_TITLE} foldNote={`${count(changes.length)} ${changes.length === 1 ? 'change' : 'changes'}`}>
        <ul className="ct-lines">
          {changes.slice(0, SHOWN).map((c, i) => {
            const { identity } = subjectText(c.subject);
            const text = changeText(c);
            return <li key={i}>{identity ? <a className="ent" href={identityHref(identity)}>{text}</a> : text}</li>;
          })}
        </ul>
        {changes.length > SHOWN && <p className="ct-note">and {changes.length - SHOWN} more</p>}
      </Section>
    </div>
  );
}

// The list's columns, a constant so useColumns gets the same array on every render. The status is the mark first
// in the row, its word the mark's name; two statuses share the amber mark, so a row that is not Available also
// says which in a chip after its identity, outside the row's link. The identity is the row's link, in the code
// font, cut by the table when it is long. A phone row is the mark, the identity and the release date, then the
// family and the context window. The family is a link in the code font to the catalog filtered by it, as the
// Families list draws a catalog family; the release date is written as the app writes a date, the stored day in
// its hover.
const COLUMNS: Column<CatalogModel>[] = [
  // The icon column is as narrow as its icon, so its header is for a screen reader (the kit's sr) and the columns menu.
  { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
    cell: (m) => <StatusMark value={m.status} /> },
  { key: 'id', header: 'Identity', hideable: false, mono: true, cell: (m) => m.id,
    // ct-word: the status is a word, so it leaves the column's code font.
    after: (m) => (m.status && m.status !== 'ga' ? <Chip size="sm" className="ct-word">{statusOf(m.status).word}</Chip> : null) },
  { key: 'family', header: 'Family', phone: 'line', phoneLabel: false,
    cell: (m) => (m.family ? <a className="ent mono" href={filterHref('catalog', { family: m.family })}>{m.family}</a> : null) },
  { key: 'released', header: 'Released', phone: 'end',
    cell: (m) => (m.release_date ? <span title={m.release_date}>{dayText(m.release_date)}</span> : null) },
  { key: 'context', header: 'Context', align: 'right', phone: 'line', phoneLabel: true,
    cell: (m) => (m.context_window ? tokens(m.context_window) : null) },
];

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

  // The pages Load more added, while the search they belong to is the current one.
  const added = more?.key === key ? more : null;
  const models = [...(first.data?.models ?? []), ...(added?.models ?? [])];
  const next = added ? added.next : (first.data?.next_cursor ?? '');
  // The headers sort once every identity of the filter is here; until then the rows keep the server's order,
  // whatever the address asks for.
  const whole = first.data !== undefined && next === '';
  const cols = useColumns('catalog', whole ? SORTED : COLUMNS);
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
    if (to.q !== q || read.terms.length) list.onChange({ ...filters, ...to.filters }, to.q);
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
      <WeekChanges />
      <Toolbar label="Identities" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <Segmented<string> className="pk-hide" label="Catalog" value="catalog" options={CATALOG_TABS}
          onChange={(v) => navigate(CATALOG_TABS.find((t) => t.value === v)!.href)} />
        <SearchField placeholder="Search the catalog" value={typed} error={refused} onCommit={commit} help={HELP}
          onChange={(text) => {
            setTyped(text);
            setRefused(undefined);
          }} />
        <FilterBuilder fields={FIELDS} value={terms}
          onChange={(text) => {
            const to = toAddress(text, q, FIELDS);
            list.onChange(to.filters, to.q);
          }} />
      </Toolbar>
      <ListBody label="Identities" className="ct-list" noun={['identity', 'identities']} density={density}
        loading={first.loading && !first.data}
        error={first.error ?? added?.error} onRetry={retry}
        count={models.length} filtered={list.filtering} onClear={() => navigate(list.clear)}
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
