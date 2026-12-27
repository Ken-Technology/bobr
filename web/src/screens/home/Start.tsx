// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The get-started row's reads. They are hooks of Home itself, in the row's order, so they are the first
// requests the page sends; with on false (the row is hidden) none is sent.
import type { APIKey, ApiObject, CallList } from '../../api/types';
import { useApi } from '../../lib/useApi';
import type { BudgetList } from '../budgets/budgets';
import type { RunList } from '../evals/evals';
import type { StartReads } from './steps';

const ONE = { limit: 1 };

// settled: every read answered. failed: one of them was refused, so "every step done" cannot be trusted.
export function useStartReads(on: boolean, admin: boolean): { reads: StartReads; settled: boolean; failed: boolean } {
  const vendors = useApi<ApiObject[]>(on ? '/admin/v1/objects/vendor' : null);
  const models = useApi<ApiObject[]>(on ? '/admin/v1/objects/model' : null);
  const calls = useApi<CallList>(on ? '/admin/v1/calls' : null, ONE);
  const keys = useApi<APIKey[]>(on && admin ? '/admin/v1/keys' : null);
  const budgets = useApi<BudgetList>(on ? '/admin/v1/budgets' : null);
  const runs = useApi<RunList>(on ? '/admin/v1/eval/runs' : null, ONE);
  const all = [vendors, models, calls, keys, budgets, runs];
  return {
    reads: { vendors: vendors.data, models: models.data, calls: calls.data, keys: keys.data, budgets: budgets.data, runs: runs.data },
    settled: all.every((r) => !r.loading),
    failed: all.some((r) => r.error !== undefined),
  };
}
