// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Monitoring > Dashboards: #/dashboards is Overview, #/dashboards/<name> any other. This file finds the
// dashboard an address names and builds the strip; Board draws it.
import type { ReactElement } from 'react';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { EmptyState } from '../../ui/kit';
import { addressOf, dashHref } from './address';
import { Board } from './Board';
import { DashTabs } from './DashTabs';
import { presetNamed, PRESETS } from './presets';

export function Dashboards({ rest, query }: { rest: string[]; query: URLSearchParams }): ReactElement {
  const a = addressOf(rest, query);
  const d = presetNamed(a.name);
  // Another dashboard opens with the same range and filter, its own grouping, and no chart open.
  const tabs = (
    <DashTabs current={a.name}
      tabs={PRESETS.map((p) => ({ name: p.name, label: p.label, href: dashHref({ ...a, name: p.name, group: undefined, chart: undefined }) }))} />
  );
  if (!d) {
    return (
      <div className="dash">
        <SectionHeader tab="dashboards" />
        <div className="dash-bar">{tabs}</div>
        <div className="dash-body">
          <EmptyState icon="chart" title={`No dashboard named ${a.name}`} link={{ label: 'Open Overview', href: href('dashboards') }}>
            It may have been renamed or deleted.
          </EmptyState>
        </div>
      </div>
    );
  }
  // A key per dashboard, so one dashboard's answers never draw under another's name.
  return <Board key={d.name} dashboard={d} address={a} tabs={tabs} />;
}
