// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The sessions page, #/traces/sessions: the sessions of a time range, a table row each (two lines on a
// phone) that opens the session. It is built as the trace list is (TraceList.tsx), without a peek: the
// Toolbar (range, scope, search, Add filter, then columns and row height) sits above the ListBody, which
// holds the DataTable. The range or the dates and the filter text, q, live in the address.
//
// The filter is one text. The server reads four keys of a session (user, environment, tag, cost) and nothing
// of a user, and neither route searches: the terms the server reads go to it as q, and the rest is read off the
// rows in the browser (ui/listTools.ts), the search's plain words in a row's ids. The routes are paged, so
// while the browser filters, the page loads the pages that are left, and nothing is passed over. useScopeList
// is that, for this page and the users page; the table, the status mark, the chips and the empty state serve
// both too.
import { type ReactElement, type ReactNode, useEffect, useRef, useState } from 'react';
import { ApiError, type Query } from '../../api/client';
import { ago, count, utcStamp } from '../../lib/format';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip, CostChip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { splitTerms, termOf, withTerm } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { countText, filterRows, type ListField, readListText } from '../../ui/listTools';
import { RangeChip } from '../../ui/RangeChip';
import { SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { SESSION_FIELDS } from './filterKeys';
import { ALL_TIME, at, counted, PAGE, RANGE_OPTIONS, rangeSince, rangeView, type SessionSummary, timeOf, usePaged } from './list';
import { ScopeSwitch, useNow } from './TraceList';

type Kind = 'sessions' | 'users';
// ScopePlace is a sessions or users list's address: its range or its dates, and its filter text.
export interface ScopePlace { range?: string; since?: string; until?: string; q?: string }

// rangeOf is a page's range from its address: one of RANGE_OPTIONS, else 24 hours.
export const rangeOf = (query: URLSearchParams) => RANGE_OPTIONS.find((r) => r.value === query.get('range'))?.value ?? '24h';
// rangeLabel is a range as the chip says it: "Last 24 hours".
export const rangeLabel = (range: string) => RANGE_OPTIONS.find((r) => r.value === range)?.label ?? RANGE_OPTIONS[1].label;

// scopeHref is a sessions or users list's address: its dates, else its range (24 hours is written as nothing),
// and its filter.
export function scopeHref(kind: Kind, p: ScopePlace): string {
  const dated = !!(p.since || p.until);
  const parts = [
    !dated && p.range && p.range !== '24h' ? `range=${p.range}` : '', p.since ? `since=${encodeURIComponent(p.since)}` : '',
    p.until ? `until=${encodeURIComponent(p.until)}` : '', p.q ? `q=${encodeURIComponent(p.q)}` : '',
  ].filter(Boolean);
  return `#/traces/${kind}${parts.length ? `?${parts.join('&')}` : ''}`;
}

// placeOf reads the address. A since or until Date.parse cannot read is left out, as the trace list leaves it.
const placeOf = (query: URLSearchParams): ScopePlace =>
  ({ range: rangeOf(query), since: timeOf(query, 'since'), until: timeOf(query, 'until'), q: query.get('q')?.trim() || undefined });

// ErrorsMark is a session's or a user's status: failing once one of its traces or calls failed. A row shows
// the mark alone; a page's header shows it with its words (word).
export function ErrorsMark({ errors, word }: { errors: number; word?: boolean }): ReactElement {
  const label = errors > 0 ? countText(errors, errors, 'errors') : 'No errors';
  return <StatusMark value={errors > 0 ? 'error' : 'ok'} label={label} word={word} />;
}

// errorsCell is an errors total as the lists' chips are: a red chip above zero, a plain one for none.
export const errorsCell = (n: number): ReactNode => <Chip tone={n > 0 ? 'fail' : 'neutral'}>{count(n)}</Chip>;

// emptyOf is what a list with no session or user in its range says: what one is, and one way on (the
// longest range, from there all time, and from there every trace). place is the address, for a list on dates.
export function emptyOf(kind: Kind, range: string, place?: ScopePlace): ListEmpty {
  const view = rangeView({ range, since: place?.since, until: place?.until });
  const all = !view.dated && view.value === ALL_TIME;
  // The header has no filled button on these pages: the state's one action is the filled one.
  const on = all ? <Button variant="primary" href="#/traces">See all traces</Button>
    : !view.dated && view.value === '30d' ? <Button variant="primary" href={scopeHref(kind, { range: ALL_TIME })}>Show all time</Button>
      : <Button variant="primary" href={scopeHref(kind, { range: '30d' })}>Show the last 30 days</Button>;
  return {
    icon: kind === 'sessions' ? 'hist' : 'users',
    title: all ? `No ${kind} yet` : view.dated ? `No ${kind} in this range` : `No ${kind} in the ${view.label.toLowerCase()}`,
    body: kind === 'sessions' ? 'A session is every trace and call sent with the same session id.' : 'A user is every trace sent with the same user id.',
    action: on,
  };
}

// A typed word that names one of the list's keys is a filter being typed: it waits for the commit.
const keyed = (word: string, fields: FilterField[]) => fields.some((f) => word.replace(/^-/, '').startsWith(`${f.key}:`));

// useScopeList is the sessions or the users list of an address: its range, its rows and what its toolbar and
// its ListBody take. fields are the keys Add filter offers; the ones among local are read off a row in the
// browser, and the others are sent to the server as q. text is what the search's plain words look in.
// The search field applies its plain words as they are typed, in place of the address; Enter or leaving the
// field settles them as one step of the history, and a key:value typed there joins the filter then.
export function useScopeList<T>(kind: Kind, query: URLSearchParams, o: {
  path: string; fields: FilterField[]; local: ListField<T>[]; text(row: T): (string | undefined)[];
}) {
  const place = placeOf(query);
  const range = rangeView(place);
  const read = readListText(place.q ?? '', o.fields, 'address');
  const isLocal = (key: string) => o.local.some((f) => f.key === key);
  const sent = read.terms.filter((t) => !isLocal(t.key)).map(termOf).join(' ');
  const here = read.terms.filter((t) => isLocal(t.key));
  const terms = read.terms.map(termOf).join(' ');
  // What the server is asked: the clock moves only with it, so typing in the search asks nothing new.
  const now = useNow(scopeHref(kind, { ...place, q: sent }));
  const window: Query = range.dated ? { since: place.since, until: place.until } : { since: rangeSince(place.range ?? null, now) };
  const list = usePaged<T>(o.path, { q: sent || undefined, ...window, limit: PAGE }, kind);
  // A filter the server refuses (400) is said in the list's place, with the chips still in the toolbar: the
  // rows on screen answered another filter, so they go.
  const refused = list.error instanceof ApiError && list.error.status === 400;
  const inBrowser = here.length > 0 || read.words.length > 0;
  const rows = refused ? [] : filterRows(list.rows, { terms: here, words: read.words }, o.local, o.text);
  // The browser filters the rows that are loaded: with pages left, it loads them, so no row is passed over.
  const { next, loading, error, more } = list;
  const rest = inBrowser && !!next && error === undefined;
  useEffect(() => {
    if (rest && !loading) more();
    // more is new on every draw; the page it loads is named by next.
  }, [rest, loading, next]);

  const hrefOf = (p: ScopePlace) => scopeHref(kind, { ...place, ...p });
  const go = (p: ScopePlace) => navigate(hrefOf(p));

  // The search field: its text follows the address when that changes under it (Back, a link, Clear filters).
  const [typed, setTyped] = useState(read.search);
  const [seen, setSeen] = useState(read.search);
  const [bad, setBad] = useState<string>();
  if (seen !== read.search) {
    setSeen(read.search);
    if (splitTerms(typed).filter((w) => !keyed(w, o.fields)).join(' ') !== read.search) {
      setTyped(read.search);
      setBad(undefined);
    }
  }
  // typing is the address the typing started from, and the one it left: a commit puts the first back in its
  // entry and adds the settled search after it, so one Back undoes one search.
  const typing = useRef<{ from: string; at: string } | undefined>(undefined);
  const write = (q: string, commit: boolean) => {
    const at = hrefOf({});
    const to = hrefOf({ q: q || undefined });
    const from = typing.current?.at === at ? typing.current.from : undefined;
    typing.current = undefined;
    if (!commit) {
      if (to === at) return;
      typing.current = { from: from ?? at, at: to };
      replaceHash(to);
    } else if (from !== undefined && from !== to) {
      replaceHash(from);
      navigate(to);
    } else if (to !== at) {
      if (from === undefined) navigate(to);
      else replaceHash(to);
    }
  };
  const search = {
    value: typed,
    error: bad ?? (typed.trim() === read.search && read.errors.length ? read.errors.join(' ') : undefined),
    onChange: (value: string) => {
      setTyped(value);
      setBad(undefined);
      write([terms, splitTerms(value).filter((w) => !keyed(w, o.fields)).join(' ')].filter(Boolean).join(' '), false);
    },
    onCommit: (value: string) => {
      const now = readListText(value, o.fields);
      if (now.errors.length) return setBad(now.errors.join(' '));
      // The typed terms are chips from here on; the plain words stay in the field.
      if (now.terms.length) setTyped(now.search);
      write([now.terms.reduce((q, t) => withTerm(q, t), terms), now.search].filter(Boolean).join(' '), true);
    },
  };

  const [one, many] = kind === 'sessions' ? ['session', 'sessions'] : ['user', 'users'];
  return {
    place, range, now, rows, list, refused, go,
    chip: {
      value: range.value, options: range.options,
      onCustom: (since: string, until: string) => go({ range: undefined, since, until }),
      onChange: (r: string) => { if (r !== 'dates') go({ range: r, since: undefined, until: undefined }); },
    },
    search,
    // The terms are the builder's chips; the plain words stay in the search field.
    builder: { fields: o.fields, value: terms, onChange: (next: string) => go({ q: [next.trim(), read.search].filter(Boolean).join(' ') || undefined }) },
    body: {
      // While the pages that are left load for a filter that matched none so far, the list waits.
      loading: (list.loading && !list.rows.length) || (rest && !rows.length),
      error: list.error, onRetry: list.retry, errorTitle: refused ? 'This filter was refused' : undefined,
      count: rows.length, total: inBrowser && !next ? list.rows.length : undefined, noun: counted(one, many, range.tail),
      // "Clear filters" takes the search and the filters away, and leaves the range.
      filtered: !!place.q, onClear: () => go({ q: undefined }),
      empty: emptyOf(kind, place.range ?? '24h', place),
      // The API gives no total: while more pages wait, the kit counts the rows loaded and this says of what.
      footer: next ? `of the ${many} ${range.tail}`.trim() : undefined, moreLabel: `Load ${count(PAGE)} more`,
      onMore: next ? list.more : undefined, busy: list.loading,
    },
  };
}

// What the sessions list's filter reads in the browser: nothing, the server reads all four keys.
const NO_LOCAL: ListField<SessionSummary>[] = [];
const sessionText = (s: SessionSummary) => [s.session_id, s.user_id];
// What the search field's help says of a list whose search is plain words.
export const SCOPE_HELP = 'Plain words look in the ids on the rows that are loaded.';

export function sessionColumns(now: Date): Column<SessionSummary>[] {
  return [
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (s) => <ErrorsMark errors={s.errors} /> },
    // The title: an id, so in the code font. rowHref makes it the link.
    { key: 'session', header: 'Session', mono: true, hideable: false, cell: (s) => s.session_id },
    { key: 'user', header: 'User', phone: 'hide', cell: (s) => (s.user_id ? <EntityLink kind="user" name={s.user_id} mono /> : null) },
    { key: 'first', header: 'First (UTC)', label: 'First', phone: 'hide', cell: (s) => utcStamp(s.first_at) },
    { key: 'last', header: 'Last', phone: 'end', cell: (s) => <span className="tl-muted" title={at(s.last_at)}>{ago(s.last_at, now)}</span> },
    // Totals over the session: plain right-aligned numbers, named on a phone ("Traces 2"); the cost and the
    // errors are chips, as the trace and call lists draw a row's measures.
    { key: 'traces', header: 'Traces', align: 'right', phone: 'line', phoneLabel: true, cell: (s) => count(s.traces) },
    { key: 'calls', header: 'Calls', align: 'right', phone: 'line', phoneLabel: true, cell: (s) => count(s.calls) },
    { key: 'cost', header: 'Cost', phone: 'line', phoneLabel: false, cell: (s) => <CostChip usd={s.cost_usd} /> },
    { key: 'errors', header: 'Errors', phone: 'line', phoneLabel: true, cell: (s) => errorsCell(s.errors) },
  ];
}

// SessionTable is the sessions table, here and on a user's page. A later page may repeat a session, so a
// row is keyed by its place, not its id.
export function SessionTable({ rows, columns, density, stickyHeader, empty }: {
  rows: SessionSummary[]; columns: Column<SessionSummary>[]; density?: 'comfortable' | 'compact'; stickyHeader?: boolean; empty?: ReactNode;
}): ReactElement {
  return (
    <DataTable label="Sessions" rows={rows} columns={columns} rowKey={(s) => String(rows.indexOf(s))}
      rowHref={(s) => href('traces', 'sessions', s.session_id)} density={density} stickyHeader={stickyHeader} empty={empty} />
  );
}

export function Sessions({ query }: { query: URLSearchParams }): ReactElement {
  const l = useScopeList<SessionSummary>('sessions', query, { path: '/admin/v1/sessions', fields: SESSION_FIELDS, local: NO_LOCAL, text: sessionText });
  const [density, setDensity] = useDensity('traces-sessions');
  const cols = useColumns('traces-sessions', sessionColumns(l.now));
  return (
    <div className="tl">
      <SectionHeader tab="traces" />
      <Toolbar label="Sessions" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <RangeChip label="Time range" {...l.chip} />
        <ScopeSwitch value="sessions" />
        <SearchField {...l.search} placeholder="Search sessions" help={SCOPE_HELP} />
        <FilterBuilder label="Add filter" {...l.builder} />
      </Toolbar>
      <ListBody label="Sessions" density={density} {...l.body}>
        <SessionTable rows={l.rows} columns={cols.columns} density={density} stickyHeader />
      </ListBody>
    </div>
  );
}
