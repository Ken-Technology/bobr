// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The trace list, #/traces: the trace summaries of a time range, in the server's order, a table row each
// (two lines on a phone) that opens the trace beside the list (TracePeek.tsx). The filter is one text, q; it,
// the range or dates, the order, the open saved view and the open trace with its step live in the address.
//
// It is built the way a list page is built, from the kit's parts and nothing of its own:
//   PeekLayout     holds the toolbar, the list and the open trace. The toolbar goes in its toolbar slot, so
//                  beside an open trace it folds to the search and one line (Toolbar summary).
//   Toolbar        its parts, each in the kit's slot for it, in the order the kit keeps: the scope (every
//                  trace, sessions, users), the saved view, the range, the search, Add filter, then columns
//                  and row height. A phone has the search and Filters, and the rest in the Filters sheet.
//   ListBody       the list's skeleton, error, empty and filtered-empty states, its count and Load more.
//   DataTable      the rows: the status mark first, in a column of its own, the name, then chips for one
//                  trace's measures and plain numbers for its counts. Nine named columns show from the start;
//                  Calls, Tags and Environment start hidden and wait in the columns menu, so at 1280px every
//                  cell keeps the table's own room around it. Columns say what stays beside a peek (keep) and
//                  where a cell goes on a phone (phone). Beside a peek the list is the status, the name and the
//                  time: the name is whole, and the step the trace failed in, which follows the name in the
//                  full list, is left to the open trace, which says it in a sentence. The mark is the status
//                  the opened trace has (summaryStatus): amber "Recovered" when a step under the trace failed
//                  and the trace went on, red "Error" when it failed itself. The count of failed steps is a
//                  plain number, a dash for none; its header orders the list by errors.
// The address is the state. A change of the list adds a step to the history (go); moving through the open
// trace's neighbours and its steps and typing in the search replace the address, so one Back leaves the peek
// and one Back undoes one search. A search leaves the open trace open; another change of the list closes it.
// The scope switch, the clock (useNow) and the id link serve the sessions and users pages too.
import { type ReactElement, useEffect, useRef, useState } from 'react';
import { ApiError } from '../../api/client';
import type { ApiObject, SettingsSpec } from '../../api/types';
import { costDecimals, count, utcStamp, utcTime } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip, CostChip, DurationChip, TokensChip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { splitTerms } from '../../ui/filter';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, Segmented } from '../../ui/kit';
import { footOf } from '../../ui/ListKeys';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { PeekLayout } from '../../ui/Peek';
import { RangeChip } from '../../ui/RangeChip';
import { SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { Toolbar } from '../../ui/Toolbar';
import { useOpenView, ViewPicker, viewWords } from '../../ui/ViewPicker';
import { isPreset, type ViewList } from '../analytics/analytics';
import { FIRST_CALL, SendCall } from '../calls/SendCall';
import { deleteView, saveView, ViewGone } from '../dashboards/store';
import { hasTextSearch, keyNeedsValue, SEARCH_FIELD, searchOf, searchPlace, startsTerm, TEXT_KEY_MENU, TRACE_FIELDS, TRACE_KEY_MENU, withSearch } from './filterKeys';
import { ALL_TIME, dayOf, failedIn, footWords, listHref, listKey, listParams, listQuery, type ListParams, matchHref, orderOf, PAGE, rangeView, sortOf,
  summaryStatus, tagNote, type TraceSummary, traceTokens, usePaged, viewParams, viewQuery } from './list';
import type { TraceLayout } from './TraceBody';
import { SessionLink, UserLink } from './scopeLinks';
import { TracePeek } from './TracePeek';
import './list.css';

const TABS = [
  { value: 'traces', label: 'All', href: '#/traces' },
  { value: 'sessions', label: 'Sessions', href: '#/traces/sessions' },
  { value: 'users', label: 'Users', href: '#/traces/users' },
];

// ScopeSwitch is the toolbar's scope: every trace, or the traces grouped by session or by user. Each is a page
// of its own, and the switch stands where a list's scope stands: first in the row, and on a phone in the Filters
// sheet under "Show", as the call list's is, so every list's phone toolbar is the search and Filters. Sessions
// and users are a scope off the default one, which their toolbars count for the phone's Filters button
// (SCOPED). Beside an open trace it is hidden, as the toolbar's other pickers are.
export function ScopeSwitch({ value }: { value: 'traces' | 'sessions' | 'users' }): ReactElement {
  return (
    <Segmented<string> className="pk-hide" label="Scope" value={value} options={TABS}
      onChange={(v) => navigate(TABS.find((t) => t.value === v)!.href)} />
  );
}

// SCOPED is what the sessions and the users toolbar hand the kit as filters: the one scope that is not every trace.
export const SCOPED = 1;

// useNow is the time a page's range ends: it moves only with key, the address, so a re-render asks nothing new.
export function useNow(key: string): Date {
  const clock = useRef<{ key: string; now: Date } | null>(null);
  if (clock.current?.key !== key) clock.current = { key, now: new Date() };
  return clock.current.now;
}

// IdLink names a user or a session by its id: the kit's entity link with its card (scopeLinks.tsx).
export function IdLink({ kind, id }: { kind: 'users' | 'sessions'; id?: string }) {
  if (!id) return null;
  return kind === 'users' ? <UserLink id={id} /> : <SessionLink id={id} />;
}

// Search is the toolbar's search field over the filter text. Its plain words are the start of a trace's name
// (SEARCH_FIELD), and the one small control in it is the kit's key menu (keyMenu), which writes any other key:
// the page gives it the text keys too where the project searches its traces' text. What is typed applies 300 ms
// after the last keystroke in place of the address (onApply with commit false), and Enter or leaving the field
// settles it (commit true): the screen then adds the one step to the history. Text that holds a term or the start
// of one (status:error, status:) waits for the commit, as the call list's does: a term half typed (status:e) is
// no filter yet, and a pause must not take it out of the field. On the commit the terms join the filter and
// leave the field; the other words are the field's own term.
function Search({ q, keyMenu, error, onApply }: {
  q: string; keyMenu: readonly { key: string; label: string }[]; error?: string;
  onApply(q: string, commit: boolean): void;
}) {
  const field = SEARCH_FIELD;
  const shown = searchOf(q, field);
  const [text, setText] = useState(shown);
  const [seen, setSeen] = useState(shown);
  // bad is what is wrong with the text as it was committed: a key left without its value.
  const [bad, setBad] = useState<string>();
  if (seen !== shown) {
    setSeen(shown);
    // The address changed under the field (a saved view, Back, another field's term). Text that reads the
    // same stays as typed: a space at its end is the start of the next word.
    if (text.trim() !== shown) {
      setText(shown);
      setBad(undefined);
    }
  }
  const apply = useRef<(commit: boolean) => void>(() => undefined);
  apply.current = (commit) => {
    // Nothing was typed since the address was read: the filter stays as it is written, its terms in their
    // order. A commit still ends the typing.
    if (text.trim() === shown) {
      if (commit) onApply(q, true);
      return;
    }
    if (!commit && splitTerms(text.trim()).some(startsTerm)) return;
    // A key with its colon and no value (status:, what the key menu writes) is half a term: the field says so,
    // and nothing is applied or written to the address. It is not a value to search for.
    const bare = keyNeedsValue(text);
    if (bare) {
      setBad(bare);
      return;
    }
    const next = withSearch(q, field, text);
    const kept = searchOf(next, field);
    // Typed terms are filters now, not the search: they leave the field.
    if (kept !== text.trim()) setText(kept);
    onApply(next, commit);
  };
  useEffect(() => {
    const t = setTimeout(() => apply.current(false), 300);
    return () => clearTimeout(t);
  }, [text]);
  return (
    <SearchField value={text} onCommit={() => apply.current(true)} placeholder="Search traces"
      keyMenu={keyMenu} error={bad ?? error} help={SEARCH_HELP}
      onChange={(v) => {
        setText(v);
        setBad(undefined); // it was about the text replaced
      }} />
  );
}

// What the search field's help adds to the grammar: what a plain word searches, and the keys Add filter does not offer.
const SEARCH_HELP = (
  <>
    A plain word finds the traces whose name starts with it.{' '}
    Two keys are only typed: <code>type:tool</code> finds the traces with a step of that type, and <code>meta.plan:pro</code> the ones with that
    metadata value.
  </>
);

// The key menu of a project that searches its traces' text: the keys Add filter offers, then the three text keys.
const KEYS_WITH_TEXT = [...TRACE_KEY_MENU, ...TEXT_KEY_MENU];

// What a text term answers while the project keeps no text index. The server's own line names a settings path.
const TEXT_OFF = 'Full-text search is off for this project. An admin can turn it on in Settings.';
// The project's settings say whether its traces' text is indexed.
const SETTINGS = '/admin/v1/objects/settings/project';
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

// failedTitle says the step a trace failed in and, when more failed, how many and their names.
function failedTitle(t: TraceSummary): string | undefined {
  const failed = failedIn(t);
  if (!failed) return undefined;
  const names = t.failed_steps.join(', ');
  // A server that names the step counts the steps; an older one sends only their names.
  if (!t.first_failed_step) return `Failed ${t.failed_steps.length === 1 ? 'step' : 'steps'}: ${names}`;
  return failed.more ? `Failed in ${failed.step}. ${count(failed.more + 1)} steps failed: ${names}` : `Failed in ${failed.step}`;
}

// Failed is the step a trace failed in, as a red chip after its name in the full list; "+N" when more than one
// step failed. A trace that recovered keeps it: it is why the trace is not a plain success. Its tooltip says all
// of it (failedTitle). Beside an open trace the list does not draw it: the column is the name's there, the
// name's tooltip says the step, and so does the open trace.
function Failed({ t }: { t: TraceSummary }) {
  const failed = failedIn(t);
  if (!failed) return null;
  return (
    <Chip size="sm" tone="fail" className="tl-why" title={failedTitle(t)}>
      {failed.more ? `${failed.step} +${count(failed.more)}` : failed.step}
    </Chip>
  );
}

// Started is a trace's start in its column. Under its day's row it is the time of day to the second, as the call
// list writes it. Where the rows are not under their day (another order) it is the date and the minute, and the
// date is the part that folds beside an open trace. The tooltip has the whole stamp.
function Started({ at: iso, dated }: { at: string; dated: boolean }) {
  const time = utcTime(iso, !dated);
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
  const own: ListParams = { ...p, peek: undefined, span: undefined, tab: undefined, layout: undefined };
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
  // A name in the address that no saved view of this page has (a link to a deleted view, a mistyped one) is
  // not an open view: the page shows the default one, and the address loses the name in place, so Back does
  // not return to it. The views have to have answered first.
  // The open view is remembered by its owner and its name (useOpenView), so a list read again that holds no view
  // under the name, or only the other owner's (the person's own deleted elsewhere while the project has one of
  // its name), does not put another view in its place: the name is let go, one line says why, and the filters
  // stay as they are.
  const letGo = () => replaceHash(listHref({ ...listParams(query), view: undefined }));
  const held = useOpenView({
    name: p.view, list: views.data, settled: !views.loading, letGo,
    found: p.view === undefined ? undefined : saved.find((v) => v.name === p.view && v.owner === me) ?? saved.find((v) => v.name === p.view && v.owner === ''),
  });
  const open = held.view;
  const view = held.name;
  // Changed since its view was opened: the list is not the one the view opens. With no view open the view
  // is the default one, every trace of the last 24 hours, newest first.
  const dirty = view === undefined ? listKey(own) !== listKey({}) : !!open && listKey(own) !== listKey(viewParams(open, own));

  // The range: one of the five, or the dates of a drill-through or a custom range, which are one more option of
  // the chip. An unknown range in the address asks for the last 24 hours, so the chip says that.
  const range = rangeView(p);

  // The search. Full-text search is a project setting: its three keys (text, input, output) are in the search
  // field's key menu where it is on, or where the settings could not be read, and the server answers.
  const settings = useApi<ApiObject>(SETTINGS);
  const textOn = (settings.data?.spec as SettingsSpec | undefined)?.observability?.traces?.search_text === true;
  const keyMenu = textOn || settings.error !== undefined ? KEYS_WITH_TEXT : TRACE_KEY_MENU;
  // A filter the server refuses (400) keeps the rows shown, its message under the search field. A text term
  // while full-text search is off is refused too, in the app's words, and the rows on screen go: they
  // answered another filter.
  const refusal = list.error instanceof ApiError && list.error.status === 400 ? list.error.message : undefined;
  const textOff = refusal !== undefined && hasTextSearch(p.q ?? '') && (settings.data ? !textOn : /full-text search is off/i.test(refusal));
  const refused = textOff ? TEXT_OFF : refusal;
  const rows = textOff ? [] : list.rows;
  // A first page the server refused with no row of the list before left on screen is a state of its own: the
  // server's sentence in the list's place, and the way back to a range it takes. It is for an address whose dates
  // may be what was refused (since=2026-11-20, which Date.parse reads and the server does not), or that holds no
  // filter to refuse. A refused filter with no dates beside it stays "No traces match" with "Clear filters",
  // its sentence under the search, and so does a text term while full-text search is off, whatever the range.
  const refusedRange = refusal !== undefined && !textOff && !rows.length && (range.dated || !p.q);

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
  // How the open trace draws its steps (layout) and the tab its step shows stay through the rows and through the
  // trace's own steps, as a person set them, and leave the address with the trace.
  const peekHref = (id: string) => listHref({ ...p, peek: id, span: undefined });
  const layoutOf = (v: TraceLayout) => (v === 'tree' ? undefined : v);
  const place = p.peek ? rows.findIndex((t) => t.trace_id === p.peek) : -1;
  const peek = p.peek && (
    <TracePeek traceId={p.peek} span={p.span} tab={p.tab} view={p.layout}
      onView={(v) => replaceHash(listHref({ ...p, layout: layoutOf(v) }))}
      // A run of the graph is a step of the tree.
      onOpenStep={(id) => replaceHash(listHref({ ...p, layout: undefined, span: id }))}
      position={place >= 0 ? `${count(place + 1)} of ${count(rows.length)}` : undefined}
      onPrev={place > 0 ? () => replaceHash(peekHref(rows[place - 1].trace_id)) : undefined}
      onNext={place >= 0 && place < rows.length - 1 ? () => replaceHash(peekHref(rows[place + 1].trace_id)) : undefined}
      onClose={() => navigate(listHref(own))}
      onStep={(id) => replaceHash(listHref({ ...p, span: id }))}
      onTab={(t) => replaceHash(listHref({ ...p, tab: t === 'input' ? undefined : t }))} />
  );

  // In the order of time the rows sit under their day, so Started is the time alone; in another order (cost,
  // duration) the days are mixed, and every row has its date.
  const byDay = sortOf(p.order).key === 'started';
  // Every cost of the column has one precision (the kit's costDecimals over the traces shown), so the chips end on
  // one edge.
  const costDigits = costDecimals(rows.map((t) => t.cost_usd));
  const cells: Column<TraceSummary>[] = [
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, keep: true, hideable: false,
      cell: (t) => <StatusMark value={summaryStatus(t)} /> },
    { key: 'name', header: 'Name', keep: true, hideable: false,
      cell: (t) => (
        <>
          <span className="tl-name">
            <a className="ent" href={peekHref(t.trace_id)} title={[t.name || t.trace_id, p.peek && failedTitle(t)].filter(Boolean).join('. ')}>{t.name || t.trace_id}</a>
            {!p.peek && <Failed t={t} />}
          </span>
          <Matches t={t} />
        </>
      ) },
    // Beside an open trace the name needs the room: the header drops its unit and a row its date (pk-hide), and
    // the tooltip keeps the whole stamp with its zone.
    { key: 'started', header: <span className="tl-at">Started<span className="pk-hide"> (UTC)</span></span>, label: 'Started', sort: noSort, keep: true,
      phone: 'end', cell: (t) => <Started at={t.started_at} dated={!byDay} /> },
    // One trace's measures are the kit's chips, at the right of their columns, as numbers are: the amounts end on
    // one edge whatever their length.
    { key: 'duration', header: 'Duration', align: 'right', sort: noSort, phone: 'line', phoneLabel: false, cell: (t) => <DurationChip ms={t.duration_ms} slowMs={SLOW_MS} /> },
    { key: 'tokens', header: 'Tokens', align: 'right', phone: 'line', phoneLabel: false, cell: (t) => <TokensChip n={traceTokens(t)} /> },
    { key: 'cost', header: 'Cost', align: 'right', sort: noSort, phone: 'line', phoneLabel: false, cell: (t) => <CostChip usd={t.cost_usd} digits={costDigits} /> },
    // How many steps of the trace failed: a plain number, as the sessions and users lists write it, and nothing
    // for none, which the table draws as its dash. The row's mark says that it failed and the chip after its name
    // where; a red count would say it a third time. Its header orders the list by it: the column is shown from
    // the start, so the traces with the most failed steps are one press away. A phone row holds it by name
    // ("Errors 2") and leaves it out for none, and the phone's sort row offers it.
    // A window under 1280px has no room for every column beside the sidebar, so the table leaves out what the
    // trace's panel says anyway (the kit's Column.from): the user and the session first, the two chips under the
    // panel's name, then under 1152px the two counts, as the panel lists every step and marks the failed ones.
    // The name, the mark, the start, the duration, the tokens and the cost stay at every width.
    { key: 'errors', header: 'Errors', align: 'right', from: 1152, sort: noSort, phone: 'line', phoneLabel: true, phoneInline: true, cell: (t) => (t.errors > 0 ? count(t.errors) : null) },
    { key: 'steps', header: 'Steps', align: 'right', from: 1152, phone: 'line', phoneLabel: true, phoneInline: true, cell: (t) => count(t.spans) },
    // Calls, Tags and Environment start hidden: nine named columns fit a 1280px window with the table's own room
    // between them, and these three wait in the columns menu.
    { key: 'calls', header: 'Calls', align: 'right', phone: 'hide', hidden: true, cell: (t) => count(t.calls) },
    // A trace with no user, session or tag gives the table nothing, so the cell reads as no value.
    { key: 'user', header: 'User', from: 1280, phone: 'hide', cell: (t) => (t.user_id ? <IdLink kind="users" id={t.user_id} /> : null) },
    { key: 'session', header: 'Session', from: 1280, phone: 'hide', cell: (t) => (t.session_id ? <IdLink kind="sessions" id={t.session_id} /> : null) },
    { key: 'tags', header: 'Tags', phone: 'hide', hidden: true,
      cell: (t) => (t.tags.length ? <span className="tl-tags">{t.tags.map((g) => <Chip key={g} size="sm" outline title={tagNote(g)}>{g}</Chip>)}</span> : null) },
    { key: 'environment', header: 'Environment', phone: 'hide', hidden: true, cell: (t) => <span className="tl-muted">{t.environment || 'default'}</span> },
  ];
  // Every cell stays on one line on a wide screen, as the sessions' and users' do: the column says so (the
  // kit's nowrap), and a list wider than its box scrolls sideways.
  const columns = cells.map((c) => ({ ...c, nowrap: true }));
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
      summary={`${viewName} · ${range.label}`} onSummary={() => navigate(listHref(own))}>
      <ViewPicker views={saved.map((v) => ({ name: v.name, owner: v.owner, preset: isPreset(v) }))} me={me} canChange={canChange}
        current={view} currentOwner={held.owner} dirty={dirty} defaultLabel={ALL} onDefault={() => navigate(listHref({}))} error={views.error}
        // A name is one view on every page, and the person's own opens before a shared one: a name another
        // page's view has would replace that view, or open in its place there.
        taken={(name) => {
          const other = everyPage.find((v) => v.name === name && v.page !== 'traces');
          return other && `${viewWords(name)} is ${other.page === 'dashboard' ? 'a dashboard' : other.page === 'analytics' ? 'a saved chart view' : `a view of the ${other.page} page`}. Pick another name.`;
        }}
        onPick={(name, shared) => {
          const v = saved.find((x) => x.name === name && (shared ? x.owner === '' : x.owner === me));
          if (v) navigate(listHref(viewParams(v, own)));
        }}
        // The picker asks before it replaces a view of this page; "Save changes" writes over the open one. Each
        // write says what this page read (saveView, deleteView), so a view someone stored since is not replaced or
        // deleted unseen; refused, the list is read again.
        onSave={async (name, shared, how) => {
          held.saved(await saveView({ name, shared, page: 'traces', query: viewQuery(own) }, how, saved).catch((e: unknown) => {
            // The open view is gone and the picker says so: the address lets go of it here, with no second line.
            if (e instanceof ViewGone && name === p.view) letGo();
            throw e;
          }).finally(views.reload));
          toast(`Saved the view ${name}.`);
          go({ view: name });
        }}
        onDelete={async (name, shared) => {
          const deleted = await deleteView({ name, shared, page: 'traces' }, saved).finally(views.reload);
          toast(deleted ? `Deleted the view ${name}.` : `The view ${name} was already deleted.`);
          // Only the open view takes its name with it: the other one of that name leaves it open.
          if (name !== view || shared !== (held.owner === '')) return;
          held.forget();
          go({ view: undefined });
        }} />
      <RangeChip label="Time range" value={range.value} options={range.options}
        onCustom={(since, until) => go({ range: undefined, since, until })}
        onChange={(r) => r !== 'dates' && go({ range: r === '24h' ? undefined : r, since: undefined, until: undefined })} />
      <ScopeSwitch value="traces" />
      <Search q={p.q ?? ''} keyMenu={keyMenu} error={refusedRange ? undefined : refused} onApply={search} />
      {/* The field shows one term of the filter: that one has no chip. Another term of its shape is a chip. */}
      <FilterBuilder label="Add filter" fields={TRACE_FIELDS} value={p.q ?? ''} inSearch={(_term, at) => at === searchPlace(p.q ?? '', SEARCH_FIELD)}
        onChange={(q) => go({ q: q.trim() || undefined })} />
    </Toolbar>
  );

  // A list with no row and no filter is one of two things. In a project with no trace at all it is the first
  // run: "No traces yet", with the way to the first call. Else the range or the dates hold none: "No traces in
  // this range", with a wider range to try. All time with no row is the first; for a range, the list asks once
  // whether the project has any trace (one row, no start). An answer that failed is no proof of an empty project.
  const bare = !rows.length && !p.q && !list.loading && list.error === undefined;
  const ranged = range.dated || range.value !== ALL_TIME;
  const any = useApi<{ traces: TraceSummary[] }>(bare && ranged ? '/admin/v1/traces' : null, { limit: 1 });
  const asking = bare && ranged && any.data === undefined && any.error === undefined;
  const inRange = bare && ranged && !asking && (any.error !== undefined || (any.data?.traces.length ?? 0) > 0);
  const wider = !range.dated && range.value === '30d' ? { range: ALL_TIME, label: 'Show all time' } : { range: '30d', label: 'Show the last 30 days' };
  const none = range.dated ? 'No trace started in these dates.' : `No trace started ${range.tail}.`;
  const empty: ListEmpty = refusedRange ? {
    icon: 'warn', title: p.q ? 'This list was refused' : 'This range was refused', body: refusal,
    // The reset keeps the filter, the order and the view, and lists the last 24 hours.
    action: <Button href={listHref({ ...own, range: undefined, since: undefined, until: undefined })}>Reset the range</Button>,
  } : inRange ? {
    icon: 'trace', title: 'No traces in this range', body: none,
    // The header keeps the page's one filled button, so this one is outlined, as "Clear filters" is.
    action: <Button href={listHref({ ...own, range: wider.range, since: undefined, until: undefined })}>{wider.label}</Button>,
  } : { icon: 'trace', title: 'No traces yet', body: 'Traces show here once a call goes through the gateway.', ...FIRST_CALL };
  // first is the list before any trace. Its empty state offers "Send a call" itself, so the header does not
  // offer it a second time; and while the first page loads, or when it failed, the header waits too. The
  // button comes with the rows, and stays over a filter or a range that holds none, or that the server refused.
  const first = !rows.length && !p.q && !inRange && !refusedRange;

  return (
    <div className="tl" ref={root}>
      <SectionHeader tab="traces" actions={first ? undefined : <SendCall header />} />
      <PeekLayout toolbar={toolbar} peek={peek || undefined}>
        <ListBody label="Traces" density={density} noun={['trace', 'traces']}
          loading={(list.loading && !list.rows.length) || asking}
          // A refused filter is said under the search field, not in the list's place; a refused range, with
          // nothing on screen, is the empty state above.
          error={refused ? undefined : list.error} onRetry={list.retry}
          // "Clear filters" takes the search and the filters away, and leaves the view, the order and the range.
          count={rows.length} filtered={!!p.q && !refusedRange} onClear={() => go({ q: undefined })}
          empty={empty}
          // The API gives no total: while more pages wait, the kit counts the rows loaded. The range is after the
          // count. While a trace of the list is open the keys that walk it have that place: the list is then too
          // narrow for both on one line, and the line over it (summary) still says the range.
          footer={footOf(place >= 0 ? '' : footWords(range.tail), place >= 0)} moreLabel={`Load ${count(PAGE)} more`}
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
