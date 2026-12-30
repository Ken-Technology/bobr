// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Monitoring > Dashboards: #/dashboards is Overview, #/dashboards/<name> any other, one of bobr's seven or
// one of the project's own. This file finds the dashboard an address names and builds the strip; Board draws
// a preset, OwnBoard one of the project's.
import { type ReactElement, useEffect, useRef } from 'react';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { closeSheet, href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { EmptyState, ErrorState } from '../../ui/kit';
import { toast } from '../../ui/Toast';
import { viewWords } from '../../ui/ViewPicker';
import type { ViewList } from '../analytics/analytics';
import { addressOf, dashHref } from './address';
import { useAdHoc } from './AdHoc';
import { Board } from './Board';
import { DashTabs } from './DashTabs';
import { NewDashboard, OwnBoard } from './Own';
import { presetNamed, PRESETS } from './presets';
import { goneWords, type Stored, storedOf } from './store';

export function Dashboards({ rest, query }: { rest: string[]; query: URLSearchParams }): ReactElement {
  const session = useSession();
  const me = session.principal?.name ?? '';
  const a = addressOf(rest, query);
  const list = useApi<ViewList>('/admin/v1/views');
  const views = list.data?.views ?? [];
  const stored = storedOf(views, me);
  const preset = presetNamed(a.name);
  const own = preset ? undefined : stored.find((s) => s.name === a.name);
  // An Add chart or Edit chart sheet is in the address, which names a dashboard by its name alone, while the
  // person's own dashboard and the project's of that name are two. over is the one the sheet was opened over. When
  // the list, read again, holds another one under the name (their own was deleted elsewhere, so the project's
  // stands there now, or they made their own since) or none, the sheet closes and a line says why. It never opens
  // again over the other dashboard, where its save would be for everyone without a word.
  const asks = a.add === true || a.edit !== undefined;
  const over = useRef<Pick<Stored, 'name' | 'shared'> | undefined>(undefined);
  if (!asks || over.current?.name !== a.name) over.current = asks && own ? { name: own.name, shared: own.shared } : undefined;
  const moved = over.current !== undefined && list.data !== undefined && own?.shared !== over.current.shared;
  // The dashboard with no sheet open: what a sheet that closes leaves, and what the page draws until it has.
  const shut = { ...a, add: undefined, edit: undefined };
  useEffect(() => {
    const was = over.current;
    if (!moved || !was) return;
    // The project's dashboard is still there, under the person's own: nothing was deleted.
    const under = was.shared && views.some((v) => v.page === 'dashboard' && v.name === was.name && v.owner === '');
    toast(under ? `Your own dashboard ${viewWords(was.name)} opens in place of the project's now.` : goneWords(was, views));
    closeSheet(dashHref(shut));
    // Once for a sheet: over stays as it is until the address has let go of the sheet.
  }, [moved]);
  // A chart the address describes itself (measure=, by=, view=) opens large over whichever dashboard this is.
  const adhoc = useAdHoc({ address: a, query, list });
  // Another dashboard opens with the same range and filter, its own grouping, and no chart or sheet open.
  const link = (name: string) => dashHref({ ...a, name, group: undefined, chart: undefined, add: undefined, edit: undefined });
  const tabs = (
    <DashTabs current={a.name}
      tabs={[
        ...PRESETS.map((p) => ({ name: p.name, label: p.label, href: link(p.name) })),
        ...stored.map((s) => ({ name: s.name, label: viewWords(s.name), href: link(s.name), own: true })),
      ]}
      end={list.data && (
        <NewDashboard views={views} me={me} canShare={can(session, 'change')} onChanged={list.reload} onMade={(name) => {
          list.reload();
          navigate(link(name));
        }} />
      )} />
  );
  // A key per dashboard, so one dashboard's answers never draw under another's name. The person's own dashboard and
  // the project's of the same name are two: when one takes the other's place (the person's own was deleted since,
  // or made since), nothing open over the first, such as the question before a delete, stays open over the second.
  if (preset) return <Board key={preset.name} dashboard={preset} address={a} tabs={tabs} adhoc={adhoc} />;
  if (own) {
    return (
      <OwnBoard key={`${own.shared ? 'project' : 'own'}:${own.name}`} stored={own} address={moved ? shut : a} tabs={tabs} views={views}
        canEdit={!own.shared || can(session, 'change')} onChanged={list.reload} adhoc={adhoc} />
    );
  }
  return (
    <div className="dash">
      <SectionHeader tab="dashboards" />
      <div className="dash-bar">{tabs}</div>
      <div className="dash-body">
        {list.error ? <ErrorState error={list.error} onRetry={list.reload} />
          : list.loading ? <div className="dash-wait" role="status" aria-label="Loading the dashboard" />
          : (
            <EmptyState gone icon="chart" title={`No dashboard named ${a.name}`} link={{ label: 'Open Overview', href: href('dashboards') }}>
              It may have been renamed or deleted.
            </EmptyState>
          )}
      </div>
    </div>
  );
}
