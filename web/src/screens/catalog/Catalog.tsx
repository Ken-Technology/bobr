// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The catalog list, #/catalog, built the way the Traces list is (screens/traces/TraceList.tsx): the section header,
// one toolbar (the catalog's scope, the search, Add filter, then columns and row height) and the list's body with
// the table. The server filters the list and pages it by cursor, fifty identities at a time, so the address is the
// state: each field's value under its key and the free text under q. What changed in the last week is one line
// above the toolbar that unfolds.
import { type ReactNode, useState } from 'react';
import { api, ApiError, type Query } from '../../api/client';
import { count, tokens } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { filterHref, termOf } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Button, Icon, Segmented } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { useListFilter } from '../../ui/listFilter';
import { fromAddress, readListText, toAddress } from '../../ui/listTools';
import { SEARCH_FORMS, SearchField } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { CATALOG_TABS, changeText, identityHref, notBuilt, retryable, subjectText } from './catalog';
import type { CatalogDiff, CatalogModel, CatalogModelList } from './types';

const PATH = '/admin/v1/catalog/models';
const PAGE = 50;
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
// hover; "-" with none. It uses the kit's mark only: a model's page draws it too, through Facts.
export function StatusText({ status }: { status?: string }) {
  return status ? <StatusMark value={status} word size={14} title={status} /> : <span className="muted">-</span>;
}

// WeekChanges is the catalog diff of the last seven days: one line above the toolbar, which unfolds into the
// changes, so the list under it keeps its height. A server without the diff route shows nothing.
function WeekChanges() {
  // Once per mount: a new time on each render would be a new query, and useApi would ask forever.
  const [since] = useState(() => new Date(Date.now() - WEEK).toISOString());
  const diff = useApi<CatalogDiff>('/admin/v1/catalog/diff', { since, limit: 500 });
  const [open, setOpen] = useState(false);
  if (diff.loading || notBuilt(diff.error)) return null;
  const changes = diff.data?.changes ?? [];
  let line: ReactNode;
  if (diff.error) {
    line = <span className="ct-err">{diff.error instanceof ApiError ? diff.error.message : 'Something went wrong.'}</span>;
  } else if (!changes.length) {
    line = 'Nothing changed in the catalog this week.';
  } else {
    line = (
      <button type="button" className="ct-week-b" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Icon name={open ? 'chev' : 'chevr'} size={12} />
        {count(changes.length)} {changes.length === 1 ? 'change' : 'changes'}
      </button>
    );
  }
  return (
    <section className="ct-week" aria-label="Changed since last week">
      <div className="ct-week-h">
        <span className="ct-week-t">Changed since last week</span>
        {line}
      </div>
      {open && changes.length > 0 && (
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
      )}
    </section>
  );
}

// The list's columns, a constant so useColumns gets the same array on every render. The status is the mark first
// in the row, its word the mark's name; two statuses share the amber mark, so a row that is not Available also
// says which in a chip after its identity, outside the row's link. The identity is the row's link, in the code
// font, cut by the table when it is long. A phone row is the mark, the identity and the release date, then the
// family and the context window.
const COLUMNS: Column<CatalogModel>[] = [
  // The icon column is as narrow as its icon, so its header is for a screen reader (the kit's sr) and the columns menu.
  { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
    cell: (m) => <StatusMark value={m.status} /> },
  { key: 'id', header: 'Identity', hideable: false, mono: true, cell: (m) => m.id,
    // ct-word: the status is a word, so it leaves the column's code font.
    after: (m) => (m.status && m.status !== 'ga' ? <Chip size="sm" className="ct-word">{statusOf(m.status).word}</Chip> : null) },
  { key: 'family', header: 'Family', phone: 'line', phoneLabel: false,
    cell: (m) => (m.family ? <Chip outline mono href={filterHref('catalog', { family: m.family })}>{m.family}</Chip> : null) },
  { key: 'released', header: 'Released', phone: 'end', cell: (m) => m.release_date },
  { key: 'context', header: 'Context', align: 'right', phone: 'line', phoneLabel: true,
    cell: (m) => (m.context_window ? tokens(m.context_window) : null) },
];

interface More { key: string; models: CatalogModel[]; next: string; error?: unknown }

export function CatalogList() {
  // The filter lives in the address: one exact value per field under its key, the free text under q.
  const list = useListFilter('catalog', FIELDS);
  const { filters, q } = list;
  const ask: Query = { ...(q ? { q } : {}), ...filters, limit: PAGE };
  const key = JSON.stringify(ask);
  const first = useApi<CatalogModelList>(PATH, ask);
  const [more, setMore] = useState<More | null>(null);
  const [busy, setBusy] = useState(false);
  const [density, setDensity] = useDensity('catalog');
  const cols = useColumns('catalog', COLUMNS);

  // The pages Load more added, while the search they belong to is the current one.
  const added = more?.key === key ? more : null;
  const models = [...(first.data?.models ?? []), ...(added?.models ?? [])];
  const next = added ? added.next : (first.data?.next_cursor ?? '');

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
      <ListBody label="Identities" noun={['identity', 'identities']} density={density}
        loading={first.loading && !first.data}
        error={first.error ?? added?.error} onRetry={retry}
        count={models.length} filtered={list.filtering} onClear={() => navigate(list.clear)}
        empty={{
          icon: 'book', title: 'The catalog is empty',
          body: 'The catalog fills when bobr checks its sources, and someone with the change role can check them now.',
          action: <Button href={href('upstream')}>Open Upstream changes</Button>,
        }}
        onMore={next ? () => void loadMore() : undefined} busy={busy}>
        <DataTable label="Identities" rows={models} columns={cols.columns} rowKey={(m) => m.id} stickyHeader density={density}
          rowHref={(m) => identityHref(m.id)} />
      </ListBody>
    </>
  );
}
