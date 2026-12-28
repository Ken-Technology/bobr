// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The latest calls as a short table, for a card that would list traces and has none to list: a call sent
// outside a trace is under Calls and in no trace list. An agent's page draws it; another page that reads the
// newest calls (Home) can draw the same table from here.
import type { ReactElement } from 'react';
import type { CallRow } from '../../api/types';
import { href, navigate } from '../../shell/route';
import { DataTable } from '../../ui/DataTable';
import { type CallGroup, groupCalls } from '../calls/calls';
import { costDigits } from '../calls/CallCost';
import { callColumns, callId } from '../calls/columns';
import '../calls/calls.css';

export const RECENT_CALLS = 5;
// The call list's columns a short card has room for, in the list's order.
const SHOWN = ['status', 'operation', 'started', 'duration', 'tokens', 'cost', 'model'];
const callHref = (id: string) => href('calls', id);

// recentCalls is the first n calls of the ledger's rows, which come newest first: a call that took several
// attempts is one of them.
export function recentCalls(rows: CallRow[], n = RECENT_CALLS): CallGroup[] {
  return groupCalls(rows).slice(0, n);
}

// RecentCalls lists those calls with the call list's own cells. A call's name is its link, and a press on its
// row opens the call too. brief is for a card of one-line rows (the table's brief): a phone has room for the
// name, how long the call took and when, so the cost is left to wider screens there. Every cost of the column
// has one precision, the list's own rule (costDigits over the calls listed).
export function RecentCalls({ calls, now, label = 'Recent calls', rows = RECENT_CALLS, brief }: {
  calls: CallRow[]; now: Date; label?: string; rows?: number; brief?: boolean;
}): ReactElement {
  const found = recentCalls(calls, rows);
  const columns = callColumns({ now, href: callHref, costDigits: costDigits(found.map((g) => g.cost)) }).filter((col) => SHOWN.includes(col.key))
    .map((col) => (brief && col.key === 'cost' ? { ...col, phone: 'hide' as const } : col));
  return (
    // The call list's cells take their look from the rules under its page's class (screens/calls/calls.css).
    <div className="calls-page">
      <DataTable brief={brief} label={label} rows={found} rowKey={(g) => callId(g) || String(found.indexOf(g))}
        onRowClick={(g) => { if (callId(g)) navigate(callHref(callId(g))); }} columns={columns} />
    </div>
  );
}
