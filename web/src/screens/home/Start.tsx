// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The get-started row's reads. They are hooks of Home itself, in the row's order, so they are the first
// requests the page sends. With on false (the row is hidden) only the keys and the budgets are read: Home's
// summary tables list them too, from the same two requests.
import type { APIKey, ApiObject, CallList } from '../../api/types';
import { useApi } from '../../lib/useApi';
import type { BudgetList } from '../budgets/budgets';
import type { RunList } from '../evals/evals';
import type { StartReads } from './steps';

const ONE = { limit: 1 };

export interface Read<T> { data?: T; error?: unknown; loading: boolean; reload(): void }

// settled: every read answered. failed: one of them was refused, so "every step done" cannot be trusted. keys
// and budgets are the two reads themselves, for the tables.
export function useStartReads(on: boolean, admin: boolean): { reads: StartReads; settled: boolean; failed: boolean; keys: Read<APIKey[]>; budgets: Read<BudgetList> } {
  const vendors = useApi<ApiObject[]>(on ? '/admin/v1/objects/vendor' : null);
  const models = useApi<ApiObject[]>(on ? '/admin/v1/objects/model' : null);
  const calls = useApi<CallList>(on ? '/admin/v1/calls' : null, ONE);
  const keys = useApi<APIKey[]>(admin ? '/admin/v1/keys' : null);
  const budgets = useApi<BudgetList>('/admin/v1/budgets');
  const runs = useApi<RunList>(on ? '/admin/v1/eval/runs' : null, ONE);
  const all = [vendors, models, calls, keys, budgets, runs];
  return {
    reads: { vendors: vendors.data, models: models.data, calls: calls.data, keys: keys.data, budgets: budgets.data, runs: runs.data },
    settled: all.every((r) => !r.loading),
    failed: all.some((r) => r.error !== undefined),
    keys, budgets,
  };
}
