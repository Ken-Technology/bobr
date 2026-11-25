// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The labels screen at #/labels: a placeholder until an evals task builds it.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { EmptyState, PageHeader } from '../../ui/kit';

export const nav: NavEntry[] = [{ path: 'labels', label: 'Labels', icon: 'label', order: 28 }];

export const screens: ScreenDef[] = [{
  path: 'labels',
  render: () => (
    <>
      <PageHeader icon="label" title="Labels" />
      <EmptyState title="Coming soon">The label queue shows here.</EmptyState>
    </>
  ),
}];
