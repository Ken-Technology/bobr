// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { NavEntry, ScreenDef } from '../../shell/screens';
import { EmptyState, PageHeader } from '../../ui/kit';

export const nav: NavEntry[] = [{ path: 'budgets', label: 'Budgets', icon: 'budget', order: 12 }];

export const screens: ScreenDef[] = [{
  path: 'budgets',
  render: () => (
    <>
      <PageHeader icon="budget" title="Budgets" />
      <EmptyState title="No budgets yet">Set one with bobr set budget.</EmptyState>
    </>
  ),
}];
