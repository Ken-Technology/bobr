// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The datasets screen at #/datasets: a placeholder until an evals task builds it.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { EmptyState, PageHeader } from '../../ui/kit';

export const nav: NavEntry[] = [{ path: 'datasets', label: 'Datasets', icon: 'table', order: 29 }];

export const screens: ScreenDef[] = [{
  path: 'datasets',
  render: () => (
    <>
      <PageHeader icon="table" title="Datasets" />
      <EmptyState title="Coming soon">Datasets and their cases show here.</EmptyState>
    </>
  ),
}];
