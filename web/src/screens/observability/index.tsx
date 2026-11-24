// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The observability screen: #/observability. An empty state until the observability page lands. It
// is not a sidebar line: Settings stays highlighted while it is open.
import type { ScreenDef } from '../../shell/screens';
import { EmptyState, PageHeader } from '../../ui/kit';

function ObservabilityPlaceholder() {
  return (
    <>
      <PageHeader icon="pulse" title="Observability" />
      <EmptyState title="No observability page yet">
        Exporters, channels and ingest live in the settings object: read it with <code className="mono">bobr get settings project</code>.
      </EmptyState>
    </>
  );
}

export const screens: ScreenDef[] = [{ path: 'observability', nav: 'settings', render: () => <ObservabilityPlaceholder /> }];
