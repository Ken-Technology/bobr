// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The trace list's data side: the list's address and request, the paged lists of traces, sessions
// and users, the trace and span measures Analytics offers, and the drill-through from an Analytics row
// to the trace list. The app never parses the trace filter: it only writes terms with termOf.
import { useCallback, useEffect, useRef, useState } from 'react';
import { api, ApiError, type Query } from '../../api/client';
import type { components } from '../../api/schema';
import { utcStamp, utcWhen } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { href } from '../../shell/route';
import type { Sort } from '../../ui/DataTable';
import { shortRange } from '../../ui/RangeChip';
import { BYS, type Filter, measureLabel, OTHER, type QuerySpec, termOf, type Unit } from '../analytics/analytics';
import { stamp } from '../calls/calls';

type S = components['schemas'];
export type TraceSummary = S['TraceSummary'];
export type SessionSummary = S['SessionSummary'];
export type SessionDetail = S['SessionDetail'];
export type SessionTrace = S['SessionTrace'];
export type UserSummary = S['UserSummary'];
export type UserDetail = S['UserDetail'];
export type TraceTextMatch = S['TraceTextMatch'];
export type TraceGrain = 'traces' | 'spans';

// ALL_TIME is the range with no start: every trace the project keeps.
export const ALL_TIME = 'all';
export const PAGE = 50; // a list asks for 50 rows a page and pages on with cursor
const HOUR = 3_600_000;
const STEP: Record<string, number> = { hour: HOUR, day: 24 * HOUR, week: 168 * HOUR };
const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');

// traceTokens is a trace's tokens, its five counts summed, as the tokens filter key counts them.
export function traceTokens(t: TraceSummary): number {
  return t.input_tokens + t.cache_read_tokens + t.cache_write_tokens + t.reasoning_tokens + t.output_tokens;
}

// summaryStatus is a trace's one status as its list row tells it, so the row and the opened trace never say two
// things. The opened trace reads it from its steps (traceStatus, TraceBody.tsx): it recovered when no top step
// failed itself and a step under them did. The summary says the same as a fact, root_status: a failed trace
// whose top steps did not fail went on after the steps that did. A server from before that field sends none,
// and the row then reads the names of the steps that failed, as it always did: a failed trace whose own name
// is not among them went on, and one whose name is among them, or that names no failed step, failed itself.
// That is a guess, wrong when a trace is named apart from its root span. This is the row's mark only: the
// server's status, which the filter and the counts ask, still calls both an error.
export function summaryStatus(t: Pick<TraceSummary, 'status' | 'name' | 'failed_steps' | 'root_status'>): string {
  if (t.status !== 'error') return t.status;
  if (t.root_status) return t.root_status === 'ok' ? 'recovered' : 'error';
  return t.failed_steps.length > 0 && !t.failed_steps.includes(t.name) ? 'recovered' : 'error';
}

// failedIn is the step a trace failed in, and how many more steps failed: what the red chip after a trace's name
// says. The server names the step (first_failed_step: the deepest failed step, then the earliest, the one the
// opened trace's own sentence names) and counts the failed steps (errors). A server from before that field
// sends only the failed steps' names, in the order of the alphabet: the first of them stands in, and the
// names are counted. undefined for a trace no step of which failed.
export function failedIn(t: Pick<TraceSummary, 'errors' | 'failed_steps' | 'first_failed_step'>): { step: string; more: number } | undefined {
  if (t.first_failed_step) return { step: t.first_failed_step, more: Math.max(0, t.errors - 1) };
  return t.failed_steps.length ? { step: t.failed_steps[0], more: t.failed_steps.length - 1 } : undefined;
}

// FailedTrace is what a session's or a user's status reads of one of its traces.
export type FailedTrace = Pick<TraceSummary, 'status' | 'name' | 'failed_steps' | 'root_status' | 'errors'>;

// worstStatus is the one status of a session or a user: the worst of its traces, by the mapping the trace list
// gives a row (summaryStatus), so a session whose only failing trace went on after its failed step is amber
// "Recovered" in the sessions list, as that trace is in the trace list, and never a red cross over it. errors
// is the record's count: the failed steps of its traces, and for a session its failed calls outside any trace.
// traces are the failing traces of the record that are at hand. One that failed itself makes it an error.
// When every error is a failed step of a trace that went on, it recovered. Errors the traces at hand do not
// account for are a failed call outside any trace, or a trace not read yet: undefined, and the caller says
// which (ErrorsMark, scopeStatus.tsx).
export function worstStatus(errors: number, traces: FailedTrace[] | undefined): 'ok' | 'recovered' | 'error' | undefined {
  if (errors <= 0) return 'ok';
  const failing = (traces ?? []).filter((t) => t.status === 'error');
  if (failing.some((t) => summaryStatus(t) === 'error')) return 'error';
  return failing.length > 0 && failing.reduce((n, t) => n + t.errors, 0) >= errors ? 'recovered' : undefined;
}

// RANGES are the ranges the trace, session and user lists share with the call list: four that end now, and all
// time, which has no start (hours 0). The address names one under range=; none is the last 24 hours.
export const RANGES = [
  { value: '1h', label: '1 hour', hours: 1 }, { value: '24h', label: '24 hours', hours: 24 },
  { value: '7d', label: '7 days', hours: 168 }, { value: '30d', label: '30 days', hours: 720 },
  { value: ALL_TIME, label: 'all time', hours: 0 },
];
// RANGE_OPTIONS are the ranges as the toolbar's chip names them, in its order; the chip adds its custom range.
export const RANGE_OPTIONS = [
  { value: '1h', label: 'Last hour' }, { value: '24h', label: 'Last 24 hours' },
  { value: '7d', label: 'Last 7 days' }, { value: '30d', label: 'Last 30 days' }, { value: ALL_TIME, label: 'All time' },
];
export const NEWEST = '-started_at';
export const ORDERS = [
  { value: '-started_at', label: 'Newest' }, { value: 'started_at', label: 'Oldest' }, { value: '-cost_usd', label: 'Cost' },
  { value: '-duration_ms', label: 'Duration' }, { value: '-errors', label: 'Errors' },
];

// rangeSince is the start of a range ending now; an unknown range is 24 hours. All time has no start: undefined.
export function rangeSince(range: string | null, now: Date): string | undefined {
  const hours = (RANGES.find((r) => r.value === range) ?? RANGES[1]).hours;
  return hours ? iso(now.getTime() - hours * HOUR) : undefined;
}

// rangeView is the range an address shows, for the toolbar's chip and the words of the page: its dates when it has
// any (a drill-through, a custom range), else the range it names, else the last 24 hours. value is the chip's
// pick ('dates' for dates) and options the chip's list, with the dates as one more row. label names it as the
// chip does ("Last 24 hours", "Dec 21 to 27"). tail ends a sentence that counts rows: "in the last 24 hours",
// "from Dec 21 to 27", "since Dec 21"; nothing for all time, where the rows are simply all there are.
export function rangeView(p: { range?: string | null; since?: string; until?: string }) {
  const dates = p.since && p.until ? `${utcStamp(p.since)} - ${at(p.until)}` : p.since ? `Since ${at(p.since)}` : p.until ? `Until ${at(p.until)}` : '';
  const named = RANGE_OPTIONS.find((r) => r.value === p.range) ?? RANGE_OPTIONS[1];
  if (!dates) {
    return { dated: false, value: named.value, options: RANGE_OPTIONS, label: named.label, tail: named.value === ALL_TIME ? '' : `in the ${named.label.toLowerCase()}` };
  }
  const short = shortRange(p.since, p.until) || dates;
  const tail = /^(Since|Until) /.test(short) ? short[0].toLowerCase() + short.slice(1) : `${short.includes(' to ') ? 'from' : 'on'} ${short}`;
  return { dated: true, value: 'dates', options: [...RANGE_OPTIONS, { value: 'dates', label: dates, since: p.since, until: p.until }], label: short, tail };
}

// counted is a list's rows with its range in words, as [one, many]: "trace in the last 24 hours", "traces in the last
// 24 hours".
export function counted(one: string, many: string, tail: string): [string, string] {
  return [`${one} ${tail}`.trim(), `${many} ${tail}`.trim()];
}

// footWords is what a list's footer says after its count, the range as a sentence: "In the last 24 hours", as the call
// list's footer has it, so every list reads "30 traces · In the last 24 hours", and "50 loaded · In the last 24
// hours" while more can be loaded. Nothing for all time.
export const footWords = (tail: string): string => tail && tail[0].toUpperCase() + tail.slice(1);

// timeOf is the address's since or until as the API takes it, by the call list's own rule: a date with no time
// ("2025-03-01") is its UTC midnight. One Date.parse cannot read is left out.
export function timeOf(query: URLSearchParams, key: 'since' | 'until'): string | undefined {
  const v = query.get(key);
  return v && !Number.isNaN(Date.parse(v)) ? stamp(v) : undefined;
}

// listQuery is the list request of an address: since and until when it has either, else the range's
// since (none for all time); the order (newest first by default) and the filter as q.
export function listQuery(query: URLSearchParams, now: Date): Query {
  const [since, until] = [timeOf(query, 'since'), timeOf(query, 'until')];
  const order = ORDERS.find((o) => o.value === query.get('order'))?.value ?? NEWEST;
  const window = since || until ? { since, until } : { since: rangeSince(query.get('range'), now) };
  return { q: query.get('q') || undefined, ...window, order, limit: PAGE };
}

// The list's address: its filter, its dates or range, its order and the open saved view, then the trace
// open beside the list (peek), that trace's step (span), the step's tab and how the steps are drawn (layout).
// layout is how the open trace's steps are drawn (timeline, graph; the tree is written as nothing). The trace's
// own page calls it view=, which here is the open saved view's name.
export interface ListParams { q?: string; since?: string; until?: string; order?: string; range?: string; view?: string; peek?: string; span?: string; tab?: string; layout?: string }
const LIST_KEYS = ['q', 'since', 'until', 'order', 'range', 'view', 'peek', 'span', 'tab', 'layout'] as const;

// listParams reads the address. A since or until Date.parse cannot read is left out, as the request leaves it out.
export function listParams(query: URLSearchParams): ListParams {
  const p: ListParams = {};
  for (const k of LIST_KEYS) p[k] = query.get(k) || undefined;
  return { ...p, since: timeOf(query, 'since'), until: timeOf(query, 'until') };
}

// listHref is the trace list's address, each value encoded and only when set.
export function listHref(p: ListParams): string {
  const q = LIST_KEYS.filter((k) => p[k]).map((k) => `${k}=${encodeURIComponent(p[k]!)}`).join('&');
  return '#/traces' + (q ? '?' + q : '');
}

// The table's sort for each order the server has. Cost, duration and errors have one direction.
const SORTS: Record<string, Sort> = {
  '-started_at': { key: 'started', dir: 'desc' }, started_at: { key: 'started', dir: 'asc' },
  '-cost_usd': { key: 'cost', dir: 'desc' }, '-duration_ms': { key: 'duration', dir: 'desc' }, '-errors': { key: 'errors', dir: 'desc' },
};
const ORDER_OF: Record<string, string> = { cost: '-cost_usd', duration: '-duration_ms', errors: '-errors' };

// sortOf is the sort the table shows for an order: newest first for none or one it does not know.
export function sortOf(order: string | undefined): Sort {
  return order !== undefined && Object.hasOwn(SORTS, order) ? SORTS[order] : SORTS[NEWEST];
}

// orderOf is the order a header press asks for; undefined is newest first, the address's default. from is
// the order the list has, when the caller knows it: the table starts a column it was not sorted by at
// ascending, so without from a first press on Started from Cost would ask the oldest first.
export function orderOf(s: Sort, from?: string): string | undefined {
  if (s.key === 'started') return s.dir === 'asc' && sortOf(from).key === 'started' ? 'started_at' : undefined;
  return Object.hasOwn(ORDER_OF, s.key) ? ORDER_OF[s.key] : undefined;
}

// listKey is what the list shows of an address, as one text: its filter, its order and its dates or range,
// each default (newest first, 24 hours, a range the address cannot name) as nothing. The open view and the
// trace open beside the list are not part of it. Two addresses with one key show the same list, which is how
// a page knows it was changed since its view was opened.
export function listKey(p: ListParams): string {
  const dated = !!(p.since || p.until);
  return listHref({
    q: p.q, since: p.since, until: p.until, order: p.order === NEWEST ? undefined : p.order,
    range: !dated && p.range !== '24h' && RANGES.some((r) => r.value === p.range) ? p.range : undefined,
  });
}

// EPOCH is the start a saved view keeps for all time: a view's window is a duration (1h, 7d), and a view with
// neither a window nor dates keeps the range of the page it is opened on, so "all time" is a start no trace is
// older than.
const EPOCH = '1970-01-01T00:00:00Z';

// viewQuery is what a saved view keeps of the address. measures holds traces because the view check needs
// one known measure; the list reads the rest. A view takes window or since and until, never both.
export function viewQuery(p: ListParams): QuerySpec {
  const time = p.since || p.until ? { ...(p.since ? { since: p.since } : {}), ...(p.until ? { until: p.until } : {}) }
    : p.range === ALL_TIME ? { since: EPOCH } : { window: p.range ?? '24h' };
  return { measures: ['traces'], ...(p.q ? { where: p.q } : {}), order: p.order ?? NEWEST, ...time };
}

// viewParams is the address a saved view opens. The defaults (newest first, 24 hours) are written as
// nothing; a window that is not one of the ranges opens the default range. A view saved with no range and
// no dates has none to open: it keeps those of now, the address the page is on, when the caller gives it.
export function viewParams(v: { name: string; query: QuerySpec }, now?: ListParams): ListParams {
  const q = v.query;
  const ranged = !!(q.window || q.since || q.until);
  // A view saved on all time opens all time.
  if (q.since === EPOCH && !q.until && !q.window) return { q: q.where || undefined, order: q.order && q.order !== NEWEST ? q.order : undefined, range: ALL_TIME, view: v.name };
  return {
    q: q.where || undefined, order: q.order && q.order !== NEWEST ? q.order : undefined,
    range: ranged ? (q.window && q.window !== '24h' && RANGES.some((r) => r.value === q.window) ? q.window : undefined) : now?.range,
    since: ranged ? q.since || undefined : now?.since, until: ranged ? q.until || undefined : now?.until, view: v.name,
  };
}

// viewPath is a view's address: /admin/v1/views/{name}, with ?shared=true for a shared one.
export function viewPath(name: string, shared: boolean): string {
  return `/admin/v1/views/${encodeURIComponent(name)}${shared ? '?shared=true' : ''}`;
}

// matchHref opens a trace at the step a text match names: its span id, else its call id.
export function matchHref(traceId: string, m: TraceTextMatch): string {
  return `${href('traces', 't', traceId)}?span=${encodeURIComponent(m.span_id || m.call_id || '')}`;
}

// tagNote is what a tag's chip says when asked: the word is the app's own ("beta"), and says nothing by itself.
export const tagNote = (tag: string): string => `The app tagged this trace "${tag}".`;

// at is the date and the minute in UTC, labeled, for a time on its own: "Nov 20, 14:03 UTC". when is
// a list's time in UTC under a head that says so: the time of day today, else "Nov 20, 14:03".
export const at = (t: string) => `${utcStamp(t)} UTC`;
export const when = (t: string, now: Date) => utcWhen(t, now);

const DAY = 24 * HOUR;
const utcDay = (ms: number) => new Date(ms).toISOString().slice(0, 10);

// dayOf is the UTC day a time falls on, as the list's group rows name it: "Today, Nov 24", "Yesterday,
// Nov 23", then the date alone, "Nov 22".
export function dayOf(t: string, now: Date): string {
  const date = utcStamp(t).split(', ')[0];
  const day = utcDay(Date.parse(t));
  if (day === utcDay(now.getTime())) return `Today, ${date}`;
  return day === utcDay(now.getTime() - DAY) ? `Yesterday, ${date}` : date;
}

// usePaged reads a list route's pages: the first for a new query, the next on more(). The rows shown stay
// until a new query's first page answers. They stay too when the server refuses the query (400: a filter it
// cannot read), with no next page, as theirs belongs to the old query; the page says the refusal. Any other
// failure of a first page takes them away: they answered another query, and the error stands in their place.
// A later page that fails keeps the rows. An answer to an older request is dropped.
// A page belongs to the query it was asked with (key). From the draw a new query comes in until its first page
// answers, the page on screen is the old query's: its rows stay, and it is loading, with no next page and no
// error. So a caller that reads next in that draw (an effect that loads the pages that are left) never asks the
// new query with the old one's cursor.
interface Paged<T> { key: string; rows: T[]; next: string; loading: boolean; error?: unknown; failed?: string }

export function usePaged<T>(path: string, query: Query, field: string) {
  const key = JSON.stringify([path, query]);
  const [page, setPage] = useState<Paged<T>>({ key, rows: [], next: '', loading: true });
  const seq = useRef(0);
  const load = useCallback((cursor: string) => {
    const id = ++seq.current;
    setPage((p) => (p.key === key ? { ...p, loading: true, error: undefined } : { key, rows: p.rows, next: '', loading: true }));
    api.get<Record<string, unknown>>(path, { ...query, cursor: cursor || undefined }).then(
      (a) => seq.current === id && setPage((p) => ({
        key, rows: [...(cursor ? p.rows : []), ...((a[field] as T[] | undefined) ?? [])], next: String(a.next_cursor ?? ''), loading: false,
      })),
      (error: unknown) => seq.current === id && setPage((p) => ({
        ...p, key, rows: cursor || (error instanceof ApiError && error.status === 400) ? p.rows : [], next: cursor ? p.next : '', loading: false, error, failed: cursor,
      })),
    );
    // key holds path and query, so a new load comes only when one of them changes.
  }, [key]);
  useEffect(() => {
    load('');
    return () => {
      seq.current++;
    };
  }, [load]);
  const { rows, next, loading, error, failed }: Paged<T> = page.key === key ? page : { key, rows: page.rows, next: '', loading: true };
  return { rows, next, loading, error, failed, more: () => load(next), retry: () => load(failed ?? '') };
}

// The trace and span measures, in the order Analytics offers them after its own.
const CATALOG: [string, Unit, TraceGrain][] = [
  ['traces', 'count', 'traces'], ['failed_traces', 'count', 'traces'], ['trace_error_rate', 'ratio', 'traces'],
  ['trace_cost_usd', 'usd', 'traces'], ['cost_per_trace_usd', 'usd', 'traces'], ['sessions', 'count', 'traces'],
  ['users', 'count', 'traces'], ['cost_per_session_usd', 'usd', 'traces'], ['cost_per_user_usd', 'usd', 'traces'],
  ['trace_duration_p50_ms', 'ms', 'traces'], ['trace_duration_p95_ms', 'ms', 'traces'], ['steps_per_trace', 'count', 'traces'],
  ['trace_input_tokens', 'count', 'traces'], ['trace_output_tokens', 'count', 'traces'], ['spans', 'count', 'spans'],
  ['failed_spans', 'count', 'spans'], ['span_error_rate', 'ratio', 'spans'], ['tool_calls', 'count', 'spans'],
  ['failed_tool_calls', 'count', 'spans'], ['tool_error_rate', 'ratio', 'spans'], ['retrievals', 'count', 'spans'],
  ['step_latency_p50_ms', 'ms', 'spans'], ['step_latency_p95_ms', 'ms', 'spans'], ['step_latency_p99_ms', 'ms', 'spans'],
];
export const TRACE_MEASURES = CATALOG.map(([name, unit, grain]) => ({ name, label: measureLabel(name), unit, grain }));
const DIMS: Record<TraceGrain, string[]> = {
  traces: ['trace_name', 'user', 'session', 'tenant', 'environment', 'release'],
  spans: ['span_name', 'span_type', 'tool', 'agent', 'service', 'environment', 'status', 'level', 'operation', 'model'],
};
export const TRACE_BYS = (['traces', 'spans'] as const).flatMap((grain) =>
  DIMS[grain].map((name) => ({ name, label: name.replace(/_/g, ' '), grain })));

export const traceMeasure = (name: string) => TRACE_MEASURES.find((m) => m.name === name);

// byFor is the dimension a measure keeps: by when the measure's grain has it, else the grain's first.
// A measure of task 20's keeps a by of task 20's, and goes back to the first for a trace dimension.
export function byFor(measure: string, by: string): string {
  const g = traceMeasure(measure)?.grain;
  const dims = g ? DIMS[g] : BYS.map((b) => b.name);
  return dims.includes(by) ? by : dims[0];
}

// bysOf is the dimensions of a trace or span measure's grain; undefined for a measure of task 20's.
export function bysOf(measure: string) {
  const g = traceMeasure(measure)?.grain;
  return g && TRACE_BYS.filter((b) => b.grain === g);
}

// traceView is the Analytics view of an address whose measure is a trace or span measure, which
// viewFrom does not read: that measure, by when its grain has it, else the grain's first dimension.
export function traceView<V extends { measure: string; by: string }>(v: V, query: URLSearchParams): V {
  const m = query.get('measure') ?? '';
  return traceMeasure(m) ? { ...v, measure: m, by: byFor(m, query.get('by') ?? v.by) } : v;
}

// traceSpecs sends the queries of a trace or span measure on its grain.
export function traceSpecs<T extends { series: QuerySpec; table: QuerySpec }>(s: T, measure: string): T {
  const grain = traceMeasure(measure)?.grain;
  return grain ? { ...s, series: { ...s.series, grain }, table: { ...s.table, grain } } : s;
}

// TRACE_KEY is the trace filter key of each dimension; status only for the value error.
const TRACE_KEY: Record<TraceGrain, Record<string, string>> = {
  traces: { trace_name: 'name', user: 'user', session: 'session', tenant: 'tenant', release: 'release', environment: 'env' },
  spans: {
    span_name: 'step', span_type: 'type', tool: 'tool', agent: 'agent', operation: 'operation', model: 'model',
    trace_id: 'trace_id', user: 'user', session: 'session', environment: 'env', status: 'status',
  },
};
export const traceKey = (grain: TraceGrain, dimension: string): string | undefined =>
  Object.hasOwn(TRACE_KEY[grain], dimension) ? TRACE_KEY[grain][dimension] : undefined;

// MEASURE_TERMS are the terms a measure that counts failures or one span type adds.
const MEASURE_TERMS: Record<string, string> = {
  failed_traces: 'status:error', trace_error_rate: 'status:error', failed_spans: 'status:error', span_error_rate: 'status:error',
  tool_calls: 'type:tool', failed_tool_calls: 'type:tool status:error', tool_error_rate: 'type:tool status:error',
  retrievals: 'type:retriever',
};

// traceDrillHref is the trace list of an Analytics row or chart point of a trace or span measure: q is a
// term per filter of the answer, a term per by dimension of the row (none for _other), then the
// measure's terms, each key mapped to the trace filter's; one with no trace key is left out. The window
// is the page's; a chart point, or a time key in by, narrows it to its bucket.
export function traceDrillHref(o: {
  measure: string; by: string[]; keys: string[]; filters: Filter[]; since: string; until: string;
  bucket?: { start: string; interval: string };
}): string {
  const grain = traceMeasure(o.measure)?.grain ?? 'traces';
  let { since, until } = o;
  const narrow = (start: string, interval: string) => {
    since = iso(Date.parse(start));
    until = iso(Date.parse(start) + STEP[interval]);
  };
  const term = (f: Filter, key: string | undefined) =>
    key && (grain === 'traces' || key !== 'status' || (!f.negate && f.values.every((v) => v === 'error'))) ? termOf({ ...f, key }) : '';
  const terms = o.filters.map((f) => term(f, grain === 'traces' ? f.key : traceKey(grain, f.key)));
  o.by.forEach((dim, i) => {
    const key = o.keys[i] ?? '';
    if (Object.hasOwn(STEP, dim)) narrow(key, dim);
    else if (key !== OTHER) terms.push(term({ key: dim, op: 'eq', values: [key] }, traceKey(grain, dim)));
  });
  terms.push(lookup(MEASURE_TERMS, o.measure) ?? '');
  if (o.bucket) narrow(o.bucket.start, o.bucket.interval);
  return listHref({ q: [...new Set(terms.filter(Boolean))].join(' '), since, until });
}
