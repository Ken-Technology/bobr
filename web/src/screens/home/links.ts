// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The addresses Home links to that another screen owns, each written once.
import { href } from '../../shell/route';
import { adhocHref } from '../dashboards/adhoc';
import { listHref } from '../traces/list';

// QUICKSTART is the sheet "Send your first call". The quickstart screen registers the address and draws the sheet:
// opened from Home, over Home. Home links to it and mounts no sheet of its own.
export const QUICKSTART = href('quickstart');
// QUICKSTART_DOCS is the written quickstart, for a person who would rather read first. It leaves the app, so it
// opens in a new tab.
export const QUICKSTART_DOCS: { label: string; href: string; newTab: boolean } = {
  label: 'Read the quickstart', href: 'https://github.com/Ken-Technology/bobr/blob/main/docs/quickstart.md', newTab: true,
};
// CALLS is the Calls list, the whole list behind the day's four numbers.
export const CALLS = href('calls');
// CONNECT opens the Agents tab with the grid of clients to connect.
export const CONNECT = `${href('agents')}?connect=`;

// DASHBOARDS is where each tile leads: that measure's chart by operation, open large over Overview, over 24 hours.
// The open chart always compares with the window before, here the 24 hours before.
const chart = (measure: string): string => adhocHref({ name: 'overview', range: '24h', where: '' }, { measure, by: 'operation' });
export const DASHBOARDS: Record<string, string> = {
  cost_usd: chart('cost_usd'),
  calls: chart('calls'),
  error_rate: chart('error_rate'),
  call_latency_p95_ms: chart('call_latency_p95_ms'),
};

// tracePeek opens the trace list with one trace beside it.
export const tracePeek = (id: string): string => listHref({ peek: id });
