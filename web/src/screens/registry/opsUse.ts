// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the operations list and an operation's page know of the calls: the last 24 hours (how many, the share that
// failed, the p95 of a call's time and what they cost) from one analytics query, so every number of a row is of one
// range. health reads the 24 hours as the one status of a row and of a page. The page asks for its operation alone,
// with the 24 hours before beside it (opDaySpec), and writes the answer as four tiles (opTiles).
import { howMany } from '../../lib/changeSets';
import { count, delta, duration, money, NONE, percent } from '../../lib/format';
import { termOf } from '../../ui/filter';
import { OTHER, type QueryResult, type QuerySpec, useQuery } from '../analytics/analytics';

const HOUR = 3_600_000;
// The most keys one query answers (internal/analytics/limits.go); the rest fold into one row.
const TOP = 50;
// An operation is failing from this share of failed calls up, and a call is slow from this p95 up.
export const FAILING = 0.05;
export const SLOW_MS = 5000;

// OpUse is one operation's numbers. A number that is not known is left out: the read is on its way or failed, or
// (folded) the operation is past the TOP with the most calls.
export interface OpUse {
  calls?: number; // in the last 24 hours
  errorRate?: number; // failed calls over calls; none with no call
  p95?: number; // of a call, in ms; none with no call
  cost?: number; // USD, in the last 24 hours
  folded?: boolean;
}

export interface OpsUse {
  of(name: string): OpUse;
  unread: boolean; // the 24 hours could not be read
}

// The measures of the 24 hours, in the order the answer's values come in.
const MEASURES = ['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'];

// daySince is where the 24 hours start: the top of an hour, so a redraw within the hour asks the same question and
// useQuery sends nothing, and a link to the calls behind a number names the same moment.
export function daySince(now: number = Date.now()): string {
  return new Date(Math.floor(now / HOUR) * HOUR - 24 * HOUR).toISOString();
}

// daySpec is the query of the 24 hours, every operation a row.
export function daySpec(now: number = Date.now()): QuerySpec {
  return { grain: 'calls', measures: MEASURES, by: ['operation'], since: daySince(now), limit: TOP, order: '-calls' };
}

// read is one line of the 24 hours as the numbers of an operation: one with no call has no rate and no time.
function read(values: (number | null)[]): OpUse {
  const [calls, rate, p95, cost] = values;
  const n = calls ?? 0;
  return { calls: n, errorRate: n > 0 ? rate ?? undefined : undefined, p95: n > 0 ? p95 ?? undefined : undefined, cost: cost ?? 0 };
}

export function useOpsUse(): OpsUse {
  const day = useQuery(daySpec());
  const rows = day.data?.rows ?? [];
  const folded = rows.some((r) => r.keys[0] === OTHER);
  return {
    unread: day.error !== undefined,
    of: (name) => {
      if (!day.data) return {};
      const row = rows.find((r) => r.keys[0] === name);
      // No row is no call, unless the answer folded the rest: then it is not known.
      if (!row) return folded ? { folded } : { calls: 0, cost: 0 };
      return read(row.values);
    },
  };
}

// opDaySpec is the 24 hours of one operation, with the 24 hours before them for what each number changed by.
export function opDaySpec(name: string, now: number = Date.now()): QuerySpec {
  return { grain: 'calls', measures: MEASURES, where: termOf({ key: 'operation', op: 'eq', values: [name] }), since: daySince(now), compare: 'previous' };
}

// opUse reads opDaySpec's answer as the list reads a row, so the page's status is the row's.
export function opUse(r: QueryResult | undefined): OpUse {
  return r ? read(r.totals.values) : {};
}

// OpTile is one of the page's four numbers, in the words a stat tile takes.
export interface OpTile { key: 'calls' | 'p95' | 'errors' | 'cost'; label: string; value: string; delta?: { text: string; tone: 'ok' | 'fail' | 'neutral' }; hint?: string }

// The tiles in the list's column order; at is the measure's place in MEASURES. A label has no range: the page says
// "Last 24 hours" once, over the four. change is how a tile writes what
// moved: a share of the value before (calls, cost), or the difference itself, in points for a rate and in seconds
// for a time, as Home's and an agent's tiles write theirs. worseUp: more of it is bad news, so a rise is red and a
// fall green. Calls and cost are neither.
const TILES: { key: OpTile['key']; at: number; label: string; write(v: number): string; change?: 'pts' | 's'; worseUp: boolean }[] = [
  { key: 'calls', at: 0, label: 'Calls', write: count, worseUp: false },
  { key: 'p95', at: 2, label: 'p95', write: duration, change: 's', worseUp: true },
  { key: 'errors', at: 1, label: 'Error rate', write: percent, change: 'pts', worseUp: true },
  { key: 'cost', at: 3, label: 'Cost', write: money, worseUp: false },
];

// opTiles reads opDaySpec's answer into the four tiles. Until it is read every number is a dash, and so are the
// rate and the time of a day with no call: there is nothing they are a rate or a time of. The line under a number
// says what it was in the 24 hours before, with what it changed by when those hours had something to measure the
// change against (a call for a rate or a time, some of it for a count or a cost).
export function opTiles(r: QueryResult | undefined): OpTile[] {
  const calls = r?.totals.values[0] ?? 0;
  const callsBefore = r?.totals.previous?.[0] ?? 0;
  return TILES.map((t): OpTile => {
    const tile = { key: t.key, label: t.label };
    if (!r || (t.change && calls <= 0)) return { ...tile, value: NONE };
    const v = r.totals.values[t.at] ?? 0;
    const before = r.totals.previous?.[t.at];
    if (before === undefined || before === null || (t.change && callsBefore <= 0)) return { ...tile, value: t.write(v) };
    const hint = `vs ${t.write(before)}`;
    if (!t.change && before <= 0) return { ...tile, value: t.write(v), hint };
    const text = t.change ? delta(v - before, t.change) : delta((v - before) / before);
    // A change that rounds to nothing is written without a sign, and has no color either.
    const moved = /^\d/.test(text) ? 0 : v - before;
    const tone = !t.worseUp || moved === 0 ? 'neutral' : moved > 0 ? 'fail' : 'ok';
    return { ...tile, value: t.write(v), delta: { text, tone }, hint };
  });
}

// health is an operation's last 24 hours as the status mark reads them: value is a status ui/status.ts knows (ok,
// error, or none for the empty ring) and label what the mark says.
export function health(u: OpUse, unread: boolean): { value: string | undefined; label: string } {
  if (unread) return { value: undefined, label: 'The calls of the last 24 hours could not be read' };
  if (u.calls === undefined) {
    return { value: undefined, label: u.folded ? `Not among the ${TOP} operations with the most calls in the last 24 hours` : 'Loading the calls of the last 24 hours' };
  }
  if (u.calls === 0) return { value: undefined, label: 'No calls in the last 24 hours' };
  if ((u.errorRate ?? 0) >= FAILING) {
    return { value: 'error', label: `Failing: ${percent(u.errorRate ?? 0)} of ${howMany(u.calls, 'call')} failed in the last 24 hours` };
  }
  return { value: 'ok', label: `Serving: ${howMany(u.calls, 'call')} in the last 24 hours` };
}
