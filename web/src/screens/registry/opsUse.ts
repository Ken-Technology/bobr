// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the app knows of an operation's calls in the last 24 hours: how many, the share that failed, the p95 of a
// call's time and what they cost. All four come from one analytics query, so every number of a row and of the
// operation's page is of the same calls. The spend report cannot give that cost: it sums whole UTC days. health
// reads the numbers as the operation's one status, and callsOf is the call list behind them. A model's and a
// vendor's page headers say their own calls and cost of the same 24 hours (useDayUse).
//
// A call keeps the name it was made under, and the analytics query groups and filters by that name. So the numbers of
// a renamed operation, model or vendor are under its name and the names it had (former_names): a question that names
// it names them too, as more values of the one filter, and the rows of its names are read as one (rowsAsOne). The
// call list a number opens matches former names by itself, so the two count the same calls.
import { useEffect, useState } from 'react';
import type { ApiObject } from '../../api/types';
import { howMany } from '../../lib/changeSets';
import { duration, percent } from '../../lib/format';
import { filterHref, termOf } from '../../ui/filter';
import { OTHER, type QueryResult, type QueryRow, type QuerySpec, useQuery } from '../analytics/analytics';

const HOUR = 3_600_000;
// The most keys one query answers (internal/analytics/limits.go); the rest fold into one row.
const TOP = 50;
// RANGE is the time the numbers are of, as a header names it: "Calls, 24 hours".
export const RANGE = '24 hours';
// An operation is failing from this share of failed calls up, and a call is slow from this p95 up.
export const FAILING = 0.05;
export const SLOW_MS = 5000;

// OpUse is one operation's numbers of the last 24 hours. A number that is not known is left out: the read is on its
// way (loading) or failed, or (folded) the operation is past the TOP with the most calls.
export interface OpUse {
  calls?: number;
  errorRate?: number; // failed calls over calls; none with no call
  p95?: number; // of a call, in ms; none with no call
  cost?: number; // USD
  folded?: boolean;
  loading?: boolean;
}

export interface OpsUse {
  of(name: string): OpUse;
  unread: boolean; // the 24 hours could not be read
  // whole is every call of the 24 hours and what they cost, the answer's totals: also the calls under a name the
  // project has no operation for (ingested from an app's own spans, or made before an operation was deleted), which
  // no row of the list holds. Only the list's own read gives it, once it is answered.
  whole?: { calls: number; cost: number };
}

// Named is what the numbers need of a registry object: its name, and the names it had.
export type Named = Pick<ApiObject, 'name' | 'former_names'>;

// namesOf is every name an object's calls of the 24 hours can be under: its own first, then the ones it had.
export const namesOf = (name: string, former?: readonly string[]): string[] => [...new Set([name, ...(former ?? [])])];

// formerOf is each object's former names by its name.
const formerOf = (objects: readonly Named[] = []) => new Map(objects.map((o) => [o.name, o.former_names]));

// rowsAsOne reads the rows of one object's names as one row of values: none for no row, and one row as it is. Of
// several, a count and a cost add up. at.rate is where a share of the calls is (the error rate): the share of the
// calls together, each row's weighed by its calls, which are the values' first. at.p95 is where a p95 is: the
// highest of the rows', since the rows do not hold the times the p95 of them together is of, and that one is never
// above it. whole is the answer's totals when the question named these names alone: its share and its p95 are of the
// same calls together, so they are taken as they are where it has them.
export function rowsAsOne(rows: readonly QueryRow[], at: { rate?: number; p95?: number } = {}, whole?: QueryRow): (number | null)[] {
  if (rows.length < 2) return rows[0]?.values ?? [];
  const calls = rows.reduce((n, r) => n + (r.values[0] ?? 0), 0);
  return rows[0].values.map((_, i) => {
    const each = rows.map((r) => r.values[i] ?? null);
    if (i === at.rate || i === at.p95) {
      const all = whole?.values[i];
      if (all != null) return all;
      const known = each.filter((v): v is number => v !== null);
      if (!known.length) return null;
      if (i === at.p95) return Math.max(...known);
      return calls > 0 ? rows.reduce((n, r) => n + (r.values[i] ?? 0) * (r.values[0] ?? 0), 0) / calls : null;
    }
    return each.every((v) => v === null) ? null : each.reduce<number>((n, v) => n + (v ?? 0), 0);
  });
}

// operationIs is the filter of one operation's calls. With former it is the filter of a question, which names the
// names the operation had too; a link to the call list names it alone, and the list finds the rest.
const operationIs = (name: string, former?: readonly string[]) => termOf({ key: 'operation', op: 'eq', values: namesOf(name, former) });

// dayStart is where the 24 hours start: the top of an hour, so a redraw within the hour asks the same question and
// useQuery sends nothing.
export const dayStart = (now: number) => new Date(Math.floor(now / HOUR) * HOUR - 24 * HOUR).toISOString();

// daySpec is the query of the 24 hours, of every operation or of the one named, with the names it had (former).
export function daySpec(now: number = Date.now(), operation?: string, former?: readonly string[]): QuerySpec {
  return {
    grain: 'calls', measures: ['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'], by: ['operation'],
    ...(operation === undefined ? {} : { where: operationIs(operation, former) }),
    since: dayStart(now), limit: TOP, order: '-calls',
  };
}

// useIn reads one operation's numbers out of an answer: the rows of its names as one. alone says the question named
// these names alone, so the answer's totals are of them together.
function useIn(data: QueryResult | undefined, names: readonly string[], alone = false): OpUse {
  if (!data) return {};
  const rows = data.rows.filter((r) => names.includes(r.keys[0]));
  // No row is no call, unless the answer folded the rest: then it is not known. With a row and a fold, a former
  // name's few calls can be in the fold: the number is then of the rows the answer holds.
  if (!rows.length) return data.rows.some((r) => r.keys[0] === OTHER) ? { folded: true } : { calls: 0, cost: 0 };
  const [calls, rate, p95, cost] = rowsAsOne(rows, { rate: 1, p95: 2 }, alone ? data.totals : undefined);
  const n = calls ?? 0;
  return { calls: n, errorRate: n > 0 ? rate ?? undefined : undefined, p95: n > 0 ? p95 ?? undefined : undefined, cost: cost ?? undefined };
}

// waiting is the numbers of a read that has no answer: on its way, or failed.
const waiting = (error: unknown): OpUse => (error === undefined ? { loading: true } : {});

// useOpsUse is the numbers of every operation, for the list. operations is the registry's: an operation's calls
// under a name it had are its calls too.
export function useOpsUse(operations?: readonly Named[]): OpsUse {
  const day = useQuery(daySpec());
  const former = formerOf(operations);
  const [calls, , , cost] = day.data?.totals?.values ?? [];
  return {
    unread: day.error !== undefined,
    of: (name) => (day.data ? useIn(day.data, namesOf(name, former.get(name))) : waiting(day.error)),
    whole: typeof calls === 'number' ? { calls, cost: cost ?? 0 } : undefined,
  };
}

// useOpUse is one operation's numbers, for its page. It asks for that operation alone, so one past the TOP of the
// list has its numbers too, and under the names it had (former) too. With no name it asks nothing.
export function useOpUse(name: string | undefined, former?: readonly string[]): { use: OpUse; unread: boolean } {
  const day = useQuery(name === undefined ? null : daySpec(Date.now(), name, former));
  const use = name === undefined ? {} : day.data ? useIn(day.data, namesOf(name, former), true) : waiting(day.error);
  return { use, unread: day.error !== undefined };
}

// opsSpecs are the questions of the named operations' 24 hours, for a list that says each one's numbers however
// many calls it had (Replace): each question names its operations, with the names they had, so no top TOP folds one
// away. A question names TOP names at most: an answer holds no more rows than that, and TOP names of the longest a
// name can be (128 characters) are a tenth of what a query's body may hold (64 KB). The names are sorted, so a list
// that comes in another order asks the same questions.
export function opsSpecs(names: readonly string[], operations: readonly Named[] = [], now: number = Date.now()): { spec: QuerySpec; names: string[] }[] {
  const former = formerOf(operations);
  const chunks: { names: string[]; values: string[] }[] = [];
  for (const name of [...new Set(names)].sort()) {
    const values = namesOf(name, former.get(name));
    const last = chunks[chunks.length - 1];
    if (last && last.values.length + values.length <= TOP) {
      last.names.push(name);
      last.values.push(...values);
    } else {
      chunks.push({ names: [name], values });
    }
  }
  return chunks.map((c) => ({
    names: c.names,
    spec: { ...daySpec(now), where: termOf({ key: 'operation', op: 'eq', values: [...new Set(c.values)] }) },
  }));
}

// useOpsUseOf is the numbers of the named operations, each by name (opsSpecs). The questions go one after another:
// a project runs few queries at once (internal/analytics/limits.go), and the page has others to ask. An operation
// whose question is out or waits its turn is loading, and one whose question failed has no number (unread is then
// true); the others keep theirs.
export function useOpsUseOf(names: readonly string[], operations?: readonly Named[]): OpsUse {
  const asks = opsSpecs(names, operations);
  const keys = asks.map((a) => JSON.stringify(a.spec));
  const [got, setGot] = useState<ReadonlyMap<string, { data?: QueryResult; error?: unknown }>>(new Map());
  const at = keys.findIndex((k) => !got.has(k));
  const key = at < 0 ? undefined : keys[at];
  const day = useQuery(at < 0 ? null : asks[at].spec);
  useEffect(() => {
    if (key === undefined || day.loading) return;
    setGot((g) => new Map(g).set(key, { data: day.data, error: day.error }));
    // day's data and error are the answer to key once it no longer loads.
  }, [key, day.loading]);
  const former = formerOf(operations);
  return {
    unread: keys.some((k) => got.get(k)?.error !== undefined),
    of: (name) => {
      const i = asks.findIndex((a) => a.names.includes(name));
      // An operation that was not named was not asked for: nothing is on its way.
      if (i < 0) return {};
      const answer = got.get(keys[i]);
      return answer?.data ? useIn(answer.data, namesOf(name, former.get(name))) : waiting(answer?.error);
    },
  };
}

// DayUse is a model's or a vendor's calls of the last 24 hours and what they cost, for its page's header.
export interface DayUse { calls: number; cost: number }

// dayUseSpec is the query of one model's or one vendor's last 24 hours, the range the lists' numbers are of. A model's
// calls are whole calls, as its card (ModelPreview.tsx) and the Operations list count them. A vendor's are the
// attempts it took: a call it failed and another vendor answered is its call too, with what the vendor billed, and
// the call list its chip opens lists it. The question names the one model or vendor, so no top 50 folds it away,
// and the names it had (former): the calls of the 24 hours made before a rename are under those.
export function dayUseSpec(by: 'model' | 'vendor', name: string, now: number = Date.now(), former?: readonly string[]): QuerySpec {
  return {
    grain: by === 'vendor' ? 'attempts' : 'calls', measures: ['calls', 'cost_usd'], by: [by],
    where: termOf({ key: by, op: 'eq', values: namesOf(name, former) }), since: dayStart(now), limit: TOP, order: '-calls',
  };
}

// useDayUse is those numbers, the rows of its names summed. use is undefined while they load and when they cannot be
// read (error is then true); an answer with no row is no call. since is the hour they start at, for the link to the
// calls they count, which finds the ones under a former name by itself. With no name it asks nothing.
export function useDayUse(by: 'model' | 'vendor', name: string | undefined, former?: readonly string[]): { use: DayUse | undefined; since: string; error: boolean } {
  const spec = name === undefined ? null : dayUseSpec(by, name, Date.now(), former);
  const day = useQuery(spec);
  const names = name === undefined ? [] : namesOf(name, former);
  const [calls, cost] = rowsAsOne((day.data?.rows ?? []).filter((r) => names.includes(r.keys[0])));
  return {
    use: day.data === undefined ? undefined : { calls: calls ?? 0, cost: cost ?? 0 },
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
