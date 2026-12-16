// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The alerts screen: #/alerts lists the project's alerts, #/alerts/<name> opens one in the side
// panel. The table and the phone's list are both drawn; the stylesheet shows one. An admin or the
// change role creates an alert with New alert, in the alert form's drawer; a saved alert opens in its panel.
import { useState } from 'react';
import type { ApiObject } from '../../api/types';
import { ago } from '../../lib/format';
import { editRole } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { Button, EmptyState, ErrorState } from '../../ui/kit';
import { AlertEditor } from './AlertForm';
import { AlertPanel, State } from './AlertPanel';
import { type AlertList, type AlertStatus, lastChange, ruleText, sortAlerts, valueText, worstSeries } from './alerts';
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

export function Alerts({ openName }: { openName?: string }) {
  const list = useApi<AlertList>('/admin/v1/alerts');
  const may = can(useSession(), editRole('alert'));
  const [creating, setCreating] = useState(false);
  const newButton = may && <Button size="sm" onClick={() => setCreating(true)}>New alert</Button>;
  const now = new Date();
  const alerts = sortAlerts(list.data?.alerts ?? [], now);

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
        <table className="al-table" aria-label="Alerts">
          <thead>
            <tr>
              <th>Name</th><th>State</th><th>Rule</th><th className="r">Value</th><th className="r">Last change</th>
            </tr>
          </thead>
          <tbody>
            {alerts.map((a) => {
              const c = cells(a, now);
              return (
                <tr key={a.name} className={a.name === openName ? 'sel' : undefined} onClick={() => navigate(href('alerts', a.name))}>
                  <td><a className="mono" href={href('alerts', a.name)}>{a.name}</a></td>
                  <td><State a={a} now={now} /></td>
                  <td className="al-rule">{ruleText(a.spec)}</td>
                  <td className="r">
                    {c.value}
                    {c.series && <small className="al-sub">{c.series}</small>}
                  </td>
                  <td className="r al-when">{c.last}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
        <ul className="al-list" aria-label="Alerts list">
          {alerts.map((a) => {
            const c = cells(a, now);
            return (
              <li key={a.name}>
                <a className={a.name === openName ? 'al-item sel' : 'al-item'} href={href('alerts', a.name)}>
                  <span className="al-l1"><b className="mono">{a.name}</b><State a={a} now={now} /></span>
                  <span className="al-l2">{ruleText(a.spec)}</span>
                  <span className="al-l3">{c.series ? `${c.value} (${c.series})` : c.value} · {c.last}</span>
                </a>
              </li>
            );
          })}
        </ul>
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
    </div>
  );
}
