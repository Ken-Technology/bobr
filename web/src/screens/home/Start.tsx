// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The get-started row's reads. They are hooks of Home itself, in the row's order, so they are the first
// requests the page sends. With on false (the row is hidden) only the keys and the budgets are read, which Home's
// summary tables list too, from the same two requests, and the newest call that went through: Home's way to the
// sheet that sends a call says whether it sends the first one or another.
import { useCallback } from 'react';
import type { APIKey, ApiObject, CallList } from '../../api/types';
import { useApi } from '../../lib/useApi';
import type { BudgetList } from '../budgets/budgets';
import type { RunList } from '../evals/evals';
import type { StartReads } from './steps';

const ONE = { limit: 1 };
const PASSED = { status: 'ok', limit: 1 };

export interface Read<T> { data?: T; error?: unknown; loading: boolean; reload(): void }

// settled: every read has answered. A read that is asked again keeps its answer until the new one comes, and
// stays settled, so the row does not blink while Home reads again. failed: one of them was refused, so "every
// step done" cannot be trusted. keys and budgets are the two reads themselves, for the tables. reload asks every
// read again. While the row shows, the newest call that went through is asked for only when the newest call did
// not; with the row hidden no newest call is read, so it is always asked for.
export function useStartReads(on: boolean, admin: boolean): {
  reads: StartReads; settled: boolean; failed: boolean; keys: Read<APIKey[]>; budgets: Read<BudgetList>; reload(): void;
} {
  const vendors = useApi<ApiObject[]>(on ? '/admin/v1/objects/vendor' : null);
  const models = useApi<ApiObject[]>(on ? '/admin/v1/objects/model' : null);
  const calls = useApi<CallList>(on ? '/admin/v1/calls' : null, ONE);
  const keys = useApi<APIKey[]>(admin ? '/admin/v1/keys' : null);
  const budgets = useApi<BudgetList>('/admin/v1/budgets');
  const runs = useApi<RunList>(on ? '/admin/v1/eval/runs' : null, ONE);
  const newest = calls.data?.calls[0];
  const passed = useApi<CallList>(!on || (newest && newest.status !== 'ok') ? '/admin/v1/calls' : null, PASSED);
  const all = [vendors, models, calls, keys, budgets, runs, passed];
  const again = all.map((r) => r.reload);
  // Each read's reload keeps its identity, so this one does too.
  const reload = useCallback(() => again.forEach((ask) => ask()), again);
  return {
    reads: { vendors: vendors.data, models: models.data, calls: calls.data, passed: passed.data, keys: keys.data, budgets: budgets.data, runs: runs.data },
    settled: all.every((r) => !r.loading || r.data !== undefined),
    failed: all.some((r) => r.error !== undefined),
    keys, budgets, reload,
  };
}
