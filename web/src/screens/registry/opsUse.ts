// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the operations list knows of each operation's calls: the last 24 hours (how many, the share that failed and
// the p95 of a call's time) from one analytics query, and the cost of the last 7 days from the spend report the
// entity previews already ask. health reads the 24 hours as the row's one status.
import { howMany } from '../../lib/changeSets';
import { percent } from '../../lib/format';
import { OTHER, type QuerySpec, useQuery } from '../analytics/analytics';
import { useUsage } from './usage';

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
  cost?: number; // USD, in the last 7 days
  folded?: boolean;
}

export interface OpsUse {
  of(name: string): OpUse;
  unread: boolean; // the 24 hours could not be read
}

// daySpec is the query of the 24 hours. It starts at the top of an hour, so a redraw within the hour asks the same
// question and useQuery sends nothing.
export function daySpec(now: number = Date.now()): QuerySpec {
  return {
    grain: 'calls', measures: ['calls', 'error_rate', 'call_latency_p95_ms'], by: ['operation'],
    since: new Date(Math.floor(now / HOUR) * HOUR - 24 * HOUR).toISOString(), limit: TOP, order: '-calls',
  };
}

export function useOpsUse(): OpsUse {
  const day = useQuery(daySpec());
  const week = useUsage('operation');
  const rows = day.data?.rows ?? [];
  const folded = rows.some((r) => r.keys[0] === OTHER);
  return {
    unread: day.error !== undefined,
    of: (name) => {
      const cost = week.of(name)?.cost;
      if (!day.data) return { cost };
      const row = rows.find((r) => r.keys[0] === name);
      // No row is no call, unless the answer folded the rest: then it is not known.
      if (!row) return folded ? { cost, folded } : { calls: 0, cost };
      const [calls, rate, p95] = row.values;
      const n = calls ?? 0;
      return { calls: n, errorRate: n > 0 ? rate ?? undefined : undefined, p95: n > 0 ? p95 ?? undefined : undefined, cost };
    },
  };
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
