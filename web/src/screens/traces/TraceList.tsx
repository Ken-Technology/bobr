// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The trace list, #/traces: the trace summaries of a time range, in the server's order, a table row each
// (two lines on a phone) that opens the trace beside the list (TracePeek.tsx). The filter is one text, q; it,
// the range or dates, the order, the open saved view and the open trace with its step live in the address.
//
// It is built the way a list page is built, from the kit's parts and nothing of its own:
//   PeekLayout     holds the toolbar, the list and the open trace. The toolbar goes in its toolbar slot, so
//                  beside an open trace it folds to the search and one line (Toolbar summary).
//   Toolbar        the saved view, the range, the scope, the search, Add filter, then columns and row height.
//   ListBody       the list's skeleton, error, empty and filtered-empty states, its count and Load more.
//   DataTable      the rows: the status mark first, the name, then chips for one trace's measures. Columns say
//                  what stays beside a peek (keep) and where a cell goes on a phone (phone). Beside a peek the
//                  list is the status, the name over the step it failed in, and the time. The mark is the
//                  status the opened trace has (summaryStatus): amber "Recovered" when a step under the trace
//                  failed and the trace went on, red "Error" when it failed itself.
// The address is the state. A change of the list adds a step to the history (go); moving through the open
// trace's neighbours and its steps and typing in the search replace the address, so one Back leaves the peek
// and one Back undoes one search. A search leaves the open trace open; another change of the list closes it.
// The header with sub-tabs, the range switch, the old table, the cards and the paged body still serve the
// sessions and users pages.
import { type ReactElement, type ReactNode, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject, SettingsSpec } from '../../api/types';
import { count, utcStamp, utcTime } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { Chip, CostChip, DurationChip, TokensChip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, EmptyState, ErrorState, Icon, Segmented, Status } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { PeekLayout } from '../../ui/Peek';
import { RangeChip, shortRange } from '../../ui/RangeChip';
import { SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { Toolbar } from '../../ui/Toolbar';
import { ViewPicker, viewWords } from '../../ui/ViewPicker';
import { isPreset, type ViewList } from '../analytics/analytics';
import { hasTextSearch, isSearchTerm, SEARCH_FIELDS, searchFieldOf, searchOf, TEXT_SEARCH, TRACE_FIELDS, withSearch } from './filterKeys';
import { at, dayOf, listHref, listKey, listParams, listQuery, type ListParams, matchHref, orderOf, RANGE_OPTIONS, RANGES, sortOf, summaryStatus,
  type TraceSummary, traceTokens, usePaged, viewParams, viewPath, viewQuery } from './list';
import { TracePeek } from './TracePeek';
import './list.css';

const TABS = [
  { value: 'traces', label: 'All', href: '#/traces' },
  { value: 'sessions', label: 'Sessions', href: '#/traces/sessions' },
  { value: 'users', label: 'Users', href: '#/traces/users' },
];

export function TracesHeader({ tab, actions }: { tab: string; actions?: ReactNode }) {
  return (
    <>
      <SectionHeader tab="traces" actions={actions} />
      <SubTabs label="Traces" value={tab} tabs={TABS} />
    </>
  );
}

// ScopeSwitch is the toolbar's scope: every trace, or the traces grouped by session or by user. Beside an open
// trace it is hidden, as the toolbar's other pickers are.
export function ScopeSwitch({ value }: { value: 'traces' | 'sessions' | 'users' }): ReactElement {
  return (
    <Segmented<string> className="pk-hide" label="Scope" value={value} options={TABS}
      onChange={(v) => navigate(TABS.find((t) => t.value === v)!.href)} />
  );
}

// useNow is the time a page's range ends: it moves only with key, the address, so a re-render asks nothing new.
export function useNow(key: string): Date {
  const clock = useRef<{ key: string; now: Date } | null>(null);
  if (clock.current?.key !== key) clock.current = { key, now: new Date() };
  return clock.current.now;
}

export function RangePick({ value, onChange }: { value: string; onChange(range: string): void }) {
  return <Segmented<string> label="Time range" value={value} options={RANGES} onChange={onChange} />;
}

export function IdLink({ kind, id }: { kind: 'users' | 'sessions'; id?: string }) {
  return id ? <a className="ent mono" href={href('traces', kind, id)}>{id}</a> : null;
}

export const Errors = ({ n }: { n: number }) => (n > 0 ? <Status tone="fail">{count(n)}</Status> : count(n));
export const plural = (n: number, word: string) => `${count(n)} ${word}${n === 1 ? '' : 's'}`;

// Table is a list's table: a column is its header, its cell and an optional class ("r" for a number).
// A row opens to(row); a link in a cell opens its own page instead. Rows are keyed by place, as two can
// open the same page (a call's attempts, a trace a later page repeats) and a row holds no state.
export function Table<T>({ label, rows, to, cols, className = 'tl-wrap' }: {
  label: string; rows: T[]; to(row: T): string; cols: [string, (row: T) => ReactNode, string?][]; className?: string;
}) {
  return (
    <div className={className}>
      <table className="tl-table" aria-label={label}>
        <thead><tr>{cols.map(([h, , c]) => <th key={h} className={c}>{h}</th>)}</tr></thead>
        <tbody>
          {rows.map((row, i) => (
            <tr key={i} onClick={(e) => !(e.target as Element).closest('a') && navigate(to(row))}>
              {cols.map(([h, cell, c]) => <td key={h} className={c}>{cell(row)}</td>)}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// Cards are a list's rows on a phone: each a link to(row) with its head and facts, then the row's own
// links; keyed by place, as Table's rows are.
export function Cards<T>({ label, rows, to, head, facts, links }: {
  label: string; rows: T[]; to(row: T): string; head(row: T): ReactNode; facts(row: T): ReactNode[]; links?(row: T): ReactNode;
}) {
  return (
    <ul className="tl-cards" aria-label={label}>
      {rows.map((row, i) => (
        <li key={i}>
          <a className="tl-card" href={to(row)}>
            <span className="tl-card-h">{head(row)}</span>
            <span className="tl-card-m">{facts(row).map((f, i) => <span key={i}>{f}</span>)}</span>
          </a>
          {links && <span className="tl-card-m">{links(row)}</span>}
        </li>
      ))}
    </ul>
  );
}

// Paged is a paged list's body: a quiet placeholder until the first page, the error when no row is
// shown, empty (with emptyAction under it), or the rows with Load more while the server has more (or
// the error of the last page asked).
export function Paged({ list, empty, emptyAction, children }: {
  list: { rows: unknown[]; next: string; loading: boolean; error?: unknown; more(): void; retry(): void }; empty: string;
  emptyAction?: ReactNode; children: ReactNode;
}) {
  if (list.error && !list.rows.length) return <ErrorState error={list.error} onRetry={list.retry} />;
  if (!list.rows.length) {
    return list.loading ? <div className="tl-wait" aria-busy="true" aria-label="Loading" /> : <EmptyState title={empty} action={emptyAction || undefined} />;
  }
  return (
    <div className="scroll">
      {children}
      {list.error ? <ErrorState className="tl-more" error={list.error} onRetry={list.retry} /> : list.next && (
        <div className="tl-more"><Button size="sm" disabled={list.loading} onClick={list.more}>{list.loading ? 'Loading' : 'Load more'}</Button></div>
      )}
    </div>
  );
}

// Search is the toolbar's search field over the filter text. The field it searches follows the filter: field
// is the one whose term q holds, else the person's pick. What is typed applies 300 ms after the last keystroke
// in place of the address (onApply with commit false), and Enter or leaving the field settles it (commit
// true): the screen then adds the one step to the history. Words that are terms (status:error) join the
// filter and leave the field, which settles them at once; the other words are the field's own term. Picking
// another field moves the term to it.
function Search({ q, field, fields, error, onField, onApply }: {
  q: string; field: string; fields: { value: string; label: string }[]; error?: string;
  onField(field: string): void; onApply(q: string, commit: boolean): void;
}) {
  const shown = searchOf(q, field);
  const [text, setText] = useState(shown);
  const [seen, setSeen] = useState(shown);
  if (seen !== shown) {
    setSeen(shown);
    // The address changed under the field (a saved view, Back, another field's term). Text that reads the
    // same stays as typed: a space at its end is the start of the next word.
    if (text.trim() !== shown) setText(shown);
  }
  const apply = useRef<(commit: boolean) => void>(() => undefined);
  apply.current = (commit) => {
    // Nothing was typed since the address was read: the filter stays as it is written, its terms in their
    // order. A commit still ends the typing.
    if (text.trim() === shown) {
      if (commit) onApply(q, true);
      return;
    }
    const next = withSearch(q, field, text);
    const kept = searchOf(next, field);
    // Typed terms are filters now, not the search: they leave the field, and that is settled.
    if (kept !== text.trim()) setText(kept);
    onApply(next, commit || kept !== text.trim());
  };
  useEffect(() => {
    const t = setTimeout(() => apply.current(false), 300);
    return () => clearTimeout(t);
  }, [text]);
  const pick = (to: string) => {
    onField(to);
    const typed = text.trim();
    // Nothing to move: the field shows what the filter holds for the new pick.
    if (!typed && !shown) return;
    const cleared = withSearch(q, field, '');
    const next = typed ? withSearch(cleared, to, typed) : cleared;
    const kept = searchOf(next, to);
    setSeen(kept);
    setText(kept);
    onApply(next, true);
  };
  return (
    <SearchField value={text} onChange={setText} onCommit={() => apply.current(true)} placeholder="Search traces" fields={fields} field={field}
      onField={pick} error={error} help={SEARCH_HELP} />
  );
}

// What the search field's help adds to the grammar: the keys Add filter does not offer.
const SEARCH_HELP = (
  <>
    Two keys are only typed: <code>type:tool</code> finds the traces with a step of that type, and <code>meta.plan:pro</code> the ones with that
    metadata value.
  </>
);

// What a text term answers while the project keeps no text index. The server's own line names a settings path.
const TEXT_OFF = 'Full-text search is off for this project. An admin can turn it on in Settings.';
// The project's settings say whether its traces' text is indexed.
const SETTINGS = '/admin/v1/objects/settings/project';
// Where the empty list sends a person for a first trace.
const QUICKSTART = 'https://github.com/Ken-Technology/bobr/blob/main/docs/quickstart.md';
// The view the list shows with no saved view open.
const ALL = 'All traces';

// MAX_CHIPS is how many match chips a row shows before "+N".
const MAX_CHIPS = 5;

// Matches are a trace's text matches as chips, "<step> · <side>", each opening the trace at that step. A long
// step name is cut inside its chip; the side that matched stays whole.
function Matches({ t }: { t: TraceSummary }) {
  const all = t.matches ?? [];
  if (!all.length) return null;
  return (
    <span className="tl-matches">
      {all.slice(0, MAX_CHIPS).map((m, i) => {
        const name = m.name || m.span_id || m.call_id;
        return (
          <a key={i} href={matchHref(t.trace_id, m)} aria-label={`open ${name}, ${m.side} matched`} title={`${name} · ${m.side}`}>
            <Chip className="tl-m">
              <span className="tl-m-n">{name}</span>
              <span className="tl-m-s">{' · '}{m.side}</span>
            </Chip>
          </a>
        );
      })}
      {all.length > MAX_CHIPS && <Chip>{`+${all.length - MAX_CHIPS}`}</Chip>}
    </span>
  );
}

// Failed is the step a trace failed in, as a red chip after its name, and under it beside an open trace; "+N"
// when more than one failed. A trace that recovered keeps it: it is why the trace is not a plain success.
function Failed({ steps }: { steps: string[] }) {
  if (!steps.length) return null;
  return (
    <Chip size="sm" tone="fail" className="tl-why" title={`Failed ${steps.length === 1 ? 'step' : 'steps'}: ${steps.join(', ')}`}>
      {steps.length === 1 ? steps[0] : `${steps[0]} +${count(steps.length - 1)}`}
    </Chip>
  );
}

// Started is a trace's start in its column: the time of day, after its date where the rows are not under their
// day. The date is the part that folds beside an open trace.
function Started({ at: iso, dated }: { at: string; dated: boolean }) {
  const time = utcTime(iso, false);
  return (
    <span className="tl-at tl-muted" title={`${utcStamp(iso, true)} UTC`}>
      {dated && <span className="pk-hide">{utcStamp(iso).slice(0, -time.length)}</span>}
      {time}
    </span>
  );
}

export const traceHref = (t: TraceSummary) => href('traces', 't', t.trace_id);
// A trace slower than this draws its duration as slow.
const SLOW_MS = 5000;
// The server orders the list: a sortable column only needs its header to be a button.
const noSort = () => 0;

export function TraceList({ query }: { query: URLSearchParams }): ReactElement {
  const session = useSession();
  const me = session.principal?.name ?? '';
  const canChange = can(session, 'change');
  const p = listParams(query);
  // The list's own part of the address. The trace open beside the list is not part of it, so moving
  // through rows neither moves the range's clock nor asks for the list again.
  const own: ListParams = { ...p, peek: undefined, span: undefined, tab: undefined };
  const now = useNow(listHref(own));
  const list = usePaged<TraceSummary>('/admin/v1/traces', listQuery(query, now), 'traces');
  const [density, setDensity] = useDensity('traces');
  // go changes the list, as a new step of the history. The open view stays in the address: the page then
  // differs from it, and the picker says so. The open trace closes, as its row may be gone.
  const go = (patch: ListParams) => navigate(listHref({ ...own, ...patch }));

  // The saved views of this page, and the open one: a name in both groups is open as the person's own.
  const views = useApi<ViewList>('/admin/v1/views');
  const everyPage = views.data?.views ?? [];
  const saved = everyPage.filter((v) => v.page === 'traces');
  const open = p.view === undefined ? undefined : saved.find((v) => v.name === p.view && v.owner === me) ?? saved.find((v) => v.name === p.view && v.owner === '');
  // A name in the address that no saved view of this page has (a link to a deleted view, a mistyped one) is
  // not an open view: the page shows the default one, and the address loses the name in place, so Back does
  // not return to it. The views have to have answered first; one saved here is open before they list it.
  const savedHere = useRef<string | undefined>(undefined);
  const unknown = p.view !== undefined && !open && views.data !== undefined && !views.loading && p.view !== savedHere.current;
  const view = unknown ? undefined : p.view;
  useEffect(() => {
    if (unknown) replaceHash(listHref({ ...listParams(query), view: undefined }));
  }, [unknown, query]);
  // Changed since its view was opened: the list is not the one the view opens. With no view open the view
  // is the default one, every trace of the last 24 hours, newest first.
  const dirty = view === undefined ? listKey(own) !== listKey({}) : !!open && listKey(own) !== listKey(viewParams(open, own));

  // The range: one of the four, or the dates of a drill-through, which are one more option of the chip.
  const dates = p.since && p.until ? `${utcStamp(p.since)} - ${at(p.until)}` : p.since ? `Since ${at(p.since)}` : p.until ? `Until ${at(p.until)}` : '';
  const ranges = dates ? [...RANGE_OPTIONS, { value: 'dates', label: dates, since: p.since, until: p.until }] : RANGE_OPTIONS;
  // An unknown range in the address asks for the last 24 hours, so the chip says that.
  const range = RANGE_OPTIONS.find((r) => r.value === p.range) ?? RANGE_OPTIONS[1];

  // The search. Full-text search is a project setting: its three fields are offered where it is on (or where
  // the settings could not be read, and the server answers), and a field the address names is always shown.
  const settings = useApi<ApiObject>(SETTINGS);
  const textOn = (settings.data?.spec as SettingsSpec | undefined)?.observability?.traces?.search_text === true;
  const [picked, setPicked] = useState('name');
  const field = searchFieldOf(p.q ?? '', picked);
  const fields = SEARCH_FIELDS.filter((f) => !TEXT_SEARCH.includes(f.value) || textOn || settings.error !== undefined || f.value === field);
  // A filter the server refuses (400) keeps the rows shown, its message under the search field. A text term
  // while full-text search is off is refused too, in the app's words, and the rows on screen go: they
  // answered another filter.
  const refusal = list.error instanceof ApiError && list.error.status === 400 ? list.error.message : undefined;
  const textOff = refusal !== undefined && hasTextSearch(p.q ?? '') && (settings.data ? !textOn : /full-text search is off/i.test(refusal));
  const refused = textOff ? TEXT_OFF : refusal;
  const rows = textOff ? [] : list.rows;

  // typing is the address a search being typed started from, and the one typing left. Each pause replaces
  // the address; the commit puts the first one back in its entry and adds the settled search after it.
  // A search keeps the trace open beside the list, with its step: here and to both hold it, so a commit
  // with nothing new typed (Enter in the field as it is, the focus leaving it after Back) goes nowhere.
  const typing = useRef<{ from: string; at: string } | undefined>(undefined);
  const search = (q: string, commit: boolean) => {
    const here = listHref(p);
    const to = listHref({ ...p, q: q || undefined });
    // Typing that another move ended (Back, a link) is over.
    const from = typing.current?.at === here ? typing.current.from : undefined;
    typing.current = undefined;
    if (!commit) {
      if (to === here) return;
      typing.current = { from: from ?? here, at: to };
      replaceHash(to);
    } else if (from !== undefined && from !== to) {
      replaceHash(from);
      navigate(to);
    } else if (to !== here) {
      if (from === undefined) navigate(to);
      else replaceHash(to);
    }
  };

  // The trace open beside the list. Opening one keeps the list's address and starts at the trace's first
  // step; its place among the loaded rows gives the peek its position and its neighbours. Opening adds a
  // step to the history; previous, next, a step pick and a tab replace the address, so Back leaves the peek
  // and replays neither the rows nor the steps.
  const peekHref = (id: string) => listHref({ ...p, peek: id, span: undefined, tab: undefined });
  const place = p.peek ? rows.findIndex((t) => t.trace_id === p.peek) : -1;
  const peek = p.peek && (
    <TracePeek traceId={p.peek} span={p.span} tab={p.tab}
      position={place >= 0 ? `${count(place + 1)} of ${count(rows.length)}` : undefined}
      onPrev={place > 0 ? () => replaceHash(peekHref(rows[place - 1].trace_id)) : undefined}
      onNext={place >= 0 && place < rows.length - 1 ? () => replaceHash(peekHref(rows[place + 1].trace_id)) : undefined}
      onClose={() => navigate(listHref(own))}
      onStep={(id) => replaceHash(listHref({ ...p, span: id, tab: undefined }))}
      onTab={(t) => replaceHash(listHref({ ...p, tab: t === 'input' ? undefined : t }))} />
  );

  // In the order of time the rows sit under their day, so Started is the time alone; in another order (cost,
  // duration) the days are mixed, and every row has its date.
  const byDay = sortOf(p.order).key === 'started';
  const columns: Column<TraceSummary>[] = [
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    { key: 'status', header: <span className="tl-sr">Status</span>, label: 'Status', icon: true, keep: true, hideable: false,
      cell: (t) => <StatusMark value={summaryStatus(t)} /> },
    { key: 'name', header: 'Name', keep: true, hideable: false,
      cell: (t) => (
        <>
          <span className="tl-name">
            <a className="ent" href={peekHref(t.trace_id)} title={t.name || t.trace_id}>{t.name || t.trace_id}</a>
            <Failed steps={t.failed_steps} />
          </span>
          <Matches t={t} />
        </>
      ) },
    // Beside an open trace the name needs the room: the header drops its unit and a row its date (pk-hide), and
    // the tooltip keeps the whole stamp with its zone.
    { key: 'started', header: <span className="tl-at">Started<span className="pk-hide"> (UTC)</span></span>, label: 'Started', sort: noSort, keep: true,
      phone: 'end', cell: (t) => <Started at={t.started_at} dated={!byDay} /> },
    { key: 'duration', header: 'Duration', sort: noSort, phone: 'line', phoneLabel: false, cell: (t) => <DurationChip ms={t.duration_ms} slowMs={SLOW_MS} /> },
    { key: 'tokens', header: 'Tokens', phone: 'line', phoneLabel: false, cell: (t) => <TokensChip n={traceTokens(t)} /> },
    { key: 'cost', header: 'Cost', sort: noSort, phone: 'line', phoneLabel: false, cell: (t) => <CostChip usd={t.cost_usd} /> },
    { key: 'steps', header: 'Steps', align: 'right', phone: 'line', phoneLabel: true, cell: (t) => count(t.spans) },
    { key: 'calls', header: 'Calls', align: 'right', phone: 'hide', cell: (t) => count(t.calls) },
    // A trace with no user, session or tag gives the table nothing, so the cell reads as no value.
    { key: 'user', header: 'User', phone: 'hide', cell: (t) => (t.user_id ? <IdLink kind="users" id={t.user_id} /> : null) },
    { key: 'session', header: 'Session', phone: 'hide', cell: (t) => (t.session_id ? <IdLink kind="sessions" id={t.session_id} /> : null) },
    { key: 'tags', header: 'Tags', phone: 'hide',
      cell: (t) => (t.tags.length ? <span className="tl-tags">{t.tags.map((g) => <Chip key={g} size="sm" outline>{g}</Chip>)}</span> : null) },
    { key: 'environment', header: 'Environment', phone: 'hide', cell: (t) => <span className="tl-muted">{t.environment || 'default'}</span> },
  ];
  const cols = useColumns('traces', columns);

  // Load more by keyboard: while pages are left the button keeps the focus; when the last page takes the
  // button away, the focus goes to the first row that page brought, not to the page's body.
  const root = useRef<HTMLDivElement>(null);
  const moreFrom = useRef<number | undefined>(undefined);
  useEffect(() => {
    const from = moreFrom.current;
    if (from === undefined || list.loading) return;
    moreFrom.current = undefined;
    const lost = !document.activeElement || document.activeElement === document.body;
    if (lost && list.rows.length > from) root.current?.querySelectorAll<HTMLElement>('table[aria-label="Traces"] > tbody > .dtbl-row')[from]?.focus();
  }, [list.loading, list.rows.length]);

  const viewName = view === undefined ? ALL : viewWords(view);
  const toolbar = (
    <Toolbar label="Traces"
      end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}
      summary={`${viewName} · ${dates ? shortRange(p.since, p.until) : range.label}`} onSummary={() => navigate(listHref(own))}>
      <ViewPicker views={saved.map((v) => ({ name: v.name, owner: v.owner, preset: isPreset(v) }))} me={me} canChange={canChange}
        current={view} dirty={dirty} defaultLabel={ALL} onDefault={() => navigate(listHref({}))} error={views.error}
        // A name is one view on every page, and the person's own opens before a shared one: a name another
        // page's view has would replace that view, or open in its place there.
        taken={(name) => {
          const other = everyPage.find((v) => v.name === name && v.page !== 'traces');
          return other && `${viewWords(name)} is ${other.page === 'dashboard' ? 'a dashboard' : `a view of the ${other.page} page`}. Pick another name.`;
        }}
        onPick={(name, shared) => {
          const v = saved.find((x) => x.name === name && (shared ? x.owner === '' : x.owner === me));
          if (v) navigate(listHref(viewParams(v, own)));
        }}
        // The picker asks before it replaces a view of this page; "Save changes" writes over the open one.
        onSave={async (name, shared) => {
          await api.send('PUT', viewPath(name, shared), { page: 'traces', query: viewQuery(own) });
          savedHere.current = name;
          views.reload();
          toast(`Saved the view ${name}.`);
          go({ view: name });
        }}
        onDelete={async (name, shared) => {
          await api.send('DELETE', viewPath(name, shared));
          views.reload();
          toast(`Deleted the view ${name}.`);
          // A name in both groups is open as the person's own.
          if (name === p.view && shared === !saved.some((v) => v.name === name && v.owner === me)) go({ view: undefined });
        }} />
      <RangeChip label="Time range" value={dates ? 'dates' : range.value} options={ranges}
        onChange={(r) => r !== 'dates' && go({ range: r === '24h' ? undefined : r, since: undefined, until: undefined })} />
      <ScopeSwitch value="traces" />
      <Search q={p.q ?? ''} field={field} fields={fields} error={refused} onField={setPicked} onApply={search} />
      <FilterBuilder label="Add filter" fields={TRACE_FIELDS} value={p.q ?? ''} inSearch={(term) => isSearchTerm(term, field)}
        onChange={(q) => go({ q: q.trim() || undefined })} />
    </Toolbar>
  );

  return (
    <div className="tl" ref={root}>
      <SectionHeader tab="traces" />
      <PeekLayout toolbar={toolbar} peek={peek || undefined}>
        <ListBody label="Traces" density={density}
          loading={list.loading && !list.rows.length}
          // A refused filter is said under the search field, not in the list's place.
          error={refused ? undefined : list.error} onRetry={list.retry}
          count={rows.length} filtered={!!p.q} onClear={() => go({ q: undefined })}
          empty={{
            icon: 'trace', title: 'No traces yet',
            body: `Traces from ${dates ? 'this range' : `the ${range.label.toLowerCase()}`} show here once a call goes through the gateway.`,
            action: <a className="btn out" href={QUICKSTART} target="_blank" rel="noreferrer"><Icon name="ext" size={14} />Read the quickstart</a>,
          }}
          onMore={list.next ? () => {
            moreFrom.current = list.rows.length;
            list.more();
          } : undefined} busy={list.loading}>
          {/* A later page may repeat a trace, so a row is keyed by its place, not its id. */}
          <DataTable label="Traces" rows={rows} columns={cols.columns} rowKey={(t) => String(rows.indexOf(t))} stickyHeader density={density}
            groupBy={byDay ? (t) => dayOf(t.started_at, now) : undefined}
            serverSort sort={sortOf(p.order)} onSort={(s) => go({ order: orderOf(s, p.order) })}
            onRowClick={(t) => navigate(peekHref(t.trace_id))} activeKey={place >= 0 ? String(place) : undefined} />
        </ListBody>
      </PeekLayout>
    </div>
  );
}
