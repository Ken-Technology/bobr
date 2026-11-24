// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The alerts screen: #/alerts. An empty state until the alerts page lands; its sidebar line stays.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { EmptyState, PageHeader } from '../../ui/kit';

function AlertsPlaceholder() {
  return (
    <>
      <PageHeader icon="bell" title="Alerts" />
      <EmptyState title="No alerts page yet">
        Alerts are registry objects: write one with <code className="mono">bobr set alert NAME --spec</code> and list them with <code className="mono">bobr list alert</code>.
      </EmptyState>
    </>
  );
}

export const screens: ScreenDef[] = [{ path: 'alerts', render: () => <AlertsPlaceholder /> }];

export const nav: NavEntry[] = [{ path: 'alerts', label: 'Alerts', icon: 'bell', order: 54 }];
