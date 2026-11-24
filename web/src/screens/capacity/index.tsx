// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { NavEntry, ScreenDef } from '../../shell/screens';
import { EmptyState, PageHeader } from '../../ui/kit';

export const nav: NavEntry[] = [{ path: 'capacity', label: 'Capacity', icon: 'gauge', order: 14 }];

export const screens: ScreenDef[] = [{
  path: 'capacity',
  render: () => (
    <>
      <PageHeader icon="gauge" title="Capacity" />
      <EmptyState title="No pools yet">Set a pool on a model's tier with bobr set model.</EmptyState>
    </>
  ),
}];
