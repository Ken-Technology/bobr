// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The alerts screen: #/alerts lists the project's alerts, #/alerts/<name> opens one in the side
// panel. The rows are the shared table, filtered by state; a person who may change alerts ticks rows to
// edit, rename or delete them together. An admin or the change role creates an alert with New alert, in
// the alert form's drawer; a saved alert opens in its panel.
import { useState } from 'react';
import type { ApiObject } from '../../api/types';
import { ago, count } from '../../lib/format';
import { editRole } from '../../lib/objects';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import { Button, EmptyState, ErrorState, Segmented } from '../../ui/kit';
import { AlertEditor } from './AlertForm';
import { AlertPanel, State } from './AlertPanel';
import { type AlertList, type AlertStatus, lastChange, ruleText, sortAlerts, stateOf, valueText, worstSeries } from './alerts';
import { alertActions } from './AlertsBulk';
import './alerts.css';

// NOTIFICATION_TABS are the parts of Settings > Notifications: the alert rules here, and the
// channels they send to.
export const NOTIFICATION_TABS: { value: 'alerts' | 'channels'; label: string; href: string }[] = [
  { value: 'alerts', label: 'Alert rules', href: href('alerts') },
  { value: 'channels', label: 'Channels', href: href('channels') },
];

// cells are what a line shows past the state: the worst series' value, "<n> series" when there
// are more, and the last change. A null states is no series.
function cells(a: AlertStatus, now: Date) {
  const states = a.states ?? [];
  const worst = worstSeries(states);
  const last = lastChange(states);
  return {
    value: worst ? valueText(worst.value, a.spec) : '-',
    series: states.length > 1 ? `${states.length} series` : '',
    last: last ? ago(last, now) : '-',
  };
}

type Filter = 'all' | 'firing' | 'muted' | 'off';
const FILTERS: { value: Filter; label: string }[] = [
  { value: 'all', label: 'All' }, { value: 'firing', label: 'Firing' }, { value: 'muted', label: 'Muted' }, { value: 'off', label: 'Off' },
];

// inFilter says whether an alert shows under a filter: firing and not muted; muted and on; off.
function inFilter(a: AlertStatus, f: Filter, now: Date): boolean {
  const s = stateOf(a, now);
  if (f === 'firing') return s.text === 'Firing' && !s.muted;
  if (f === 'muted') return s.muted && !a.spec.disabled;
  if (f === 'off') return !!a.spec.disabled;
  return true;
}

export function Alerts({ openName }: { openName?: string }) {
  const list = useApi<AlertList>('/admin/v1/alerts');
  const may = can(useSession(), editRole('alert'));
  const [creating, setCreating] = useState(false);
  const newButton = may && <Button size="sm" onClick={() => setCreating(true)}>New alert</Button>;
  const now = new Date();
  const alerts = sortAlerts(list.data?.alerts ?? [], now);
  // The filter is the screen's own state: the address already holds the open alert. A new filter starts
  // the selection from nothing.
  const [filter, setFilter] = useState<Filter>('all');
  const shown = alerts.filter((a) => inFilter(a, filter, now));
  const sel = useSelection(filter, shown.map((a) => a.name));
  const picked = shown.filter((a) => sel.selected.has(a.name));
  // Rename takes one ticked alert. The bar keeps the actions made at the click, so picked here is that
  // alert: when it is the open one, the panel follows it to its new name.
  const actions = alertActions({ onRenamed: (to) => picked[0]?.name === openName && navigate(href('alerts', to)) });
  const bulk = useBulk({ noun: 'alerts', actions, picked, onClear: sel.clear, reload: list.reload });
  const columns: Column<AlertStatus>[] = [
    { key: 'name', header: 'Name', cell: (a) => <a className="mono al-link" href={href('alerts', a.name)}>{a.name}</a> },
    { key: 'state', header: 'State', phoneAside: true, cell: (a) => <State a={a} now={now} /> },
    { key: 'rule', header: 'Rule', cell: (a) => <span className="al-rule">{ruleText(a.spec)}</span> },
    {
      key: 'value', header: 'Value', align: 'right', cell: (a) => {
        const c = cells(a, now);
        return c.series ? <>{c.value}<small className="al-sub">{c.series}</small></> : c.value;
      },
    },
    {
      key: 'last', header: 'Last change', align: 'right', cell: (a) => {
        const last = cells(a, now).last;
        return last === '-' ? last : <span className="al-when">{last}</span>;
      },
    },
  ];

  let body;
  if (list.error && !list.data) {
    body = <ErrorState error={list.error} onRetry={list.reload} />;
  } else if (!list.data) {
    body = null;
  } else if (!alerts.length) {
    body = (
      <EmptyState title="No alerts yet" action={newButton}>
        An alert watches a number, such as an operation's error rate, and tells your channels when it crosses a line. Alerts can also be
        written with <code className="mono">bobr set alert</code> and listed with <code className="mono">bobr list alert</code>.
      </EmptyState>
    );
  } else {
    body = (
      <div className="scroll al-scroll">
        <div className="al-tools">
          <Segmented<Filter> className="al-filter" label="Filter by state" value={filter} onChange={setFilter}
            options={FILTERS.map((f) => ({
              value: f.value,
              label: <>{f.label} <span className="al-n">{count(alerts.filter((a) => inFilter(a, f.value, now)).length)}</span></>,
            }))} />
        </div>
        {bulk.banner}
        {may && bulk.bar}
        <DataTable rows={shown} columns={columns} rowKey={(a) => a.name} label="Alerts" activeKey={openName}
          onRowClick={(a) => navigate(href('alerts', a.name))} empty="No alerts in this state."
          {...(may ? { selected: sel.selected, onSelect: sel.onSelect } : {})} />
      </div>
    );
  }

  return (
    <div className="al">
      <SectionHeader tab="alerts" actions={newButton} />
      <SubTabs label="Notifications" value="alerts" tabs={NOTIFICATION_TABS} />
      {body}
      {creating && (
        <AlertEditor onClose={() => setCreating(false)}
          onSaved={(saved: ApiObject) => {
            list.reload();
            navigate(href('alerts', saved.name));
          }} />
      )}
      {openName && !creating && (
        <AlertPanel
          key={openName}
          name={openName}
          alert={alerts.find((a) => a.name === openName)}
          loaded={list.data !== undefined && !list.loading}
          onClose={() => navigate('#/alerts')}
          onChanged={list.reload}
        />
      )}
      {bulk.drawer}
    </div>
  );
}
