// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a new alert starts from: five templates and their addresses. A template fills the rule and the name, which
// both stay editable; the budget card has no rule, as a budget's alerts are set on the budget itself.
import type { IconName } from '../../ui/kit';
import type { AlertSpec } from './alerts';

export interface AlertTemplate {
  key: string; // in the address: #/alerts?new=<key>
  title: string;
  hint: string;
  icon: IconName;
  spec?: AlertSpec; // the rule the sheet opens with
  name?: string; // the name it suggests
  to?: string; // a card that leaves for another page
}

// LEAVES is the mark of a card that opens another page in place of the sheet: the arrow the app's links out carry.
export const LEAVES = '\u2192';

export const TEMPLATES: AlertTemplate[] = [
  {
    key: 'error-rate', title: 'Error rate spike', hint: 'The share of failed calls passes a percent in a window of minutes.', icon: 'warn',
    name: 'error-rate-spike', spec: { measure: 'error_rate', window: '5m', condition: { op: '>', value: 0.05 } },
  },
  {
    key: 'cost', title: 'Cost per hour over an amount', hint: 'The calls of the last 60 minutes cost more than the amount you set.', icon: 'dollar',
    name: 'cost-per-hour', spec: { measure: 'cost_usd', window: '60m', condition: { op: '>', value: 10 } },
  },
  {
    key: 'latency', title: 'p95 latency over a time', hint: 'The slowest 5% of calls take longer than a number of seconds.', icon: 'clock',
    name: 'slow-calls', spec: { measure: 'latency_p95_ms', window: '10m', condition: { op: '>', value: 5000 } },
  },
  // This card leaves the page: its line ends in the arrow of a link that does, where the others end in a full stop.
  { key: 'budget', title: 'A budget near its limit', hint: `Set on the budget itself. Opens Spend, Budgets ${LEAVES}`, icon: 'budget', to: '#/budgets' },
  {
    key: 'vendor', title: 'A vendor failing', hint: 'One vendor fails more than a number of calls in a few minutes.', icon: 'vendor',
    name: 'vendor-failing', spec: { measure: 'errors', by: 'vendor', window: '5m', condition: { op: '>', value: 10 } },
  },
];

// CUSTOM is the key of the sheet that starts from no template.
export const CUSTOM = 'custom';

export function templateOf(key: string): AlertTemplate | undefined {
  return TEMPLATES.find((t) => t.key === key);
}

// newHref adds new to list, the list's address with its filter: alone it is the template page, with a key the
// sheet from that template. newHref('#/alerts?state=firing', 'cost') is '#/alerts?state=firing&new=cost'.
export function newHref(list: string, key?: string): string {
  return `${list}${list.includes('?') ? '&' : '?'}${key ? `new=${encodeURIComponent(key)}` : 'new'}`;
}
