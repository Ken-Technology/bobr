// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The evals screen at #/evals: a placeholder until an evals task builds it.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { EmptyState, PageHeader } from '../../ui/kit';

export const nav: NavEntry[] = [{ path: 'evals', label: 'Evals', icon: 'eval', order: 26 }];

export const screens: ScreenDef[] = [{
  path: 'evals',
  render: () => (
    <>
      <PageHeader icon="eval" title="Evals" />
      <EmptyState title="Coming soon">Runs and suites show here.</EmptyState>
    </>
  ),
}];
