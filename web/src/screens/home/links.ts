// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The addresses Home links to that another screen owns, each written once.
import { href } from '../../shell/route';
import { listHref } from '../traces/list';

// QUICKSTART is the sheet "Send your first call". The quickstart screen registers the address and draws the sheet
// over Calls; Home links to it and mounts no sheet of its own.
export const QUICKSTART = href('quickstart');
// CONNECT opens the Agents tab with the grid of clients to connect.
export const CONNECT = `${href('agents')}?connect=`;

// DASHBOARDS is where each tile leads: that measure's chart over 24 hours against the 24 hours before. The chart
// page is #/analytics today; when it moves, its old address moves with its query, and this map is the one place
// to point at a dashboard instead.
export const DASHBOARDS: Record<string, string> = {
  cost_usd: `${href('analytics')}?compare=previous`,
  calls: `${href('analytics')}?measure=calls&compare=previous`,
  error_rate: `${href('analytics')}?measure=error_rate&compare=previous`,
  call_latency_p95_ms: `${href('analytics')}?measure=call_latency_p95_ms&compare=previous`,
};

// tracePeek opens the trace list with one trace beside it.
export const tracePeek = (id: string): string => listHref({ peek: id });
