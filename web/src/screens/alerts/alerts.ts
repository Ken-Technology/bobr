// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The alerts screen's data side: an alert's state as one word and the status word of its mark, the fields the
// list filters by, its rule as a sentence, its values in the measure's unit, the chart's query and lines, and the
// one way the screen writes an alert. Everything but writeAlert is pure.
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject } from '../../api/types';
import { count, decimal, duration, money, percent } from '../../lib/format';
import { parseTerm, splitTerms } from '../../ui/filter';
import type { ListField } from '../../ui/listTools';
import { statusOf } from '../../ui/status';
import { traceMeasure } from '../traces/list';

type S = components['schemas'];
export type AlertSpec = S['AlertSpec'];
export type AlertState = S['AlertState'];
export type AlertEvent = S['AlertEvent'];
export type AlertStatus = S['AlertStatus'];
export type AlertList = S['AlertList'];
export type AlertEventList = S['AlertEventList'];
export type QuerySpec = S['QuerySpec'];
export type QueryResult = S['QueryResult'];

export const MIN_CALLS = 20; // what an absent min_calls means
export const MAX_ALERTS = 100; // the alerts of a project the evaluator checks, the first by name
export const MAX_LINES = 8; // the chart's lines; the rest are left out
export const MAX_SERIES = 50; // the series of an alert with by that the evaluator watches: the query's top keys
export const EVENTS_PAGE = 20;
export const MUTE_HOURS = [1, 4, 24]; // the app mutes for 1 hour up to 24 hours
export const CONFLICT = 'This alert changed meanwhile. It has been reloaded; try again.';

// The measures that only the calls grain answers.
const CALLS_GRAIN = new Set(['failed_calls', 'error_rate', 'fallback_rate', 'cost_per_call_usd', 'call_latency_p95_ms']);
const HOUR = 3_600_000;

export type Unit = 'ratio' | 'usd' | 'ms' | 'count';
export type Worst = 'firing' | 'pending' | 'ok' | 'none';

// unitOf reads a measure's unit from its name: _rate, _share and price_drift are ratios, _usd is
// money, _ms a duration, and the rest are counts.
export function unitOf(measure: string): Unit {
  if (measure.endsWith('_rate') || measure.endsWith('_share') || measure === 'price_drift') return 'ratio';
  if (measure.endsWith('_usd')) return 'usd';
  if (measure.endsWith('_ms')) return 'ms';
  return 'count';
}

// formatValue writes v in measure's unit: "20%", "$12.50", "1.8 s", "1,204".
export function formatValue(v: number, measure: string): string {
  switch (unitOf(measure)) {
    case 'ratio':
      return percent(v);
    case 'usd':
      return money(v);
    case 'ms':
      return duration(v);
    default:
      return count(v);
  }
}

// compareValue writes a value of a compare alert, a percent change with at most one decimal: "50%",
// "73.5%". The server sends the change unrounded.
const compareValue = (v: number) => `${Math.round(v * 10) / 10}%`;

// valueText writes an alert's value or threshold: a percent change with compare, else by unit.
export function valueText(v: number, spec: AlertSpec): string {
  return spec.compare ? compareValue(v) : formatValue(v, spec.measure);
}

// measureWords is a measure's name in words: "error rate", "latency p95", "cost".
export function measureWords(measure: string): string {
  return measure.replace(/_(usd|ms)$/, '').replace(/_/g, ' ');
}

// OVER words each comparison an alert's condition takes, as the sentence says it.
export const OVER: Record<string, string> = { '>': 'over', '>=': 'at or over', '<': 'under', '<=': 'at or under' };
const UNITS: Record<string, string> = { s: 'second', m: 'minute', h: 'hour' };

// windowWords is a window in words: "30 seconds", "5 minutes", "1 hour". Anything else stays as written.
export function windowWords(w: string): string {
  const m = /^(\d+)([smh])$/.exec(w);
  if (!m) return w;
  const n = Number(m[1]);
  return `${n} ${UNITS[m[2]]}${n === 1 ? '' : 's'}`;
}

// GO_UNITS are a Go duration's units in seconds.
const GO_UNITS: Record<string, number> = { ns: 1e-9, us: 1e-6, 'µs': 1e-6, 'μs': 1e-6, ms: 1e-3, s: 1, m: 60, h: 3600 };
const GO_PART = '(\\d+\\.?\\d*|\\.\\d+)(ns|us|µs|μs|ms|s|m|h)';
const GO_DURATION = new RegExp(`^(${GO_PART})+$`);

// seconds reads a Go duration ("90s", "10m", "1h30m", "1.5h") in seconds; undefined when it is not one.
export function seconds(d: string | undefined): number | undefined {
  if (d === '0') return 0;
  if (!d || !GO_DURATION.test(d)) return undefined;
  let total = 0;
  for (const [, n, u] of d.matchAll(new RegExp(GO_PART, 'g'))) total += Number(n) * GO_UNITS[u];
  // Without the float noise of the sum.
  return Number(total.toPrecision(12));
}

// measureTitle is a measure's name as the sentence starts with it: "Error rate", "Latency p95", "TTFT p95".
export function measureTitle(measure: string): string {
  const w = measureWords(measure).replace(/\bttft\b/, 'TTFT');
  return w.charAt(0).toUpperCase() + w.slice(1);
}

// minutesOf is a window in minutes: "60m" and "1h" are 60, "90s" is 1.5; undefined when it does not read.
export function minutesOf(w: string | undefined): number | undefined {
  const s = seconds(w);
  return s === undefined ? undefined : s / 60;
}

// minutesWords is a window as the sentence says it: "60 minutes", "1 minute". One that does not read stays as written.
export function minutesWords(w: string): string {
  const m = minutesOf(w);
  if (m === undefined) return w;
  return `${Number.isInteger(m) ? count(m) : decimal(m)} ${m === 1 ? 'minute' : 'minutes'}`;
}

// lastWords is a window in the unit it is written in, as the sentence says it and the form's window field shows
// it: whole hours written as hours are hours ("2h" is "2 hours"), anything else is minutes ("60m" is "60 minutes",
// "90s" is "1.5 minutes"). One that does not read stays as written.
export function lastWords(w: string): string {
  const hours = /^(\d+)h$/.exec(w);
  if (!hours) return minutesWords(w);
  const n = Number(hours[1]);
  return `${count(n)} ${n === 1 ? 'hour' : 'hours'}`;
}

// sentence is the rule as a sentence: "Cost is over $5.00 in the last 60 minutes", "Calls are under 1 in the last
// 2 hours", and with compare "Cost change is over 50% against the hour before". The list, the peek and
// the search read it; the form writes it with its fields in place of the values, and reads it back under them.
export function sentence(spec: AlertSpec): string {
  const title = measureTitle(spec.measure);
  const op = OVER[spec.condition.op] ?? spec.condition.op;
  const window = lastWords(spec.window);
  // After "the", one hour is "the hour before", not "the 1 hour before".
  const one = window.replace(/^1 /, '');
  if (spec.compare === 'previous') return `${title} change is ${op} ${compareValue(spec.condition.value)} against the ${one} before`;
  if (spec.compare === 'week') return `${title} change is ${op} ${compareValue(spec.condition.value)} against the same ${one} a week ago`;
  return `${title} ${title.endsWith('s') ? 'are' : 'is'} ${op} ${formatValue(spec.condition.value, spec.measure)} in the last ${window}`;
}

const RANK: Record<AlertState['state'], number> = { ok: 0, pending: 1, firing: 2 };

// worstSeries is the series in the worst state: firing over pending over ok, the first of a tie.
export function worstSeries(states: AlertState[]): AlertState | undefined {
  return states.reduce<AlertState | undefined>((w, s) => (!w || RANK[s.state] > RANK[w.state] ? s : w), undefined);
}

// worstState is the alert's state from its series; none without any.
export function worstState(states: AlertState[]): Worst {
  return worstSeries(states)?.state ?? 'none';
}

// lastChange is the newest since of the states.
export function lastChange(states: AlertState[]): string | undefined {
  return states.reduce<string | undefined>((n, s) => (!n || Date.parse(s.since) > Date.parse(n) ? s.since : n), undefined);
}

// isMuted is whether muted_until is still ahead.
export function isMuted(spec: AlertSpec, now: Date): boolean {
  return !!spec.muted_until && Date.parse(spec.muted_until) > now.getTime();
}

// stateWord is an alert's status as a person reads it, in the kit's words (ui/status.ts): a series' state, an
// event's ("OK", "Pending", "Firing", "Resolved"), "Off", "Bad filter", and "No data" for none.
export const stateWord = (status: string): string => statusOf(status, { of: 'alert' }).word;

// stateOf is an alert's state: text is the word a person reads, status the word ui/status.ts draws the mark
// of (undefined is the empty ring), muted whether it is muted now. Off, Not evaluated and Bad filter come
// before the series' worst state. A null states, which a Go nil slice would send, is no series.
export function stateOf(a: AlertStatus, now: Date): { text: string; status: string | undefined; muted: boolean } {
  const muted = isMuted(a.spec, now);
  if (a.spec.disabled) return { text: stateWord('off'), status: 'off', muted };
  if (a.over_limit) return { text: stateWord('not_evaluated'), status: undefined, muted };
  if (a.where_error) return { text: stateWord('bad_filter'), status: 'bad_filter', muted };
  const worst = worstState(a.states ?? []);
  return { text: stateWord(worst), status: worst === 'none' ? undefined : worst, muted };
}

// Where a state sits in the list. The order is the list's own and not the mark's color: a bad filter is drawn
// as failing, and still sits with pending, under what is firing now.
const ORDER: Record<string, number> = { firing: 0, pending: 1, bad_filter: 1, ok: 2 };

// sortAlerts is the list's order: firing first, then pending and a bad filter, then ok, then no
// data, not evaluated and off, a muted alert after the others of its state, and by name within.
export function sortAlerts(alerts: AlertStatus[], now: Date): AlertStatus[] {
  const rank = (a: AlertStatus) => {
    const s = stateOf(a, now);
    return (ORDER[s.status ?? ''] ?? 3) * 2 + (s.muted ? 1 : 0);
  };
  return [...alerts].sort((x, y) => rank(x) - rank(y) || (x.name < y.name ? -1 : x.name > y.name ? 1 : 0));
}

// StateKey is the one state the list filters an alert by. The first three are what a person looks for:
// firing and not muted, muted and on, off.
export type StateKey = 'firing' | 'pending' | 'ok' | 'muted' | 'off' | 'no_data' | 'bad_filter' | 'not_evaluated';
const STATE_KEYS: StateKey[] = ['firing', 'pending', 'ok', 'muted', 'off', 'no_data', 'bad_filter', 'not_evaluated'];
// Each state in the kit's words. The kit's word for a series with nothing to judge is under "none".
const STATE_WORDS = Object.fromEntries(STATE_KEYS.map((k) => [k, stateWord(k === 'no_data' ? 'none' : k)])) as Record<StateKey, string>;

// stateKey is an alert's state for the filter: off when it is disabled, else muted while it is muted, else
// what stateOf says.
export function stateKey(a: AlertStatus, now: Date): StateKey {
  if (a.spec.disabled) return 'off';
  if (isMuted(a.spec, now)) return 'muted';
  if (a.over_limit) return 'not_evaluated';
  if (a.where_error) return 'bad_filter';
  const worst = worstState(a.states ?? []);
  return worst === 'none' ? 'no_data' : worst;
}

// distinct is the values a field offers: each once, in order, or none at all when there is no value yet (the
// builder then takes any text).
function distinct(all: string[]): string[] | undefined {
  const set = [...new Set(all)].sort();
  return set.length ? set : undefined;
}

// alertFields is what the list filters by, for useListTools. A field's key is its parameter in the address:
// #/alerts?state=firing is the firing alerts. Metric and Channel offer what the project's alerts hold. The
// state reads the clock itself, as a field gets the row alone. Keep the answer with useMemo: the hook reads
// its fields as one constant.
export function alertFields(alerts: AlertStatus[]): ListField<AlertStatus>[] {
  return [
    { key: 'state', label: 'State', values: STATE_KEYS, words: STATE_WORDS, first: 'firing', many: true, negatable: true, get: (a) => stateKey(a, new Date()) },
    { key: 'metric', label: 'Metric', values: distinct(alerts.map((a) => a.spec.measure)), format: measureWords, many: true, negatable: true, get: (a) => a.spec.measure },
    { key: 'channel', label: 'Channel', values: distinct(alerts.flatMap((a) => a.spec.notify ?? [])), many: true, negatable: true, get: (a) => a.spec.notify ?? [] },
    {
      key: 'severity', label: 'Severity', values: ['critical', 'warning'], words: { critical: 'Critical', warning: 'Warning' },
      get: (a) => (a.spec.severity === 'critical' ? 'critical' : 'warning'),
    },
  ];
}

// alertText is what the search's plain words look in: the name, the rule as a sentence, the filter and the channels.
export function alertText(a: AlertStatus): (string | undefined)[] {
  return [a.name, sentence(a.spec), a.spec.where, ...(a.spec.notify ?? [])];
}

// stateTally counts the states a person looks for, for the footer, as the rows' marks show them: "2 firing, 1 of
// them muted, 1 pending, 1 off". Firing is every alert whose mark is the firing one, muted or not, so the count is
// the count of those marks; "of them muted" says how many of these tell nobody ("1 firing and muted" when all do).
// Pending is the amber mark's word: the alerts whose rule holds and has not held for as long as it must. An alert
// that is muted and not firing is counted after them ("1 muted", or "1 more muted" after muted firing ones), and
// one that is off last. A state no alert is in is left out; with none it is ''.
export function stateTally(alerts: AlertStatus[], now: Date): string {
  let firing = 0;
  let firingMuted = 0;
  let pending = 0;
  let muted = 0;
  let off = 0;
  for (const a of alerts) {
    const s = stateOf(a, now);
    if (s.status === 'off') off += 1;
    else if (s.status === 'firing') {
      firing += 1;
      if (s.muted) firingMuted += 1;
    } else if (s.muted) muted += 1;
    else if (s.status === 'pending') pending += 1;
  }
  const parts: string[] = [];
  if (firing && firingMuted === firing) parts.push(`${count(firing)} firing and muted`);
  else if (firing) parts.push(`${count(firing)} firing`, ...(firingMuted ? [`${count(firingMuted)} of them muted`] : []));
  if (pending) parts.push(`${count(pending)} pending`);
  if (muted) parts.push(`${count(muted)} ${firingMuted ? 'more muted' : 'muted'}`);
  if (off) parts.push(`${count(off)} off`);
  return parts.join(', ');
}

// StatusFilter is the toolbar's switch, as the Budgets list has one: every alert, or the alerts whose mark is one of
// the four a person looks for. It reads the mark and not the filter's State: a muted alert that fires keeps its
// red mark, and is under Firing. An alert with no data, a bad filter or past the limit is under All alone, and the
// State filter finds it.
export type StatusFilter = 'all' | 'firing' | 'pending' | 'ok' | 'off';
export const STATUS_FILTERS: StatusFilter[] = ['all', 'firing', 'pending', 'ok', 'off'];
// What each option of the switch means, as its tooltip. Pending is the amber mark.
export const STATUS_SENTENCE: Record<Exclude<StatusFilter, 'all'>, string> = {
  firing: 'Firing: the rule holds now.',
  pending: 'Pending: the rule holds, and has not held for as long as it must to fire.',
  ok: 'OK: the rule does not hold.',
  off: 'Off: the alert is disabled and checks nothing.',
};

// statusFilter is the switch as the address asks for it (status=firing); anything else is every alert.
export function statusFilter(param: string | null): StatusFilter {
  return STATUS_FILTERS.find((f) => f === param) ?? 'all';
}

// inStatus is whether an alert is under an option of the switch: its mark is that state's.
export function inStatus(a: AlertStatus, f: StatusFilter, now: Date): boolean {
  return f === 'all' || stateOf(a, now).status === f;
}

// The tone of a value's chip: red while its series fires, amber while it is pending, plain otherwise. An alert
// that is off judges nothing, so its last value is plain.
export function valueTone(a: AlertStatus): 'fail' | 'warn' | 'neutral' {
  if (a.spec.disabled) return 'neutral';
  const worst = worstState(a.states ?? []);
  return worst === 'firing' ? 'fail' : worst === 'pending' ? 'warn' : 'neutral';
}

// The dimensions of a filter that are a record with a page of its own.
const SCOPE_KINDS = ['operation', 'model', 'vendor'] as const;
export type ScopeKind = (typeof SCOPE_KINDS)[number];

// scopeOne reads a filter that is one exact term on an operation, a model or a vendor
// ("operation:support.reply"): the record the alert watches. Any other filter (several terms, a prefix, a
// term that leaves rows out, another key) is undefined, and the list shows it as written.
export function scopeOne(where: string | undefined): { kind: ScopeKind; name: string } | undefined {
  const terms = splitTerms(where ?? '');
  if (terms.length !== 1) return undefined;
  const f = parseTerm(terms[0]);
  if (!f || f.negate || f.op !== 'eq' || f.values.length !== 1 || f.values[0] === '') return undefined;
  const kind = SCOPE_KINDS.find((k) => k === f.key);
  return kind ? { kind, name: f.values[0] } : undefined;
}

// Scope is what an alert watches, read from its filter: one record (its kind in a word and its name, which has a
// page), a pattern of them (the kind in the plural and the pattern as written, "legacy.*"), or any other filter as
// it is written. The whole project is no scope.
export type Scope =
  | { noun: string; kind: ScopeKind; name: string }
  | { noun: string; pattern: string }
  | { noun: string; filter: string };

// The kind before a name is lower case, as every screen writes it: "operation support.reply".
const SCOPE_NOUNS: Record<ScopeKind, [one: string, many: string]> = {
  operation: ['operation', 'operations'], model: ['model', 'models'], vendor: ['vendor', 'vendors'],
};

// scopeOf reads a filter as a scope: undefined for none (the whole project), the one record scopeOne finds
// ("operation:support.reply"), one prefix on an operation, a model or a vendor ("operation:legacy.*"), and the
// filter as written for anything else. The list and the opened alert draw it one way (cells.tsx).
export function scopeOf(where: string | undefined): Scope | undefined {
  const text = where?.trim();
  if (!text) return undefined;
  const one = scopeOne(text);
  if (one) return { noun: SCOPE_NOUNS[one.kind][0], ...one };
  const terms = splitTerms(text);
  const f = terms.length === 1 ? parseTerm(terms[0]) : undefined;
  const kind = f && !f.negate && f.op === 'prefix' && f.values.length === 1 ? SCOPE_KINDS.find((k) => k === f.key) : undefined;
  if (f && kind) return { noun: SCOPE_NOUNS[kind][1], pattern: `${f.values[0]}*` };
  return { noun: 'filter', filter: text };
}

// iso is a time in RFC 3339 UTC without milliseconds: "2026-11-24T11:00:00Z".
export function iso(ms: number): string {
  return new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');
}

// countOf is the measure that counts what a rule's minimum of calls reads: calls, or the traces or the spans of a
// measure of theirs, as the server counts them (AlertGrain in internal/analytics).
export const countOf = (measure: string): string => traceMeasure(measure)?.grain ?? 'calls';

// countWords is what a rule's minimum counts, as a person reads it: "calls", or "traces" or "spans" for a measure of
// theirs. With n it agrees with the number: "1 trace", "20 traces".
export function countWords(measure: string, n?: number): string {
  const many = countOf(measure);
  return n === 1 ? many.slice(0, -1) : many;
}

// chartQuery is the panel's one query: the alert's measure, filter and by, by hour, from the start of
// the hour 24 hours ago until now. Starting on the hour keeps the first hour whole, so only the last,
// the current one, is cut short. It asks as the server checks the rule (alertQuery in internal/alerts): the
// count the rule's minimum reads beside the measure, and the top MAX_SERIES keys.
export function chartQuery(spec: AlertSpec, now: Date): QuerySpec {
  const until = Math.floor(now.getTime() / 1000) * 1000;
  const since = Math.floor(until / HOUR) * HOUR - 24 * HOUR;
  const rows = countOf(spec.measure);
  const q: QuerySpec = {
    measures: spec.measure === rows ? [rows] : [spec.measure, rows], where: spec.where, by: spec.by ? [spec.by] : [],
    since: iso(since), until: iso(until), interval: 'hour', limit: MAX_SERIES,
  };
  if (CALLS_GRAIN.has(spec.measure)) q.grain = 'calls';
  return q;
}

// The chart's buckets and lines are read the way web/src/screens/analytics/analytics.ts reads
// them (buckets and seriesFrom), copied so the two screens do not depend on each other. Here a
// line keeps its first max keys (MAX_LINES, what the chart draws) and leaves the rest and _other out, and
// an hour without a row is 0 only for a measure that adds up (calls, cost); a rate there has no value.

// buckets lists every hour start from since's hour up to until, in RFC 3339 UTC.
export function buckets(since: string, until: string): string[] {
  const out: string[] = [];
  const end = Date.parse(until);
  for (let t = Math.floor(Date.parse(since) / HOUR) * HOUR; t < end; t += HOUR) out.push(iso(t));
  return out;
}

// lastHourOpen is whether the last hour still runs at until: it holds only part of an hour, so a sum
// there reads as a drop, and the chart draws its end of the line dashed.
export function lastHourOpen(hours: string[], until: string): boolean {
  const last = hours.at(-1);
  return last !== undefined && Date.parse(last) + HOUR > Date.parse(until);
}

// Line is one series of the chart: its key ("" without by) and one value per bucket, null for none. calls is what
// the rule's minimum reads in each bucket, when the answer counts it: 0 for an hour without a row.
export interface Line { key: string; values: (number | null)[]; calls?: number[] }

// seriesFrom turns the answer's rows, [key, hour] or [hour], into one line per key, in the
// order of the answer's rows: the first max of them. The count of a line's hours is the answer's last measure
// when it has two, as chartQuery asks, or its one measure when that is a count itself.
export function seriesFrom(res: QueryResult, hours: string[], max: number = MAX_LINES): Line[] {
  const at = new Map(hours.map((b, i) => [Date.parse(b), i]));
  const keyCols = res.columns.filter((c) => c.kind !== 'measure');
  const time = keyCols.findIndex((c) => c.kind === 'time');
  const by = keyCols.findIndex((c) => c.kind === 'key');
  const measures = res.columns.filter((c) => c.kind === 'measure');
  const fill = measures[0]?.additive ? 0 : null;
  const countAt = measures.length > 1 ? measures.length - 1 : measures[0] && countOf(measures[0].name) === measures[0].name ? 0 : -1;
  const lines = new Map<string, Line>();
  for (const row of res.rows) {
    const key = by < 0 ? '' : (row.keys[by] ?? '');
    if (key === '_other') continue;
    let line = lines.get(key);
    if (!line) {
      if (lines.size >= max) continue;
      line = { key, values: new Array<number | null>(hours.length).fill(fill), ...(countAt < 0 ? {} : { calls: new Array<number>(hours.length).fill(0) }) };
      lines.set(key, line);
    }
    const i = at.get(Date.parse(row.keys[time < 0 ? keyCols.length - 1 : time] ?? ''));
    if (i === undefined) continue;
    const v = row.values[0];
    if (v !== null && v !== undefined) line.values[i] = v;
    if (line.calls) line.calls[i] = row.values[countAt] ?? 0;
  }
  return [...lines.values()];
}

// HOLDS is each comparison a condition takes, as a test of one value.
const HOLDS: Record<string, (v: number, t: number) => boolean> = {
  '>': (v, t) => v > t, '>=': (v, t) => v >= t, '<': (v, t) => v < t, '<=': (v, t) => v <= t,
};

// FiredRun is one time a rule would have fired, read from the chart: the series, the first and the last hour the
// condition held in (places in the chart's hours), and the value furthest past the threshold with its hour.
export interface FiredRun { key: string; from: number; to: number; peak: number; peakAt: number }

// firedRuns reads the chart's lines against the condition: each unbroken run of hours a series' value holds it in
// is one time the rule would have fired, in the order of the lines and then of the hours. last is how many of the
// hours count: one fewer while the last hour still runs and the measure adds up, as that hour holds only part of
// its sum. It reads an hour as the server reads a pass (internal/alerts: readings.of, Next):
// - minCalls is the rule's minimum of calls: in an hour with fewer the server decides nothing, so that hour starts
//   no run and ends none.
// - An hour with no row (no calls, where the answer counts them; else no value) reads as value 0 and calls 0. It
//   is under any minimum over 0, so nothing is decided; with a minimum of 0 the rule decides on 0: "under 5%"
//   holds there, "over 5%" does not.
// - split is whether the rule has a by. Then a series with no row is read only while it is not ok, so that it can
//   resolve: its 0 keeps a run going or ends it, and starts none.
// - A row with no value (a rate nothing of that hour counts toward) decides nothing.
// A line that came with no calls is read by its values alone, a missing one as no row. It reads the hours the
// chart draws, so a rule that counts a shorter window or holds for a time may fire more or less often.
export function firedRuns(lines: Line[], hours: string[], condition: { op: string; value: number }, last: number = hours.length, minCalls = 0,
  split = false): FiredRun[] {
  const holds = Object.hasOwn(HOLDS, condition.op) ? HOLDS[condition.op] : undefined;
  if (!holds) return [];
  const under = condition.op.startsWith('<');
  const runs: FiredRun[] = [];
  for (const line of lines) {
    let run: FiredRun | undefined;
    for (let i = 0; i < Math.min(last, hours.length); i++) {
      const read = line.values[i] ?? null;
      const noRow = line.calls ? !((line.calls[i] ?? 0) > 0) : read === null;
      if ((line.calls ? (line.calls[i] ?? 0) : noRow ? 0 : minCalls) < minCalls) continue;
      if (noRow ? split && !run : read === null || !Number.isFinite(read)) continue;
      const v = noRow ? 0 : read!;
      if (!holds(v, condition.value)) {
        run = undefined;
        continue;
      }
      if (!run) {
        run = { key: line.key, from: i, to: i, peak: v, peakAt: i };
        runs.push(run);
        continue;
      }
      run.to = i;
      if (under ? v < run.peak : v > run.peak) {
        run.peak = v;
        run.peakAt = i;
      }
    }
  }
  return runs;
}

// firedWords is how often the rule would have fired, as the preview's heading: "Would have fired once", "Would
// have fired 3 times", "Would not have fired".
export function firedWords(n: number): string {
  if (n === 0) return 'Would not have fired';
  return `Would have fired ${n === 1 ? 'once' : n === 2 ? 'twice' : `${count(n)} times`}`;
}

const STEPS = [1, 2, 2.5, 4, 5, 10];

// niceMax is the chart's y scale, top = 3 * step with step a round number: a copy of the
// analytics screen's (web/src/screens/analytics/analytics.ts).
export function niceMax(max: number): { top: number; step: number } {
  if (!(max > 0)) return { top: 3, step: 1 };
  const raw = max / 3;
  const power = 10 ** Math.floor(Math.log10(raw));
  const unit = STEPS.find((s) => s * power >= raw * (1 - 1e-9)) ?? 10;
  const step = Number((unit * power).toPrecision(12));
  return { top: Number((3 * step).toPrecision(12)), step };
}

export const objectPath = (name: string) => `/admin/v1/objects/alert/${encodeURIComponent(name)}`;

// writeAlert reads the alert object, merges change into its spec and puts the whole spec back
// at the version it read, with the note in the header when there is one: the same audited, revertible
// write the registry's editor makes. A change made meanwhile answers 409.
export async function writeAlert(name: string, change: Partial<AlertSpec>, reason: string): Promise<void> {
  const object = await api.get<ApiObject>(objectPath(name));
  const spec = { ...(object.spec as unknown as AlertSpec), ...change };
  await api.send('PUT', objectPath(name), { spec, expected_version: object.version }, { reason: reason.trim() || undefined });
}

// writeError is what a failed write says: a 409 its own line, any other error the server's message.
export function writeError(err: unknown): string {
  if (err instanceof ApiError && err.status === 409) return CONFLICT;
  return err instanceof ApiError ? err.message : 'Something went wrong.';
}
