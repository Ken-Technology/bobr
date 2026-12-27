// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the operations list and an operation's page know of an operation's calls: the last 24 hours (how many, the
// share that failed, the p95 of a call's time and what they cost) from one analytics query, so every number of a row
// is of one range. health reads the 24 hours as the row's one status.
import { howMany } from '../../lib/changeSets';
import { percent } from '../../lib/format';
import { termOf } from '../../ui/filter';
import { OTHER, type QuerySpec, useQuery } from '../analytics/analytics';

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

// daySpec is the query of the 24 hours. It starts at the top of an hour, so a redraw within the hour asks the same
// question and useQuery sends nothing.
const MEASURES = ['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'];
const daySince = (now: number) => new Date(Math.floor(now / HOUR) * HOUR - 24 * HOUR).toISOString();

export function daySpec(now: number = Date.now()): QuerySpec {
  return { grain: 'calls', measures: MEASURES, by: ['operation'], since: daySince(now), limit: TOP, order: '-calls' };
}

// opSpec is the same 24 hours for one operation, asked by its name: an operation past the list's TOP has its
// numbers on its own page.
export function opSpec(name: string, now: number = Date.now()): QuerySpec {
  return { grain: 'calls', measures: MEASURES, where: termOf({ key: 'operation', op: 'eq', values: [name] }), since: daySince(now) };
}

// useOf reads one row of the answer: no call has no rate and no p95, and cost nothing.
function useOf(values: (number | null)[]): OpUse {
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
      return useOf(row.values);
    },
  };
}

// useOpUse is one operation's last 24 hours, for its page: the numbers its row on the list has, asked by name.
// loading until the answer is here; unread when it could not be read.
export function useOpUse(name: string | undefined): { use: OpUse; unread: boolean; loading: boolean } {
  // The spec is rebuilt each draw and is the same text within an hour, which is what useQuery compares.
  const day = useQuery(name ? opSpec(name) : null);
  const total = day.data?.totals?.values ?? day.data?.rows?.[0]?.values;
  return { use: day.data ? (total ? useOf(total) : { calls: 0, cost: 0 }) : {}, unread: day.error !== undefined, loading: day.data === undefined && day.error === undefined };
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
