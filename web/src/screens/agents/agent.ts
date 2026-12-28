// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What an agent's page asks the server, and how it reads the answers.
import type { Change, SpendRow } from '../../api/types';
import { count, dateShort, delta, duration, money, NONE, percent } from '../../lib/format';
import { href } from '../../shell/route';
import { termOf } from '../../ui/filter';
import type { QueryResult, QuerySpec } from '../analytics/analytics';
import { DEFAULT_RANGE } from '../dashboards/address';
import { adhocHref } from '../dashboards/adhoc';
import { weekStart } from '../keys/spenders';
import { callerLink, callsLink, monthOf } from '../spend/data';

const DAY = 86_400_000;
const HOUR = 3_600_000;

// callerTerm is the filter term of one caller's calls: "caller:support-bot". former are the names a renamed key had
// (formerNames): a call keeps the name its key had when it was made, and the query and the call list match a
// caller as written, so the term names each, any of which matches: "caller:helper-bot,support-bot". The spend
// report needs none of it: the server reads a former name there as the key's own.
export const callerTerm = (name: string, former: string[] = []): string => termOf({ key: 'caller', op: 'eq', values: [name, ...former] });

// The term of an attempt that failed.
const FAILED = '-status:ok';

// formerNames are the names the key called name had, newest rename first, from the key change rows. The server
// moves a key's rows to its new name, so each rename of it reads name with the name before in renamed_from; a key
// renamed back has its own name there, which is no former name. No other key can take one: the server refuses it.
export function formerNames(changes: Change[], name: string): string[] {
  const out: string[] = [];
  for (const c of changes) {
    if (c.kind === 'key' && c.name === name && c.renamed_from && c.renamed_from !== name && !out.includes(c.renamed_from)) out.push(c.renamed_from);
  }
  return out;
}

// formerByKey is formerNames for every renamed key at once, by the name the key has now: a list reads it per row.
export function formerByKey(changes: Change[]): Map<string, string[]> {
  const out = new Map<string, string[]>();
  for (const c of changes) {
    if (c.kind !== 'key' || !c.renamed_from || c.renamed_from === c.name) continue;
    const had = out.get(c.name) ?? [];
    if (!had.includes(c.renamed_from)) out.set(c.name, [...had, c.renamed_from]);
  }
  return out;
}

// callsHref is the caller's calls this month on the Calls page, as callerLink is, under every name a renamed key
// had (former, as formerNames reads them): the Calls page matches a caller as written too. A key that was never
// renamed keeps callerLink's address. week is for a number of the last 7 days (a tile, a chart's total): the list
// then holds the days that number counts, today and the six before it, and not the month. failed lists the
// attempts that failed alone, as errorsSpec counts them: the server applies the term, so the list holds every call
// that ended failed or refused, and the ones the next vendor answered. slow lists the attempts that took that
// many milliseconds or more, a term the server applies too ("latency:>=912"). ended lists only the calls that
// ended in an error (the Calls page's Errors scope, outcome in its address), which leaves the refused ones out,
// and sort orders the list as the Calls page writes a sort ("-duration", slowest first): the page applies both to
// the calls it has loaded, so no number of this page opens either.
export function callsHref(name: string, former: string[], now: Date, o: { week?: boolean; failed?: boolean; slow?: number; ended?: 'failed'; sort?: string } = {}): string {
  if (!former.length && !o.week && !o.failed && !o.slow && !o.ended && !o.sort) return callerLink(name, now);
  const terms = [callerTerm(name, former), ...(o.failed ? [FAILED] : []), ...(o.slow ? [termOf({ key: 'latency', op: 'gte', values: [String(o.slow)] })] : [])];
  const filters = { q: terms.join(' '), ...(o.ended ? { outcome: o.ended } : {}), ...(o.sort ? { sort: o.sort } : {}) };
  if (o.week) return callsLink(new Date(weekStart(now)), new Date(today(now) + DAY), filters);
  const m = monthOf(null, now);
  return callsLink(m.start, m.end, filters);
}

// The page's three charts, and what each is on a dashboard: one measure by one dimension. errors is the card
// "Failed attempts by vendor": the measure errors counts attempts, where the Error rate tile counts calls.
export type AgentChart = 'spend' | 'calls' | 'errors';
const CHARTS: Record<AgentChart, { measure: string; by: string }> = {
  spend: { measure: 'cost_usd', by: 'caller' },
  calls: { measure: 'calls', by: 'operation' },
  errors: { measure: 'errors', by: 'vendor' },
};

// chartHref is where a chart card's expand control leads: the same measure, open large over the Overview
// dashboard, for this caller (under its former names too) and the week the page shows. The window ends with the
// hour now is in, as the page's own queries do.
export function chartHref(name: string, former: string[], now: Date, chart: AgentChart): string {
  const until = new Date(Math.floor(now.getTime() / HOUR) * HOUR + HOUR).toISOString().replace(/\.\d+Z$/, 'Z');
  return adhocHref({ name: 'overview', range: DEFAULT_RANGE, since: weekStart(now), until, where: callerTerm(name, former) }, CHARTS[chart]);
}

// renamedTo is the name the key once called former has now, or undefined when no key was renamed from it.
export function renamedTo(changes: Change[], former: string): string | undefined {
  return changes.find((c) => c.kind === 'key' && c.renamed_from === former && c.name !== former)?.name;
}

// TileCalls is which of the week's calls a tile opens, as callsHref reads it: all of them, the ones with an attempt
// that failed, or the ones that took at least slow milliseconds. ended and sort are callsHref's too; no tile asks
// for them.
export interface TileCalls { failed?: boolean; slow?: number; ended?: 'failed'; sort?: string }

// shareWritten is a share as percent rounds it: to a tenth of a point under 10%, to the point from there.
const shareWritten = (share: number): number => (Math.abs(share * 100) < 9.95 ? Math.round(share * 1000) / 1000 : Math.round(share * 100) / 100);

// timeWritten is a time in milliseconds as duration rounds it: to the millisecond under a second, to a tenth of a
// second under ten, to the second from there.
const timeWritten = (ms: number): number => (Math.round(ms) < 1000 ? Math.round(ms) : ms / 1000 < 9.95 ? Math.round(ms / 100) * 100 : Math.round(ms / 1000) * 1000);

// The tiles in their order. change is how a tile writes what moved: a share of the value before (spend, calls),
// or the difference itself, in points for a rate and in seconds for a time, as Home's tiles write theirs. worseUp:
// more of it is bad news, so a rise is red and a fall green. Spend and calls are neither. Error rate is of calls:
// the share that ended failed or refused, whatever number of their attempts failed.
// list is which of the week's calls the tile opens, as callsHref reads it, from the tile's value when it has one:
// every tile leads to the calls behind its number. Spend and calls open the week's calls. The error rate opens the
// ones with an attempt that failed: a call that ended failed or refused has one, so the list behind a rate that is
// not zero is never empty, where the Calls page's Errors scope would leave the refused calls out. The p95 opens the
// calls at or above it, a filter the server applies to the whole week: an order of the calls is the Calls page's
// own, of the page it has loaded, and the slow calls may be on a later one. The filter reads an attempt's time, so
// a call that passed the p95 only over several attempts is not listed; each call listed took the p95 or longer.
// The value is cut to whole milliseconds, so the slowest call is never left out. With no time (a week with no
// call) the tile opens the week's calls.
// written is a value as write rounds it, for a tile whose change is a difference: the difference of two values as
// they are written is the change a person reads off the tile (tilesOf).
const TILES: {
  measure: string; label: string; write(v: number): string; change?: 'pts' | 's'; written?(v: number): number; worseUp: boolean; list(v: number | null): TileCalls;
}[] = [
  { measure: 'cost_usd', label: 'Spend, 7 days', write: money, worseUp: false, list: () => ({}) },
  { measure: 'calls', label: 'Calls, 7 days', write: count, worseUp: false, list: () => ({}) },
  { measure: 'error_rate', label: 'Error rate, 7 days', write: percent, change: 'pts', written: shareWritten, worseUp: true, list: () => ({ failed: true }) },
  {
    measure: 'call_latency_p95_ms', label: 'p95 latency, 7 days', write: duration, change: 's', written: timeWritten, worseUp: true,
    list: (v) => (v !== null && v >= 1 ? { slow: Math.floor(v) } : {}),
  },
];

// tileSpec is the four tiles in one query. error_rate and call_latency_p95_ms read calls, so the grain is calls.
export function tileSpec(name: string, since: string, former: string[] = []): QuerySpec {
  return { grain: 'calls', measures: TILES.map((t) => t.measure), where: callerTerm(name, former), since, compare: 'previous' };
}

// errorsSpec is the caller's failed attempts by vendor, the card "Failed attempts by vendor": a call counts once
// for each of its attempts that failed, also when the next vendor answered it.
export function errorsSpec(name: string, since: string, former: string[] = []): QuerySpec {
  return { measures: ['errors'], by: ['vendor'], where: `${callerTerm(name, former)} ${FAILED}`, since };
}

// attemptsSpec is every attempt the caller's calls made by vendor, failed or not: what a vendor's failed attempts
// are a share of.
export function attemptsSpec(name: string, since: string, former: string[] = []): QuerySpec {
  return { measures: ['attempts'], by: ['vendor'], where: callerTerm(name, former), since };
}

// FAILING_SHARE is the share of a vendor's attempts above which the vendor is failing for this caller: the rate
// above which a row's error rate is its problem on the Agents list (columns.tsx, BAD_RATE).
export const FAILING_SHARE = 0.05;

// failingVendors are the vendors that are failing for the caller: more than FAILING_SHARE of the attempts sent to
// them failed. failed and attempts are each vendor's counts. A vendor whose attempts are not known is not failing:
// red says so only where the numbers do.
export function failingVendors(failed: { key: string; value: number }[], attempts: { key: string; value: number }[]): Set<string> {
  const sent = new Map(attempts.map((a) => [a.key, a.value]));
  return new Set(failed.filter((f) => (sent.get(f.key) ?? 0) > 0 && f.value / sent.get(f.key)! > FAILING_SHARE).map((f) => f.key));
}

// The page's tabs, as its address names them after the key's name: none is the overview.
export const AGENT_TABS = ['overview', 'traces', 'access'] as const;
export type AgentTab = (typeof AGENT_TABS)[number];

// tabOf reads the tab of an address: a word the page has no tab for is the overview.
export const tabOf = (word: string | undefined): AgentTab => AGENT_TABS.find((t) => t === word) ?? 'overview';

// agentHref is the address of a key's page on a tab: the overview is the page's own address.
export const agentHref = (name: string, tab: AgentTab = 'overview'): string => (tab === 'overview' ? href('agents', name) : href('agents', name, tab));

export interface Tile { label: string; value: string; delta?: { text: string; tone: 'ok' | 'fail' | 'neutral' }; hint?: string; list?: TileCalls }

// tilesOf reads the query's totals into the four tiles. A measure with no value is a dash, and so are the rate
// and the time of a week with no call: there is nothing they are a rate or a time of. Under a value is the week
// before it, whenever the answer has one: the change and the earlier value ("+20.0% vs $100.00"), or the earlier
// value alone where there is no change to write. Spend and calls of a week before that had none read "vs $0.00"
// and "vs 0", with no share to take; a rate or a time whose week before had no call reads "vs no calls".
// The line never writes a change of nothing ("0.0 s vs 3.9 s"). A value written as the week before is reads "No
// change vs 3.9 s", with no color. Two values written apart whose change is under its one decimal (3.96 s after
// 3.94 s, written 4.0 s and 3.9 s) have the change between them as written, "+0.1 s", so the line agrees with its
// tile; where even that is nothing to write (two times under a second, a spend a cent apart) the line is the
// earlier value alone.
export function tilesOf(r: QueryResult | undefined): Tile[] {
  const measures = r?.columns.filter((c) => c.kind === 'measure').map((c) => c.name) ?? [];
  const at = (list: (number | null)[] | undefined, measure: string) => list?.[measures.indexOf(measure)] ?? null;
  const calls = at(r?.totals.values, 'calls') ?? 0;
  const compared = !!r?.totals.previous;
  const callsBefore = at(r?.totals.previous, 'calls') ?? 0;
  // A change that rounds to nothing is written without a sign.
  const nothing = (text: string) => /^\d/.test(text);
  return TILES.map((t): Tile => {
    const v = at(r?.totals.values, t.measure);
    const before = at(r?.totals.previous, t.measure);
    if (v === null || (t.change && calls <= 0)) return { label: t.label, value: NONE, list: t.list(null) };
    const list = t.list(v);
    const value = t.write(v);
    if (!compared) return { label: t.label, value, list };
    if (before === null || (t.change ? callsBefore <= 0 : before <= 0)) return { label: t.label, value, hint: t.change ? 'vs no calls' : `vs ${t.write(0)}`, list };
    const was = t.write(before);
    let moved = v - before;
    let text = t.change ? delta(moved, t.change) : delta(moved / before);
    if (nothing(text)) {
      if (value === was) return { label: t.label, value, hint: `No change vs ${was}`, list };
      moved = t.written ? t.written(v) - t.written(before) : 0;
      text = t.change ? delta(moved, t.change) : text;
      if (nothing(text)) return { label: t.label, value, hint: `vs ${was}`, list };
    }
    const tone = !t.worseUp ? 'neutral' : moved > 0 ? 'fail' : 'ok';
    return { label: t.label, value, delta: { text, tone }, hint: `vs ${was}`, list };
  });
}

const dayOf = (t: number) => new Date(t).toISOString().slice(0, 10);
const today = (now: Date) => Math.floor(now.getTime() / DAY) * DAY;

// twoWeeksStart is 00:00 UTC 13 days before now's day: this week and the week before it, to the day.
export const twoWeeksStart = (now: Date): string => new Date(today(now) - 13 * DAY).toISOString();

// dailySpend lays a caller's spend of the last 7 days beside the 7 days before, day for day. A day with no
// row is 0, and two rows of one day (a key renamed in the window) are summed.
export function dailySpend(rows: SpendRow[], now: Date): { buckets: string[]; week: number[]; before: number[] } {
  const cost = new Map<string, number>();
  for (const r of rows) if (r.day) cost.set(r.day, (cost.get(r.day) ?? 0) + r.cost_usd);
  const days = Array.from({ length: 7 }, (_, i) => today(now) - (6 - i) * DAY);
  return {
    buckets: days.map(dayOf),
    week: days.map((t) => cost.get(dayOf(t)) ?? 0),
    before: days.map((t) => cost.get(dayOf(t - 7 * DAY)) ?? 0),
  };
}

// OPS_LIMIT is the most keys one spend read keeps. The read of an agent's operations asks for them all: the
// server keeps the costliest, and the card ranks by calls, so a cut there could drop the busiest operation.
export const OPS_LIMIT = 1000;

// OperationBar is one line of Calls by operation: an operation, or with no key the sum of the rest.
export interface OperationBar { key?: string; calls: number }

// callsByOperation ranks a caller's operations by calls and keeps the top busiest. The rest is one last bar
// with no key: the operations past the top, the server's own others row, and the calls that name no
// operation. total is every call, so it is the same count as the page's Calls tile.
export function callsByOperation(rows: SpendRow[], top = 10): { bars: OperationBar[]; total: number } {
  const named = rows.filter((r) => !r.others && r.key && r.calls > 0).sort((a, b) => b.calls - a.calls || (a.key! < b.key! ? -1 : 1));
  const bars: OperationBar[] = named.slice(0, top).map((r) => ({ key: r.key!, calls: r.calls }));
  const total = rows.reduce((n, r) => n + Math.max(0, r.calls), 0);
  const rest = total - bars.reduce((n, b) => n + b.calls, 0);
  if (rest > 0) bars.push({ calls: rest });
  return { bars, total };
}

// dayLabel is one of dailySpend's buckets, a UTC day, as "Dec 15". dateShort reads local time, so it gets the
// local midnight of that date: west of UTC the day's own midnight is the evening before.
export function dayLabel(day: string): string {
  const d = new Date(`${day}T00:00:00Z`);
  return dateShort(new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()).toISOString());
}

// recentTraceIds is the first n distinct trace ids of a caller's calls, newest first as the calls come.
export function recentTraceIds(calls: { trace_id?: string }[], n = 5): string[] {
  const out: string[] = [];
  for (const c of calls) {
    if (c.trace_id && !out.includes(c.trace_id)) out.push(c.trace_id);
    if (out.length === n) break;
  }
  return out;
}
