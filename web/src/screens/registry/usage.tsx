// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// useUsage is the calls and spend of the last 7 days by operation, model or vendor, from the spend report. It asks
// the same request the entity previews ask (the same since), so a page with both sends it once. The registry's own
// pages say the last 24 hours instead, as its lists do (opsUse.ts: useOpsUse, useDayUse); this is kept for what
// reads a week, whole UTC days as the spend report sums them.
import type { SpendReport } from '../../api/types';
import { useSharedGet } from '../../lib/objects';

const DAY = 86_400_000;
export const USAGE_DAYS = 7;

// usageSince is 00:00 UTC six days back: the moment the request asks from, and its day for the calls link.
export function usageSince(): { iso: string; day: string } {
  const t = Math.floor(Date.now() / DAY) * DAY - (USAGE_DAYS - 1) * DAY;
  const iso = new Date(t).toISOString();
  return { iso: iso.replace(/\.\d+Z$/, 'Z'), day: iso.slice(0, 10) };
}

export interface Use { calls: number; cost: number }

// useUsage maps each name to its calls and spend; undefined while it loads, when it cannot be read (error
// is then true), or when the name is past the report's limit and summed into its others row, so unknown.
export function useUsage(by: 'operation' | 'model' | 'vendor'): { of(name: string): Use | undefined; since: string; ready: boolean; error: boolean } {
  const since = usageSince();
  const spend = useSharedGet<SpendReport>('/admin/v1/spend', { by, since: since.iso, limit: 1000 });
  const rows = spend.data?.rows ?? [];
  const others = rows.some((r) => r.others);
  return {
    since: since.day,
    ready: spend.data !== undefined,
    error: spend.error !== undefined,
    of: (name) => {
      if (spend.data === undefined) return undefined;
      const mine = rows.filter((r) => r.key === name && !r.others);
      if (!mine.length && others) return undefined;
      return { calls: mine.reduce((n, r) => n + r.calls, 0), cost: mine.reduce((n, r) => n + r.cost_usd, 0) };
    },
  };
}

// UnreadUse says once, in a list's card under its header, that the calls and spend could not be read, in
// the entity preview's words: one line for the list, not one per cell.
export function UnreadUse() {
  return <div className="rg-unread"><span className="muted">Calls and spend, 7 days</span><span className="faint">Could not be read</span></div>;
}

// UnreadUseProp is the same on a page's props line, in place of its Calls and Spend entries.
export function UnreadUseProp() {
  return <div><dt>Calls and spend, 7 days</dt><dd className="faint">Could not be read</dd></div>;
}
