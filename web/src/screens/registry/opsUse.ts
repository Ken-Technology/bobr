// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the app knows of an operation's calls in the last 24 hours: how many, the share that failed, the p95 of a
// call's time and what they cost. All four come from one analytics query, so every number of a row and of the
// operation's page is of the same calls. The spend report cannot give that cost: it sums whole UTC days. health
// reads the numbers as the operation's one status, and callsOf is the call list behind them. A model's and a
// vendor's page headers say their own calls and cost of the same 24 hours (useDayUse).
import { howMany } from '../../lib/changeSets';
import { duration, percent } from '../../lib/format';
import { filterHref, termOf } from '../../ui/filter';
import { OTHER, type QueryResult, type QuerySpec, useQuery } from '../analytics/analytics';

const HOUR = 3_600_000;
// The most keys one query answers (internal/analytics/limits.go); the rest fold into one row.
const TOP = 50;
// RANGE is the time the numbers are of, as a header names it: "Calls, 24 hours".
export const RANGE = '24 hours';
// An operation is failing from this share of failed calls up, and a call is slow from this p95 up.
export const FAILING = 0.05;
export const SLOW_MS = 5000;

// OpUse is one operation's numbers of the last 24 hours. A number that is not known is left out: the read is on its
// way or failed, or (folded) the operation is past the TOP with the most calls.
export interface OpUse {
  calls?: number;
  errorRate?: number; // failed calls over calls; none with no call
  p95?: number; // of a call, in ms; none with no call
  cost?: number; // USD
  folded?: boolean;
}

export interface OpsUse {
  of(name: string): OpUse;
  unread: boolean; // the 24 hours could not be read
}

const operationIs = (name: string) => termOf({ key: 'operation', op: 'eq', values: [name] });

// dayStart is where the 24 hours start: the top of an hour, so a redraw within the hour asks the same question and
// useQuery sends nothing.
export const dayStart = (now: number) => new Date(Math.floor(now / HOUR) * HOUR - 24 * HOUR).toISOString();

// daySpec is the query of the 24 hours, of every operation or of the one named.
export function daySpec(now: number = Date.now(), operation?: string): QuerySpec {
  return {
    grain: 'calls', measures: ['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'], by: ['operation'],
    ...(operation === undefined ? {} : { where: operationIs(operation) }),
    since: dayStart(now), limit: TOP, order: '-calls',
  };
}

// useIn reads one operation's numbers out of an answer.
function useIn(data: QueryResult | undefined, name: string): OpUse {
  if (!data) return {};
  const row = data.rows.find((r) => r.keys[0] === name);
  // No row is no call, unless the answer folded the rest: then it is not known.
  if (!row) return data.rows.some((r) => r.keys[0] === OTHER) ? { folded: true } : { calls: 0, cost: 0 };
  const [calls, rate, p95, cost] = row.values;
  const n = calls ?? 0;
  return { calls: n, errorRate: n > 0 ? rate ?? undefined : undefined, p95: n > 0 ? p95 ?? undefined : undefined, cost: cost ?? undefined };
}

// useOpsUse is the numbers of every operation, for the list.
export function useOpsUse(): OpsUse {
  const day = useQuery(daySpec());
  return { unread: day.error !== undefined, of: (name) => useIn(day.data, name) };
}

// useOpUse is one operation's numbers, for its page. It asks for that operation alone, so one past the TOP of the
// list has its numbers too. With no name it asks nothing.
export function useOpUse(name: string | undefined): { use: OpUse; unread: boolean } {
  const day = useQuery(name === undefined ? null : daySpec(Date.now(), name));
  return { use: name === undefined ? {} : useIn(day.data, name), unread: day.error !== undefined };
}

// DayUse is a model's or a vendor's calls of the last 24 hours and what they cost, for its page's header.
export interface DayUse { calls: number; cost: number }

// dayUseSpec is the query of one model's or one vendor's last 24 hours, the range the lists' numbers are of. A model's
// calls are whole calls, as its card (ModelPreview.tsx) and the Operations list count them. A vendor's are the
// attempts it took: a call it failed and another vendor answered is its call too, with what the vendor billed, and
// the call list its chip opens lists it. The question names the one model or vendor, so no top 50 folds it away.
export function dayUseSpec(by: 'model' | 'vendor', name: string, now: number = Date.now()): QuerySpec {
  return {
    grain: by === 'vendor' ? 'attempts' : 'calls', measures: ['calls', 'cost_usd'], by: [by],
    where: termOf({ key: by, op: 'eq', values: [name] }), since: dayStart(now), limit: TOP, order: '-calls',
  };
}

// useDayUse is those numbers. use is undefined while they load and when they cannot be read (error is then true);
// an answer with no row is no call. since is the hour they start at, for the link to the calls they count. With no
// name it asks nothing.
export function useDayUse(by: 'model' | 'vendor', name: string | undefined): { use: DayUse | undefined; since: string; error: boolean } {
  const spec = name === undefined ? null : dayUseSpec(by, name);
  const day = useQuery(spec);
  const row = day.data?.rows.find((r) => r.keys[0] === name);
  return {
    use: day.data === undefined ? undefined : { calls: row?.values[0] ?? 0, cost: row?.values[1] ?? 0 },
    since: spec?.since ?? dayStart(Date.now()),
    error: day.error !== undefined,
  };
}

// failedOf is the filter and the start of the call list an operation's error rate opens. The rate counts the calls
// that ended failed or refused; the list filters attempts, as the API does, so it holds every call with an attempt
// that failed or was refused, also one the next vendor then answered. The tile says that number under the rate
// (analytics' useFailedAttempts).
export function failedOf(name: string, now: number = Date.now()): { q: string; since: string } {
  return { q: `${operationIs(name)} -status:ok`, since: dayStart(now) };
}

// callsOf is the call list behind an operation's numbers: its calls of the same 24 hours. failed is the list
// failedOf names. slow narrows it to the attempts that took that many milliseconds or more ("latency:>=4100") and
// paid to the ones that cost anything ("cost:>0"): terms the server applies, so the list holds every such call of
// the 24 hours. sort orders the list as the call list writes a sort (the highest of a column first), which the
// Calls page applies to the calls it has loaded alone: no number opens it.
export function callsOf(name: string, o: { failed?: boolean; sort?: 'duration' | 'cost'; slow?: number; paid?: boolean } = {}, now: number = Date.now()): string {
  const terms = [
    o.failed ? failedOf(name, now).q : operationIs(name),
    ...(o.slow ? [termOf({ key: 'latency', op: 'gte', values: [String(o.slow)] })] : []),
    ...(o.paid ? [termOf({ key: 'cost', op: 'gt', values: ['0'] })] : []),
  ];
  return filterHref('calls', { q: terms.join(' '), since: dayStart(now), sort: o.sort ? `-${o.sort}` : '' });
}

// slow says the p95 is the operation's problem: its chip is amber then, and so is the mark of an operation that is
// not failing.
export const slow = (u: OpUse): boolean => u.p95 !== undefined && u.p95 >= SLOW_MS;

// health is an operation's last 24 hours as the status mark reads them, the worst of what they say: value is a
// status ui/status.ts knows (ok, error, or none for the empty ring) and label what the mark says. Slow is a state
// the numbers give and no status string says, so it comes as the mark's tone, amber: failing is red and comes first.
export function health(u: OpUse, unread: boolean): { value: string | undefined; label: string; tone?: 'warn' } {
  if (unread) return { value: undefined, label: 'The calls of the last 24 hours could not be read' };
  if (u.calls === undefined) {
    return { value: undefined, label: u.folded ? `Not among the ${TOP} operations with the most calls in the last 24 hours` : 'Loading the calls of the last 24 hours' };
  }
  if (u.calls === 0) return { value: undefined, label: 'No calls in the last 24 hours' };
  if ((u.errorRate ?? 0) >= FAILING) {
    return { value: 'error', label: `Failing: ${percent(u.errorRate ?? 0)} of ${howMany(u.calls, 'call')} failed in the last 24 hours` };
  }
  if (slow(u)) return { value: undefined, tone: 'warn', label: `Slow: a p95 of ${duration(u.p95!)} over ${howMany(u.calls, 'call')} in the last 24 hours` };
  return { value: 'ok', label: `Serving: ${howMany(u.calls, 'call')} in the last 24 hours` };
}

// healthWord is that status in a word or two, for the header of the operation's page, where the tiles say the
// numbers: none while they load.
export function healthWord(u: OpUse, unread: boolean): string | undefined {
  if (unread) return 'Calls not read';
  if (u.calls === undefined) return undefined;
  if (u.calls === 0) return 'No calls';
  return (u.errorRate ?? 0) >= FAILING ? 'Failing' : slow(u) ? 'Slow' : 'Serving';
}
