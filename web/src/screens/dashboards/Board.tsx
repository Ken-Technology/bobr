// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One dashboard, drawn: the section's header, the strip of dashboards, the bar, the stat tiles of a
// dashboard that has them, and the grid. The address holds the range, the grouping and the filter.
import type { ReactElement, ReactNode } from 'react';
import { ApiError } from '../../api/client';
import type { APIKey } from '../../api/types';
import { delta, NONE } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { termOf } from '../../ui/filter';
import { Button, EmptyState } from '../../ui/kit';
import { StatTile } from '../../ui/StatTile';
import { columnOf, drillHref, formatValue, totalOf } from '../analytics/analytics';
import { kindOf } from '../keys/spenders';
import { type DashAddress, dashHref, GROUP_OPTIONS } from './address';
import { DashBar } from './DashBar';
import { DashGrid } from './DashGrid';
import { groupOf, planFor, type Scope, whereOf, windowOf } from './plan';
import type { ChartDef, Dashboard } from './presets';
import { useClock, useDashboard } from './useDashboard';

const VS: Record<string, string> = { '24h': 'vs the 24 hours before', '7d': 'vs the 7 days before', '30d': 'vs the 30 days before' };
// How a comparison names the range and the window before it in a chart's legend. A fixed window has no such words.
const WORDS: Record<string, [string, string]> = {
  '24h': ['Last 24 hours', 'Previous 24 hours'], '7d': ['Last 7 days', 'Previous 7 days'], '30d': ['Last 30 days', 'Previous 30 days'],
};

export function Board({ dashboard: d, address: a, tabs, actions, cardActions, empty }: {
  dashboard: Dashboard;
  address: DashAddress;
  tabs: ReactNode; // the strip of dashboards
  actions?: ReactNode; // the header's buttons
  cardActions?(c: ChartDef): ReactNode; // a card's own controls, after its total and before its expand control
  empty?: ReactNode; // drawn for a dashboard with no chart
}): ReactElement {
  const session = useSession();
  // The window moves with the range, not with a re-render, a grouping or a filter.
  const clock = useClock(`${a.name} ${a.range} ${a.since ?? ''} ${a.until ?? ''}`);
  // caller is a key's name, an agent's or an API key's. Who may list the keys sees the Agents preset narrowed
  // to the agents' names; everyone else sees every caller, and the cards say "by caller".
  const narrow = d.preset && d.name === 'agents' && can(session, 'admin');
  const keys = useApi<APIKey[]>(narrow ? '/admin/v1/keys' : null);
  const agents = narrow ? (keys.data ?? []).filter((k) => kindOf(k) === 'agent').map((k) => k.name) : [];
  // own is the grouping with none in the address: the preset's, or each chart's own on a stored dashboard.
  const own = d.preset ? (d.by ?? 'none') : 'own';
  const group = a.group === undefined ? own : (a.group ?? 'none');
  const groups = d.preset ? GROUP_OPTIONS : [{ value: 'own', label: 'As saved' }, ...GROUP_OPTIONS];
  const where = [agents.length ? termOf({ key: 'caller', op: 'eq', values: agents }) : '', a.where.trim()].filter(Boolean).join(' ');
  const scope: Scope = {
    ...windowOf(a, clock.now), by: group === 'own' ? undefined : group === 'none' ? null : group, where, compare: d.tiles.length > 0,
  };
  const plan = planFor(d, scope);
  // The Agents preset waits for the keys, so it asks once and not again with the names.
  const waiting = narrow && keys.loading;
  const { answerOf, reload } = useDashboard(waiting ? [] : plan.requests);
  const answers = plan.requests.map((r) => answerOf(r.id));
  // A filter the server refuses fails every request the same way: it is said once.
  const refused = answers.map((x) => x.error).find((e): e is ApiError => e instanceof ApiError && e.status === 400);
  const blank = !waiting && answers.length > 0 && answers.every((x) => x.data !== undefined && x.data.rows.length === 0);
  const go = (patch: Partial<DashAddress>) => navigate(dashHref({ ...a, chart: undefined, ...patch }));
  const clear = <Button onClick={() => go({ where: '' })}>Clear filter</Button>;
  const refresh = () => {
    clock.refresh();
    reload();
  };
  // Until the expanded chart is built, a card opens its measure on the Analytics page.
  const expandFor = (c: ChartDef): string => {
    const q = [`measure=${encodeURIComponent(c.query.measures?.[0] ?? 'calls')}`, `by=${encodeURIComponent(groupOf(c, scope) ?? 'operation')}`];
    if (a.since && a.until) q.push(`since=${encodeURIComponent(a.since)}`, `until=${encodeURIComponent(a.until)}`);
    else q.push(`range=${a.range}`);
    if (whereOf(c, scope)) q.push(`where=${encodeURIComponent(whereOf(c, scope))}`);
    return `#/analytics?${q.join('&')}`;
  };

  return (
    <div className="dash">
      <SectionHeader tab="dashboards" actions={actions} />
      <div className="dash-bar">
        {tabs}
        <DashBar address={a} group={group} groups={groups}
          onRange={(range) => go({ range, since: undefined, until: undefined })}
          onGroup={(g) => go({ group: g === own ? undefined : g === 'none' ? null : g })}
          onWhere={(w) => go({ where: w })} />
      </div>
      <div className="dash-body">
        {refused ? <EmptyState icon="warn" title="This filter cannot run" action={clear}>{refused.message}</EmptyState>
          : d.charts.length === 0 ? empty
          : blank && a.where.trim() ? <EmptyState icon="filter" title="No calls match this filter" action={clear}>Clear the filter to see every call in the range.</EmptyState>
          : blank ? <EmptyState icon="chart" title="No calls in this range" action={<Button onClick={refresh}>Refresh</Button>}>Calls made through bobr show up here within a minute.</EmptyState>
          : (
            <>
              {d.tiles.length > 0 && (
                <div className="tiles dash-tiles">
                  {d.tiles.map((m) => {
                    const c = d.charts.find((x) => x.query.measures?.[0] === m);
                    const res = c ? answerOf(plan.of[c.key]) : undefined;
                    const t = res?.data && totalOf(res.data, m);
                    // The change against the window before, when that window had a value to compare with. Without
                    // one (a request that failed, a window before with nothing in it) the tile says no "vs".
                    const change = t && t.previous ? delta((t.value - t.previous) / t.previous) : undefined;
                    return (
                      <StatTile key={m} label={c?.title ?? m} loading={!res || res.loading}
                        value={t && res?.data ? formatValue(t.value, columnOf(res.data, m).unit) : NONE}
                        delta={change ? { text: change, tone: 'neutral' } : undefined}
                        hint={!change ? undefined : a.since && a.until ? 'vs the window before' : (VS[a.range] ?? 'vs the window before')}
                        href={drillHref({ where, by: [], keys: [], measure: m, since: scope.since, until: scope.until })} />
                    );
                  })}
                </div>
              )}
              <DashGrid charts={d.charts} scope={scope} plan={plan} answerOf={answerOf} reload={reload} now={clock.now}
                expandFor={expandFor} byLabel={agents.length ? 'agent' : undefined} cardActions={cardActions}
                words={a.since && a.until ? undefined : WORDS[a.range]} />
            </>
          )}
      </div>
    </div>
  );
}
