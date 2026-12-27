// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The templates New budget starts from; BudgetForm.tsx offers them as cards. A template is a filled form: the limit,
// the window, what gets a limit of its own and what happens when it is spent. Every one is a valid budget as it
// stands. name is the name the form suggests, which stays editable; no name is one the demo uses. A hint holds no
// amount: the form shows the limit, formatted.
import type { IconName } from '../../ui/kit';
import type { BudgetSpec } from './budgets';

export interface BudgetTemplate {
  key: string;
  title: string;
  hint: string;
  icon: IconName;
  name: string;
  initial: BudgetSpec;
}

export const BUDGET_TEMPLATES: BudgetTemplate[] = [
  {
    key: 'project', title: 'Project cap, watch only', hint: 'One monthly limit on the whole project. It counts and alerts, and never changes a call.',
    icon: 'bell', name: 'project-monthly',
    initial: { limit: 500, mode: 'observe', alert_at: [0.5, 0.8, 1] },
  },
  {
    key: 'operation', title: 'Daily cap per operation, reroute',
    hint: 'Each operation gets its own daily limit. Past it, calls move to the next vendor of their route.',
    icon: 'fallback', name: 'operation-daily',
    initial: { limit: 25, window: 'day', split_by: ['operation'] },
  },
  {
    key: 'tenant', title: 'Monthly limit per tenant, block', hint: "Each tenant gets its own monthly limit. Past it, that tenant's calls are refused.",
    icon: 'users', name: 'tenant-monthly',
    initial: { limit: 100, split_by: ['tenant'], hard: true, alert_at: [0.8, 1] },
  },
  {
    key: 'tokens', title: 'Daily tokens per model, block', hint: 'Each model gets a daily limit in tokens. Past it, calls to that model are refused.',
    icon: 'tokens', name: 'model-tokens-daily',
    initial: { limit: 5000000, metric: 'tokens', window: 'day', split_by: ['model'], hard: true },
  },
];
