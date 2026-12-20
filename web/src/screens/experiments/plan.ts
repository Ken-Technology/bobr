// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// usePlan asks the server's planner how many units per variant and how many days a test needs. Every number the
// form shows comes from its answer: the browser computes none. planNote says a refusal in words.
import { useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { count, dateShort } from '../../lib/format';
import { isCallMeasure } from './measures';
import { lower } from './words';

export type Plan = components['schemas']['Plan'];
export interface PlanQuery { operation: string; metric: string; mde: number; alpha?: number; unit?: string; share?: number }

// DEFAULT_MDE is the smallest change Start and Ramp plan for when the experiment sets none.
export const DEFAULT_MDE = 0.05;

// WAIT is how long the planner waits after the last change, so typing 10 asks once, not for 1 and then 10.
const WAIT = 500;

// takes says the planner takes q as it is, by the rules of planInput in internal/api/ab_plan.go: a call metric,
// mde above 0 and below 1, alpha above 0 and at most 0.2, share above 0 and at most 1. Anything else it answers
// with a 400, so the form asks nothing until it has what the planner needs.
function takes(q: PlanQuery): boolean {
  const within = (v: number | undefined, lo: number, hi: number) => v === undefined || (v > lo && v <= hi);
  return q.operation !== '' && isCallMeasure(q.metric) && q.mde > 0 && q.mde < 1
    && within(q.alpha, 0, 0.2) && within(q.share, 0, 1);
}

// usePlan is GET /admin/v1/operations/{op}/plan with metric, mde, alpha, unit and share, 500 ms after the last
// change. null asks nothing (no operation, no mde, a measure that is not a call measure), and so does a query the
// planner does not take. An answer for older inputs is dropped.
export function usePlan(q: PlanQuery | null): { plan?: Plan; error?: unknown; loading: boolean } {
  const key = q && takes(q) ? JSON.stringify([q.operation, q.metric, q.mde, q.alpha, q.unit, q.share]) : null;
  const [answer, setAnswer] = useState<{ key: string; plan?: Plan; error?: unknown }>();
  useEffect(() => {
    if (!key) return;
    // JSON writes a missing input as null: it is left out of the query.
    const [operation, metric, mde, alpha, unit, share] = JSON.parse(key) as [string, string, number, number | null, string | null, number | null];
    const query = { metric, mde, alpha: alpha ?? undefined, unit: unit ?? undefined, share: share ?? undefined };
    let live = true;
    const timer = setTimeout(() => {
      api.get<Plan>(`/admin/v1/operations/${encodeURIComponent(operation)}/plan`, query).then(
        (plan) => live && setAnswer({ key, plan }),
        (error: unknown) => live && setAnswer({ key, error }),
      );
    }, WAIT);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [key]);
  const now = answer && answer.key === key ? answer : undefined;
  return { plan: now?.plan, error: now?.error, loading: key !== null && !now };
}

// The planner's 400s when it has too little to plan from (internal/api/ab_plan.go): fewer than 2 units since the
// start of its window, no call that gives the measure, or a measure that is 0 on every call.
const FEW = /^not enough data: (\d+) units since (\S+);/;
const NOTHING = /^not enough data: metric \S+ has nothing to divide by since (\S+)$/;
const ZERO = /^the baseline is 0:/;

export interface PlanNote { quiet: boolean; text: string }

// planNote is what the plan box says for the planner's refusal. Too little to plan from is no fault: a quiet
// sentence, with the date in words. Anything else is a real failure, with the server's message. label is the
// measure's label, one and many the noun of one unit of the split and of more ("tenant", "tenants").
export function planNote(error: unknown, o: { operation: string; label: string; one: string; many: string }): PlanNote {
  const message = error instanceof ApiError ? error.message : '';
  if (error instanceof ApiError && error.status === 400) {
    const few = FEW.exec(message);
    if (few) {
      const n = Number(few[1]);
      const since = dateShort(few[2]);
      return {
        quiet: true,
        text: n === 0 ? `No calls since ${since} to plan from. The plan shows once ${o.operation} has calls.`
          : `Not enough calls to plan from yet: ${count(n)} ${n === 1 ? o.one : o.many} since ${since}. The plan needs at least 2.`,
      };
    }
    const nothing = NOTHING.exec(message);
    if (nothing) {
      return {
        quiet: true,
        text: `None of ${o.operation}'s calls since ${dateShort(nothing[1])} gives a ${lower(o.label)} yet, so there is nothing to plan from.`,
      };
    }
    if (ZERO.test(message)) return { quiet: true, text: `${o.label} is 0 on ${o.operation}'s recent calls, so there is no change to plan for.` };
  }
  return { quiet: false, text: `bobr cannot plan this: ${message || 'something went wrong.'}` };
}
