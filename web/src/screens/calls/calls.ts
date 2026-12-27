// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The call list's pure parts: grouping ledger rows into calls, the filter text and the list
// request's query, the trace link, the words for an error kind and a finish reason, and an attempt's
// thinking level in words.
import type { Query } from '../../api/client';
import type { components } from '../../api/schema';
import type { CallRow, ModelThinking } from '../../api/types';
import { type Facet, parseFilter } from '../../ui/filter';
import { LEVEL_WORDS } from '../../ui/ThinkingSelect';

// CallGroup is one call in the list. latest is the call's first row in the list, which is its
// latest attempt since the ledger answers newest first, and first its last row, the earliest attempt
// loaded; rows are its loaded rows in attempt order; cost is the sum over them, since a failed
// attempt the vendor billed carries a cost too.
export interface CallGroup { latest: CallRow; first: CallRow; cost: number; rows: CallRow[] }

// groupCalls is one group per call_id, in the order of each call's first row.
export function groupCalls(rows: CallRow[]): CallGroup[] {
  const by = new Map<string, CallGroup>();
  rows.forEach((r, i) => {
    const key = r.call_id || r.id || `row-${i}`;
    const g = by.get(key);
    if (g) {
      g.cost += r.cost_usd ?? 0;
      g.first = r;
      g.rows.unshift(r);
    } else {
      by.set(key, { latest: r, first: r, cost: r.cost_usd ?? 0, rows: [r] });
    }
  });
  const groups = [...by.values()];
  for (const g of groups) g.rows.sort((a, b) => (a.attempt ?? 0) - (b.attempt ?? 0));
  return groups;
}

const at = (iso?: string) => (iso ? Date.parse(iso) : NaN);

// span is a call's latency: from its first attempt's start to the end of its last one.
export function span(first: CallRow, last: CallRow): number {
  const ms = at(last.started_at) + (last.latency_ms ?? 0) - at(first.started_at);
  return Number.isNaN(ms) ? (last.latency_ms ?? 0) : ms;
}

const OUTCOMES: Record<string, string> = { ok: 'ok', error: 'failed', refused: 'refused' };

// outcomeOf is how a call ended, from its last attempt: ok, failed or refused.
export function outcomeOf(last: CallRow): string {
  return OUTCOMES[last.status ?? ''] ?? '';
}

const DATE = /^\d{4}-\d{2}-\d{2}$/;
const TIME = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;

// isDate is a calendar date as 2026-11-20 that exists.
function isDate(v: string): boolean {
  if (!DATE.test(v)) return false;
  const t = Date.parse(`${v}T00:00:00Z`);
  return !Number.isNaN(t) && new Date(t).toISOString().startsWith(v);
}

function isTime(v: string): boolean {
  return TIME.test(v) && isDate(v.slice(0, 10)) && !Number.isNaN(Date.parse(v));
}

const when = (key: string) => (v: string) => (isDate(v) || isTime(v) ? undefined : `${key} takes a date (2026-11-20) or a time.`);

// CALL_FACETS are the call list's filters before the grammar, one hash parameter each, as older
// links still carry them; tier there counts from 1, as the app showed tiers then. Four of them the screen
// still reads itself, from the text and the hash (see OWN), and checks with these rules. outcome is
// the call's, from its last attempt: outcome:failed is the failed calls.
export const CALL_FACETS: Facet[] = [
  { key: 'operation', label: 'operation' },
  { key: 'group', label: 'group' },
  { key: 'model', label: 'model' },
  { key: 'vendor', label: 'vendor' },
  { key: 'status', label: 'status', values: ['ok', 'error', 'refused'] },
  { key: 'outcome', label: 'outcome', values: ['ok', 'failed', 'refused'] },
  { key: 'tier', label: 'tier', check: (v) => (/^[1-9]\d*$/.test(v) ? undefined : 'tier in an old link counts from 1; in the filter, tier:0 is the first tier.') },
  { key: 'tenant', label: 'tenant' },
  { key: 'job_id', label: 'batch job' },
  { key: 'payer', label: 'payer', values: ['operator', 'tenant'] },
  { key: 'since', label: 'since', check: when('since') },
  { key: 'until', label: 'until', check: when('until') },
];

// The filter text is the grammar of spec 3.6 (key:value terms, ANDed), which the server reads as q,
// but for the keys in OWN, which the screen reads itself: since and until are the window, sent as
// their own parameters; outcome is how a call ended, read from the rows; job_id is a batch job, a
// parameter the grammar has no key for.
const OWN = ['since', 'until', 'outcome', 'job_id'] as const;
type Own = (typeof OWN)[number];

// View is the list as the hash holds it: q, the grammar as typed, and the screen's own keys.
export type View = { q: string } & Partial<Record<Own, string>>;

const ownKey = (t: string) => OWN.find((k) => t.startsWith(`${k}:`));

// terms splits a filter text on the spaces and tabs outside double quotes, as the server does: a term
// keeps its quotes, and \" inside quotes does not end them. Any other white space stays in its term.
export function terms(text: string): string[] {
  const out: string[] = [];
  let cur = '';
  let quoted = false;
  let escaped = false;
  for (const ch of text) {
    if (escaped) escaped = false;
    else if (quoted && ch === '\\') escaped = true;
    else if (ch === '"') quoted = !quoted;
    else if (!quoted && (ch === ' ' || ch === '\t')) {
      if (cur) out.push(cur);
      cur = '';
      continue;
    }
    cur += ch;
  }
  if (cur) out.push(cur);
  return out;
}

// readText reads the filter text: q is every term but the screen's own, as typed, joined with one
// space; the own keys are checked as their facets check them.
export function readText(text: string): { view: View; errors: string[] } {
  const rest: string[] = [];
  const own: string[] = [];
  for (const t of terms(text)) (ownKey(t) ? own : rest).push(t);
  const p = parseFilter(own.join(' '), CALL_FACETS);
  return { view: { ...p.filters, q: rest.join(' ') }, errors: p.errors };
}

// callQuery is the list request of a view: q, the window with a date as its UTC midnight, and the
// batch job. outcome is left out: the API filters rows, so the list asks for every row of a call
// and keeps the calls whose last attempt ended that way.
export function callQuery(view: View): Query {
  const q: Query = {};
  if (view.q) q.q = view.q;
  for (const k of ['since', 'until'] as const) {
    const v = view[k];
    if (v) q[k] = isDate(v) ? `${v}T00:00:00Z` : v;
  }
  if (view.job_id) q.job_id = view.job_id;
  return q;
}

export const queryFromText = (text: string): Query => callQuery(readText(text).view);

// quote writes a value as one term's value: in double quotes when it holds what the grammar reads
// (a space, a comma, a quote, a star, a comparison), so an older link's value stays exact.
const quote = (v: string) => (v === '' || /[\s,"*<>\\]/.test(v) ? `"${v.replace(/["\\]/g, '\\$&')}"` : v);

// viewFromUrl reads the hash query: q, and the own keys. The foundation's links carry one parameter
// per facet (?operation=support.reply&tier=2): each becomes a term after q, tier counted from 0 as
// the grammar counts it.
export function viewFromUrl(query: URLSearchParams): View {
  const q = [query.get('q')?.trim() ?? ''];
  const view: View = { q: '' };
  for (const f of CALL_FACETS) {
    const v = query.get(f.key);
    const own = OWN.find((k) => k === f.key);
    if (!v) continue;
    if (own) view[own] = v;
    else q.push(`${f.key}:${quote(f.key === 'tier' && /^[1-9]\d*$/.test(v) ? String(Number(v) - 1) : v)}`);
  }
  view.q = q.filter(Boolean).join(' ');
  return view;
}

// textOf is a view as the filter text: q as it is, then since, until and the other own keys.
export function textOf(view: View): string {
  return [view.q, ...OWN.map((k) => (view[k] ? `${k}:${quote(view[k])}` : ''))].filter(Boolean).join(' ');
}

export const textFromUrl = (query: URLSearchParams): string => textOf(viewFromUrl(query));

type QuerySpec = components['schemas']['QuerySpec'];

// RANGES are the range chip's picks. All time asks for no start and is the address's default, so a link that
// names no range lists what it always listed.
export const RANGES = [
  { value: 'all', label: 'All time', hours: 0 },
  { value: '1h', label: 'Last hour', hours: 1 }, { value: '24h', label: 'Last 24 hours', hours: 24 },
  { value: '7d', label: 'Last 7 days', hours: 168 }, { value: '30d', label: 'Last 30 days', hours: 720 },
];
const hoursOf = (range: string | undefined) => RANGES.find((r) => r.value === range)?.hours || 0;

// Place is the list's whole address: the view, the range chip's pick and the open saved view's name.
export type Place = View & { range?: string; view?: string };

// placeFromUrl reads the address. A range that is not one of RANGES, or all time, is no range.
export function placeFromUrl(query: URLSearchParams): Place {
  const range = query.get('range') ?? undefined;
  return { ...viewFromUrl(query), range: hoursOf(range) ? range : undefined, view: query.get('view') || undefined };
}

// stamp is a since or until as the API takes it: a date is its UTC midnight.
const stamp = (v: string) => (isDate(v) ? `${v}T00:00:00Z` : v);

// placeQuery is the list request of a place at now: the view's own, and the range's start when it has no dates.
export function placeQuery(p: Place, now: Date): Query {
  const q = callQuery(p);
  const hours = hoursOf(p.range);
  if (hours && !p.since && !p.until) q.since = new Date(now.getTime() - hours * 3_600_000).toISOString().replace(/\.\d{3}Z$/, 'Z');
  return q;
}

// viewSpec is what a saved view keeps of a place: the filter, and its dates or its range. measures holds calls
// because a view needs one known measure. All / Failed and a batch job are not part of a query, so a view has neither.
export function viewSpec(p: Place): QuerySpec {
  const dates = p.since || p.until
    ? { ...(p.since ? { since: stamp(p.since) } : {}), ...(p.until ? { until: stamp(p.until) } : {}) }
    : hoursOf(p.range) ? { window: p.range } : {};
  return { measures: ['calls'], ...(p.q ? { where: p.q } : {}), ...dates };
}

// placeOfView is the address a saved view opens. A window that is not one of the ranges opens all time.
export function placeOfView(v: { name: string; query: QuerySpec }): Place {
  const q = v.query;
  return { q: q.where ?? '', since: q.since || undefined, until: q.until || undefined, range: hoursOf(q.window) ? q.window : undefined, view: v.name };
}

// placeKey is what a saved view holds of a place, as one text: two places with the same key are the same view.
// The picker says "changed" when the list's key is not its open view's.
export function placeKey(p: Place): string {
  return JSON.stringify(viewSpec(p));
}

// viewPath is a view's address in the API: /admin/v1/views/{name}, with ?shared=true for a shared one.
export function viewPath(name: string, shared: boolean): string {
  return `/admin/v1/views/${encodeURIComponent(name)}${shared ? '?shared=true' : ''}`;
}

// traceLink is the "Open trace" address: the project's trace_url with every {trace_id} replaced by
// the id. Only an http or https template that holds {trace_id} links; the link carries the id alone.
export function traceLink(template: string | undefined, traceId: string): string | undefined {
  if (!template || !/^https?:\/\//i.test(template) || !template.includes('{trace_id}')) return undefined;
  return template.split('{trace_id}').join(encodeURIComponent(traceId));
}

const ERROR_WORDS: Record<string, string> = {
  rate_limit: 'Rate limit',
  server_error: 'Server error',
  timeout: 'Timeout',
  empty_output: 'Empty answer',
  bad_output: 'Bad answer',
  billing: 'Billing',
  refused: 'Refused by the vendor',
  auth: 'Key refused',
  bad_request: 'Bad request',
  canceled: 'Canceled',
  circuit_open: 'Vendor paused',
  limited: "Over bobr's limit",
  context_length: 'Too long for this model',
  unavailable: 'Not served here',
  privacy: 'No vendor meets the privacy need',
};

// errorWords is an error kind in words; a kind it does not know stays as it is.
export function errorWords(kind: string): string {
  return Object.hasOwn(ERROR_WORDS, kind) ? ERROR_WORDS[kind] : kind;
}

// zeroRetention reports whether a row's privacy requirement, as the ledger writes it, holds zdr: such a call
// keeps no text though its operation may not be sensitive.
export const zeroRetention = (r: CallRow) => (r.privacy ?? '').split(', ').includes('zdr');

// statusOf is how a row's status shows: its tone and its words.
export function statusOf(r: CallRow): { tone: 'ok' | 'fail' | 'warn'; text: string } {
  if (r.status === 'ok') return { tone: 'ok', text: 'Success' };
  if (r.status === 'refused') return { tone: 'warn', text: 'Refused' };
  return { tone: 'fail', text: r.error_kind ? errorWords(r.error_kind) : 'Failed' };
}

// pickOf says what a row's pick did: undefined for none, stale when the model that ran is not the pick.
export function pickOf(r: CallRow): { picked: string; stale: boolean } | undefined {
  return r.picked ? { picked: r.picked, stale: r.picked !== r.model } : undefined;
}

// finishNote is the note under an answer that did not end on its own, or undefined.
export function finishNote(reason?: string): string | undefined {
  if (reason === 'length') return 'Cut off at the token limit.';
  if (reason === 'content_filter') return "Stopped by the vendor's content filter.";
  return undefined;
}

// levelWord is a thinking level in bobr's words, the ones the forms use; a level it does not know reads as itself.
const levelWord = (l: string) => (Object.hasOwn(LEVEL_WORDS, l) ? LEVEL_WORDS[l] : l);

// thinkingLine is an attempt's thinking in words: the level it ran with, what its vendor was sent in the
// vendor's word (from the levels route's entry for the attempt's model and route entry), and the request's
// own level when the registry replaced it. wire is the request fields, '' when not known. null when the
// attempt asked no level and was sent none.
export function thinkingLine(a: CallRow, model?: ModelThinking): { text: string; wire: string } | null {
  const asked = a.thinking_asked ?? '';
  const sent = a.thinking_sent ?? '';
  if (!asked && !sent) return null;
  const entry = model?.vendors.find((v) => v.vendor === a.vendor && v.vendor_model === a.vendor_model);
  const send = sent ? entry?.sends.find((s) => s.sent === sent && s.word) : undefined;
  const word = send?.word ?? levelWord(sent);
  let text: string;
  if (!sent) text = `Thinking: asked ${levelWord(asked)}, nothing sent`;
  else if (sent === asked) text = word === levelWord(asked) ? `Thinking: ${word}` : `Thinking: ${levelWord(asked)}, sent as ${word}`;
  else text = `Thinking: asked ${levelWord(asked)}, sent ${word}`;
  if (a.thinking_caller && a.thinking_caller !== asked) text += ` (the request asked ${levelWord(a.thinking_caller)})`;
  return { text, wire: send?.wire ?? '' };
}
