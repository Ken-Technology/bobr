// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges screen at #/judges: a placeholder until an evals task builds it.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { EmptyState, PageHeader } from '../../ui/kit';

export const nav: NavEntry[] = [{ path: 'judges', label: 'Judges', icon: 'scale', order: 27 }];

export const screens: ScreenDef[] = [{
  path: 'judges',
  render: () => (
    <>
      <PageHeader icon="scale" title="Judges" />
      <EmptyState title="Coming soon">Judges and their calibration show here.</EmptyState>
    </>
  ),
}];
