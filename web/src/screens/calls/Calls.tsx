// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The call list, #/calls: the calls through the gateway in a time range (the last 24 hours unless the address
// says another), newest first, a table row per call (two lines on a phone) under its day, with its attempts in a
// row under it. The filter is one text, q, in the server's grammar; it, the dates or the range, the sort, the
// outcome, the batch job and the open saved view live in the address.
//
// It is built as the trace list is (screens/traces/TraceList.tsx), from the kit's parts and nothing of its own:
//   PeekLayout     holds the toolbar and the list. The toolbar goes in its toolbar slot.
//   Toolbar        the scope, the saved view, the range, the search, Add filter, then columns and row height,
//                  each handed to the kit, which places them: the page orders nothing. A phone has the search
//                  and Filters, and the scope with the rest in the Filters sheet.
//   ListBody       the list's skeleton, error, empty and filtered-empty states, its count and Load more.
//   DataTable      the rows: the status mark first, the operation, then chips for one call's measures. A phone's
//                  card is two lines (columns.tsx, calls.css).
//   CallPanel      the open call, the layout's peek: beside the list, and over it on a phone.
// A change of the list adds a step to the history (go); typing in the search replaces the address, so one Back
// undoes one search. Opening and closing a call are steps too; previous and next replace the address.
import { type ReactElement, useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { api, ApiError, type Query } from '../../api/client';
import type { ApiObject, CallList, CallRow, SettingsSpec } from '../../api/types';
import { count, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { DataTable, type Sort } from '../../ui/DataTable';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { splitTerms } from '../../ui/filter';
import { Button, Segmented } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { PeekLayout } from '../../ui/Peek';
import { RangeChip, shortRange } from '../../ui/RangeChip';
import { SearchField } from '../../ui/SearchField';
import { toast } from '../../ui/Toast';
import { Toolbar } from '../../ui/Toolbar';
import { ViewPicker, viewWords } from '../../ui/ViewPicker';
import { isPreset, type ViewList } from '../analytics/analytics';
import { deleteView, saveView, ViewGone } from '../dashboards/store';
import { costDigits } from './CallCost';
import { CallPanel } from './CallPanel';
import { groupCalls, outcomeOf, type Place, placeFromUrl, placeKey, placeOfView, placeQuery, rangeOf, RANGES, rangeWords, readText, sortCalls, sortOf, sortParam, terms, textOf,
  viewSpec } from './calls';
import { CallAttempts, callColumns, callDay, callId } from './columns';
import { CALL_FIELDS, CALL_KEY_MENU, keyNeedsValue, refusedLine, SEARCH_FIELD, searchOf, searchPlace, startsTerm, withSearch } from './filterKeys';
import { footOf } from '../../ui/ListKeys';
import { FIRST_CALL, SendCall } from './SendCall';
import './calls.css';

const PAGE = 100;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const SETTINGS = '/admin/v1/objects/settings/project';
// The view the list shows with no saved view open.
const ALL = 'All calls';

type Show = 'all' | 'failed' | 'other';
// The longest range the chip has before all time: what a range with no call in it offers.
const LONG = '30d';
type Params = [string, string | undefined][];

// callHref is the list, with the call id's panel open when id is set, and params, each encoded, as
// its hash query: "#/calls?q=vendor%3Afake-a%20-status%3Aok".
function callHref(id: string | undefined, params: Params): string {
  const e = encodeURIComponent;
  const s = params.filter(([, v]) => v).map(([k, v]) => `${e(k)}=${e(v!)}`).join('&');
  return `#/calls${id ? `/${e(id)}` : ''}${s ? `?${s}` : ''}`;
}

// placeParams is a place as the hash writes it: q, the dates, the screen's own keys, the range, the sort, then the
// open view.
const placeParams = (p: Place): Params =>
  [['q', p.q], ['since', p.since], ['until', p.until], ['outcome', p.outcome], ['job_id', p.job_id], ['range', p.range], ['sort', p.sort], ['view', p.view]];

// refused is the list's 400: the filter the server would not read, with its message.
interface List { key: string; rows: CallRow[]; next: string; loading: boolean; error?: unknown; failed?: string; refused?: string }

// useCallList loads the list's pages for the query: the first on a new filter, the next on more().
// Every row loaded so far is kept; an answer to an older request is dropped. A new filter keeps the
// rows shown until its answer, so a filter the server refuses (400) leaves them on screen.
function useCallList(request: Query) {
  const key = JSON.stringify(request);
  const [list, setList] = useState<List>({ key, rows: [], next: '', loading: true });
  const seq = useRef(0);

  const load = useCallback((cursor: string) => {
    const id = ++seq.current;
    setList((l) => (cursor && l.key === key ? { ...l, loading: true, error: undefined } : { key, rows: l.rows, next: '', loading: true }));
    const query: Query = { ...(JSON.parse(key) as Query), limit: PAGE, cursor: cursor || undefined };
    api.get<CallList>('/admin/v1/calls', query).then(
      (page) => {
        if (seq.current !== id) return;
        const calls = page.calls ?? [];
        setList((l) => ({ key, rows: cursor ? [...l.rows, ...calls] : calls, next: page.next_cursor ?? '', loading: false }));
      },
      (error: unknown) => {
        if (seq.current !== id) return;
        if (!cursor && error instanceof ApiError && error.status === 400) setList((l) => ({ ...l, key, loading: false, refused: error.message }));
        else setList((l) => ({ ...l, key, rows: cursor ? l.rows : [], loading: false, error, failed: cursor }));
      },
    );
  }, [key]);

  useEffect(() => {
    load('');
    return () => {
      seq.current++;
    };
  }, [load]);

  const current: List = list.key === key ? list : { key, rows: list.rows, next: '', loading: true };
  return { ...current, more: () => load(current.next), retry: () => load(current.failed ?? '') };
}

// ROOMY is a window wide enough that the list beside an open call holds two more columns, the duration and the
// cost, between the operation and when it started: the peek has a width of its own, so the list has what the
// window leaves. Under it the list keeps the two it always had, and never scrolls sideways for the others.
const ROOMY = '(min-width: 1200px)';
function watchRoomy(fn: () => void): () => void {
  const m = window.matchMedia?.(ROOMY);
  m?.addEventListener('change', fn);
  return () => m?.removeEventListener('change', fn);
}
const isRoomy = () => window.matchMedia?.(ROOMY).matches ?? false;

// useNow is the time a range ends: it moves only with key, the list's address, so opening a call asks nothing new.
function useNow(key: string): Date {
  const clock = useRef<{ key: string; now: Date } | null>(null);
  if (clock.current?.key !== key) clock.current = { key, now: new Date() };
  return clock.current.now;
}

// A date or a time of the address as the range chip words it; text that is neither stays as it is, and the
// server says what is wrong with it.
const dateWords = (v: string) => (Number.isNaN(Date.parse(v)) ? v : utcStamp(v));

// What the search field's help says: what a plain word searches, the grammar by example, and the call id.
const SEARCH_HELP = (
  <>
    A plain word finds the calls whose operation starts with it. Type a term to filter, then Enter: <code>vendor:fake-a</code>, <code>-status:ok</code>, <code>tier:1</code>, <code>cost:&gt;0.01</code>,{' '}
    <code>since:2026-11-20</code>. A call id opens that call.
  </>
);

// Search is the toolbar's search field over the filter text, as the trace list's is. What is typed applies 300 ms
// after the last keystroke in place of the address (onApply with commit false), and Enter or leaving the field
// settles it (commit true): the screen then adds the one step to the history. Two things are this list's own.
// Text that holds a term or the start of one (status:error, since:2026-11-20, status:) or is a call id waits for
// the commit: a term half typed is no filter yet. A word with a colon whose key is no filter key (llama3:8b) is
// text to search for, as on the trace list. And onApply answers what is wrong with the text (a date that is
// none): it shows under the field, and nothing is applied. The field holds one small control, the kit's key menu:
// the plain words are the start of the operation's name (SEARCH_FIELD), and the start of a model or a caller is a
// term like any other (model:lar*), which the key menu starts and the help names.
function Search({ q, error, onApply, onOpen }: {
  q: string; error?: string;
  onApply(q: string, commit: boolean): string[]; onOpen(id: string): void;
}) {
  const field = SEARCH_FIELD;
  const shown = searchOf(q, field);
  const [text, setText] = useState(shown);
  const [seen, setSeen] = useState(shown);
  const [errors, setErrors] = useState<string[]>([]);
  if (seen !== shown) {
    setSeen(shown);
    // The address changed under the field (a saved view, Back, another field's term). Text that reads the same
    // stays as typed: a space at its end is the start of the next word.
    if (text.trim() !== shown) setText(shown);
  }
  const apply = useRef<(commit: boolean) => void>(() => undefined);
  apply.current = (commit) => {
    const typed = text.trim();
    // Nothing was typed since the address was read: the filter stays as it is written. A commit still ends the typing.
    if (typed === shown) {
      if (commit) setErrors(onApply(q, true));
      return;
    }
    const id = UUID.test(typed);
    if (!commit && (id || splitTerms(typed).some(startsTerm))) return;
    if (id) {
      setText(shown); // the id does not stay in the field
      onOpen(typed.toLowerCase());
      return;
    }
    // A key with its colon and no value (status:, what the key menu writes) is half a term: the field says so,
    // and nothing is applied or written to the address. It is not a value to search for.
    const bare = keyNeedsValue(typed);
    if (bare) {
      setErrors([bare]);
      return;
    }
    const next = withSearch(q, field, text);
    const problems = onApply(next, commit);
    setErrors(problems);
    if (problems.length) return;
    const kept = searchOf(next, field);
    if (kept !== typed) setText(kept); // typed terms are filters now, not the search
  };
  useEffect(() => {
    const t = setTimeout(() => apply.current(false), 300);
    return () => clearTimeout(t);
  }, [text]);
  return (
    <SearchField value={text} placeholder="Search calls" keyMenu={CALL_KEY_MENU} help={SEARCH_HELP}
      error={errors.join(' ') || error}
      onChange={(v) => {
        setText(v);
        setErrors([]); // they were about the text replaced
      }}
      onCommit={() => apply.current(true)} />
  );
}

const statusTerm = (t: string) => /^-?status:/.test(t);

export function Calls({ openId, query }: { openId?: string; query: URLSearchParams }): ReactElement {
  const session = useSession();
  const me = session.principal?.name ?? '';
  const place = placeFromUrl(query);
  // hrefOf is a place as the address writes it, with the open call kept; here is the address as it is, with
  // another call open or none: opening and closing a call keeps the hash query as it is.
  const hrefOf = (p: Place) => callHref(openId, placeParams(p));
  const here = (id: string | undefined) => callHref(id, [...query]);
  // The clock moves with the list's own address, not with the open call or the sort, which asks nothing new.
  const now = useNow(callHref(undefined, placeParams({ ...place, sort: undefined })));
  const list = useCallList(placeQuery(place, now));
  const [density, setDensity] = useDensity('calls');
  // go changes the list, as a new step of the history. The open call stays open, and so does the open view:
  // the page then differs from it, and the picker says so.
  const go = (patch: Partial<Place>) => navigate(hrefOf({ ...place, ...patch }));
  // The settings are read once, for the trace link; a failed read only leaves the link out.
  const settings = useApi<ApiObject>(SETTINGS);
  const traceUrl = (settings.data?.spec as SettingsSpec | undefined)?.observability?.trace_url;

  // The saved views of this page, and the open one: a name in both groups is open as the person's own.
  const views = useApi<ViewList>('/admin/v1/views');
  const everyPage = views.data?.views ?? [];
  const saved = everyPage.filter((v) => v.page === 'calls');
  const open = place.view === undefined ? undefined
    : saved.find((v) => v.name === place.view && v.owner === me) ?? saved.find((v) => v.name === place.view && v.owner === '');
  // A name in the address that no saved view of this page has (a link to a deleted view, a mistyped one, another
  // page's view) is not an open view, as on the trace list: the page shows the default one, and the address loses
  // the name in place, so Back does not return to it. The views have to have answered first.
  // had is the view this page had under a name: one a list it read held, or one saved here, with the list as it
  // was then (before). A view saved here is open before a list holds it, but only until the list is read again:
  // from then on the list decides, so a view deleted elsewhere since does not stay in the address. When the name
  // of a view the page had is let go, one line says the view was deleted; the filters stay as they are.
  const had = useRef<{ name: string; before?: ViewList } | undefined>(undefined);
  if (open) had.current = { name: open.name };
  const known = had.current?.name === place.view;
  const unknown = place.view !== undefined && !open && views.data !== undefined && !views.loading && !(known && had.current?.before === views.data);
  const view = unknown ? undefined : place.view;
  // The rest of the address stays as it is written, the open call too.
  const letGo = () => replaceHash(callHref(openId, [...query].filter(([k]) => k !== 'view')));
  useEffect(() => {
    if (!unknown) return;
    letGo();
    if (!known) return;
    had.current = undefined;
    toast(`The view ${place.view} was deleted.`);
  }, [unknown, openId, query]);
  // Changed since its view was opened: the filter or the range is not the view's. With no view open the view is
  // the default one, every call. All / Errors and a batch job are not part of a view, so they change nothing here.
  const dirty = view === undefined ? placeKey(place) !== placeKey({ q: '' }) : !!open && placeKey(place) !== placeKey(placeOfView(open));

  // outcome is read from the rows here, as the API filters rows; see callQuery. The API answers newest first and
  // takes no order, so a sort orders the calls loaded so far (sortCalls): the peek's neighbours and its position
  // follow the order on screen.
  const loaded = groupCalls(list.rows);
  const sort = sortOf(place.sort);
  const groups = sortCalls(loaded.filter((g) => !place.outcome || outcomeOf(g.latest) === place.outcome), place.sort);
  // In the order of time the rows sit under their day, so Started is the time alone; in another order the days
  // are mixed, and every row has its date.
  const byDay = sort.key === 'started';
  // The calls whose attempts show under them.
  const [attempts, setAttempts] = useState<ReadonlySet<string>>(new Set());
  const toggle = (id: string) => setAttempts((s) => {
    const next = new Set(s);
    if (!next.delete(id)) next.add(id);
    return next;
  });
  const phone = usePhone();
  const roomy = useSyncExternalStore(watchRoomy, isRoomy);
  // Every cost of the column has the digits the cheapest call shown needs, so the chips end at one edge.
  const digits = costDigits(groups.map((g) => g.cost));
  const cols = useColumns('calls', callColumns({ now, href: here, days: byDay, sortable: true, open: attempts, onToggle: toggle, nowrap: true, costDigits: digits, phone, beside: roomy }));

  // typing is the place a search being typed started from, and the address typing left. Each pause replaces the
  // address; the commit puts the first one back in its entry and adds the settled search after it.
  const typing = useRef<{ from: Place; at: string } | undefined>(undefined);
  // started ends the typing and answers where it started; undefined when another move (Back, a link) ended it.
  const started = (): Place | undefined => {
    const from = typing.current?.at === hrefOf(place) ? typing.current.from : undefined;
    typing.current = undefined;
    return from;
  };
  // search takes the filter text with what was typed: the page's own keys go to their places in the address, the
  // rest is q. Nothing is applied when an own key is wrong; what is wrong is the answer.
  const search = (text: string, commit: boolean): string[] => {
    const read = readText(text);
    if (read.errors.length) return read.errors;
    // Typed dates take the range's place, as picking a range takes theirs.
    const dated = read.view.since || read.view.until ? { range: undefined } : {};
    const at = hrefOf(place);
    const to = hrefOf({ ...place, ...read.view, ...dated });
    const from = started();
    if (!commit) {
      if (to === at) typing.current = from && { from, at };
      else {
        typing.current = { from: from ?? place, at: to };
        replaceHash(to);
      }
    } else if (from !== undefined && hrefOf(from) !== to) {
      replaceHash(hrefOf(from));
      navigate(to);
    } else if (to !== at) {
      if (from === undefined) navigate(to);
      else replaceHash(to);
    }
    return [];
  };
  // A call id typed in the search opens that call over the list as it was before the typing started.
  const openTyped = (id: string) => {
    const from = started();
    if (from) replaceHash(hrefOf(from));
    navigate(callHref(id, placeParams(from ?? place)));
  };

  // Errors is the calls that ended in an error, outcome:failed in the address. It drops the status terms, which
  // are an attempt's. The word is the status mark's and the Status filter's: one state, one word.
  const show: Show = place.outcome === 'failed' ? 'failed' : place.outcome || terms(place.q).some(statusTerm) ? 'other' : 'all';
  const setShow = (v: Show) => go({ q: terms(place.q).filter((t) => !statusTerm(t)).join(' '), outcome: v === 'failed' ? 'failed' : undefined });

  // The range: one of the four or all time, or the dates of a drill-through, which are one more option of the chip.
  const dates = place.since && place.until ? `${dateWords(place.since)} - ${dateWords(place.until)} UTC`
    : place.since ? `Since ${dateWords(place.since)} UTC` : place.until ? `Until ${dateWords(place.until)} UTC` : '';
  const options = RANGES.map(({ value, label }) => ({ value, label }));
  const ranges = dates ? [...options, { value: 'dates', label: dates, since: place.since, until: place.until }] : options;

  // The open call beside the list. Its place among the calls the list shows gives the peek its position and
  // its neighbours. Opening and closing add a step to the history; previous and next replace the address, so
  // Back leaves the peek and does not replay every call. The peek is not keyed by the call: it is one panel
  // while the call changes, and the call's own detail starts fresh for each id (CallView keys it).
  const at = openId ? groups.findIndex((g) => callId(g) === openId) : -1;
  const close = () => navigate(here(undefined));
  // A row with no id cannot be opened: a move steps over it to the nearest call that can.
  const before = at > 0 ? groups.slice(0, at).findLast((g) => callId(g)) : undefined;
  const after = at >= 0 ? groups.slice(at + 1).find((g) => callId(g)) : undefined;
  const peek = openId && (
    // The row's name stands in the bar while the call is read: the operation, as the row's own link says it.
    // Its cost has the digits the Cost column has, so the panel and the row beside it say one amount. A call that
    // is no row of the list (older than the range, filtered out, opened by its id) has no row to agree with: the
    // digits were read from other calls, and its cost is money's own text.
    <CallPanel id={openId} traceUrl={traceUrl} onClose={close} costDigits={at >= 0 ? digits : undefined} name={at >= 0 ? groups[at].latest.operation || openId : undefined}
      position={at >= 0 ? `${count(at + 1)} of ${count(groups.length)}` : undefined}
      onPrev={before ? () => replaceHash(here(callId(before))) : undefined}
      onNext={after ? () => replaceHash(here(callId(after))) : undefined} />
  );
  // What the toolbar says in one line beside the open call: the view and the range.
  const viewName = view === undefined ? ALL : viewWords(view);
  const range = rangeOf(place);
  const rangeName = dates ? shortRange(place.since, place.until) || dates : range.label;

  // What the list says with no row. Two things narrow it: the filter (the search, the chips, the scope), which
  // ListBody words itself with "Clear filters", and the range or the dates. "Clear filters" clears the filter
  // and leaves the view, the range and the sort.
  const searched = !!(place.q || place.job_id);
  const dated = !!(place.since || place.until);
  const ranged = dated || range.value !== 'all';
  const onlyFailed = !searched && place.outcome === 'failed';
  const none = !groups.length && !list.next && !list.loading && !list.error && !list.refused;
  // A range with no call in it is not a project with no call: before the page says "No calls yet", it asks for
  // one call of any time. Only an empty list with a range and no filter asks. An answer with a call, or no
  // answer, is the narrowed state; the first-run state is said only when the ledger is known to be empty.
  const probing = none && ranged && !searched && !place.outcome;
  const any = useApi<CallList>(probing ? '/admin/v1/calls' : null, { limit: 1 });
  const outside = probing && !any.loading && (any.error !== undefined || (any.data?.calls ?? []).length > 0);
  const where = rangeWords(place, now);
  // A first page the server refused (400) with no row of the list before left on screen is a state of its own:
  // the server's sentence in the list's place, and the way back to a range it takes. It is for an address whose
  // dates may be what was refused (since=yesterday), or that holds nothing else to refuse. A refused filter with
  // no dates beside it stays what it was: "No calls match" with "Clear filters", its sentence under the search.
  const refusedRange = list.refused !== undefined && !groups.length && (dated || !searched);
  let empty: ListEmpty;
  if (refusedRange) {
    empty = {
      icon: 'warn', title: searched ? 'This list was refused' : 'This range was refused', body: refusedLine(list.refused),
      action: <Button onClick={() => go({ range: undefined, since: undefined, until: undefined })}>Reset the range</Button>,
    };
  } else if (list.next) {
    const n = loaded.length;
    empty = {
      icon: 'filter', title: `None of the latest ${count(n)} ${n === 1 ? 'call' : 'calls'} ${onlyFailed ? 'ended in an error' : 'match these filters'}`,
      body: 'Older calls are not loaded yet.', action: <Button held={list.loading} onClick={list.more}>Load more</Button>,
    };
  } else if (onlyFailed) {
    empty = {
      icon: 'check-circle', title: 'No errors', body: `None of the calls ${where || 'of this project'} ended in an error.`,
      action: <Button onClick={() => go({ outcome: undefined })}>Show all calls</Button>,
    };
  } else if (outside) {
    // The way on is the longest range, and from there all time.
    const wider = !place.since && !place.until && range.value === LONG ? { range: 'all', label: 'Show all time' } : { range: LONG, label: 'Show the last 30 days' };
    empty = {
      icon: 'cal', title: place.since || place.until ? 'No calls in this range' : `No calls ${where}`,
      body: 'This project has calls outside this range.',
      action: <Button onClick={() => go({ range: wider.range, since: undefined, until: undefined })}>{wider.label}</Button>,
    };
  } else {
    empty = {
      icon: 'calls', title: 'No calls yet', body: 'Calls made through the gateway are listed here, newest first.',
      ...FIRST_CALL,
    };
  }
  const filtered = !refusedRange && !list.next && !onlyFailed && (searched || !!place.outcome);
  // first is the page before any call: no row, nothing that narrows the list and nothing more to load. Its
  // empty state offers "Send a call" itself, so the header does not offer it a second time; and while the first
  // page loads, or when it failed, the header waits too. The button comes with the rows, and stays over a range
  // the server refused.
  const first = !groups.length && !list.next && !onlyFailed && !filtered && !outside && !refusedRange;

  const clearFilters = () => go({ q: '', outcome: undefined, job_id: undefined });
  const toolbar = (
    <Toolbar label="Calls" filters={show === 'failed' ? 1 : 0} onClear={clearFilters} end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}
      summary={`${viewName} · ${rangeName}`} onSummary={close}>
      <Segmented<Show> className="pk-hide" label="Scope" value={show} onChange={setShow}
        options={[{ value: 'all', label: 'All' }, { value: 'failed', label: 'Errors' }]} />
      <ViewPicker views={saved.map((v) => ({ name: v.name, owner: v.owner, preset: isPreset(v) }))} me={me} canChange={can(session, 'change')}
        current={view} dirty={dirty} defaultLabel={ALL} onDefault={() => navigate(callHref(openId, []))} error={views.error}
        // A name is one view on every page, and the person's own opens before a shared one: a name another
        // page's view has would replace that view, or open in its place there.
        taken={(name) => {
          const other = everyPage.find((v) => v.name === name && v.page !== 'calls');
          return other && `${viewWords(name)} is ${other.page === 'dashboard' ? 'a dashboard' : other.page === 'analytics' ? 'a saved chart view' : `a view of the ${other.page} page`}. Pick another name.`;
        }}
        onPick={(name, shared) => {
          const v = saved.find((x) => x.name === name && (shared ? x.owner === '' : x.owner === me));
          if (v) navigate(hrefOf(placeOfView(v)));
        }}
        // The picker asks before it replaces a view of this page; "Save changes" writes over the open one. Each
        // write says what this page read (saveView, deleteView), so a view someone stored since is not replaced or
        // deleted unseen; refused, the list is read again.
        onSave={async (name, shared, how) => {
          await saveView({ name, shared, page: 'calls', query: viewSpec(place) }, how, saved).catch((e: unknown) => {
            // The open view is gone and the picker says so: the address lets go of it here, with no second line.
            if (e instanceof ViewGone && name === place.view) letGo();
            throw e;
          }).finally(views.reload);
          had.current = { name, before: views.data };
          toast(`Saved the view ${name}.`);
          go({ view: name });
        }}
        onDelete={async (name, shared) => {
          const deleted = await deleteView({ name, shared, page: 'calls' }, saved).finally(views.reload);
          toast(deleted ? `Deleted the view ${name}.` : `The view ${name} was already deleted.`);
          // A name in both groups is open as the person's own.
          if (name === place.view && shared === !saved.some((v) => v.name === name && v.owner === me)) go({ view: undefined });
        }} />
      <RangeChip label="Time range" value={dates ? 'dates' : range.value} options={ranges}
        onCustom={(since, until) => go({ range: undefined, since, until })}
        onChange={(r) => r !== 'dates' && go({ range: r === '24h' ? undefined : r, since: undefined, until: undefined })} />
      <Search q={place.q} error={refusedRange ? undefined : refusedLine(list.refused)} onApply={search} onOpen={openTyped} />
      {/* The field shows one term of the filter: that one has no chip. Another term of its shape is a chip. The
          builder's text starts with q, so a term has the place there it has in q. */}
      <FilterBuilder label="Add filter" fields={CALL_FIELDS} value={textOf({ q: place.q, job_id: place.job_id })}
        inSearch={(_term, at) => at === searchPlace(place.q, SEARCH_FIELD)}
        onChange={(text) => {
          const read = readText(text);
          go({ q: read.view.q, job_id: read.view.job_id });
        }} />
    </Toolbar>
  );

  // The footer is the count, then the range, as every list's is: "46 calls · In the last 24 hours". The API counts no
  // total, so while older calls can be loaded ListBody says how many are loaded, and its button is "Load more".
  // The zone is said once: by the header of Started on a wide screen, and by the footer on a phone, whose cards
  // have no header. A day row is the day alone. Beside an open call the footer has the keys that walk the list.
  const nouns: [string, string] = place.outcome === 'failed' ? ['call with an error', 'calls with an error'] : ['call', 'calls'];
  const ranged1 = where ? where[0].toUpperCase() + where.slice(1) : '';
  const foot = phone ? [ranged1, 'Times in UTC'].filter(Boolean).join(' · ') : ranged1;

  return (
    <div className="calls-page">
      <SectionHeader tab="calls" actions={first ? undefined : <SendCall header />} />
      <PeekLayout toolbar={toolbar} peek={peek || undefined}>
        <ListBody label="Calls" noun={nouns} density={density}
          // The skeleton stands in while a page loads and no call shows: the first page, or a new filter over
          // rows the outcome kept none of. "Load more" from the empty list keeps its place and holds its button.
          // It stays while an empty range asks whether the project has a call at all.
          loading={(list.loading && !groups.length && !list.next) || (probing && any.loading)}
          // A refused filter is said under the search field, not in the list's place; a refused range, with
          // nothing on screen, is the empty state above.
          error={list.error} onRetry={list.retry}
          count={groups.length} filtered={filtered} onClear={clearFilters} empty={empty}
          // After "Load more" ListBody puts the focus on the first call the page brought.
          onMore={list.next ? list.more : undefined} busy={list.loading}
          footer={footOf(foot, at >= 0)}>
          <DataTable label="Calls" rows={groups} columns={cols.columns} rowKey={(g) => callId(g) || String(groups.indexOf(g))} stickyHeader density={density} phoneOneLine
            groupBy={byDay ? (g) => callDay(g, now) : undefined}
            // The rows come ordered (sortCalls): the table shows the sort and hands a header press to the address.
            serverSort sort={sort} onSort={(next: Sort) => go({ sort: sortParam(next) })}
            onRowClick={(g) => { if (callId(g)) navigate(here(callId(g))); }} activeKey={openId}
            subRows={(g) => (g.rows.length > 1 && attempts.has(callId(g)) ? <CallAttempts g={g} href={here(callId(g))} /> : undefined)} />
        </ListBody>
      </PeekLayout>
    </div>
  );
}
