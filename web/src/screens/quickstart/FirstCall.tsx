// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// FirstCall draws one wait for a first call (useFirstCall): a pulse and a hint while it waits, then the call that
// arrived, with what it ran on, how long it took, what it cost and the link to it. The block is one live region,
// so a screen reader hears the arrival. The call's status is the kit's mark (StatusMark), its operation a linked
// name, its model and vendor tags, its latency and cost the kit's measure chips: nothing here reads a status
// word or writes a number itself.
import type { ReactElement, ReactNode } from 'react';
import { NONE, utcTime } from '../../lib/format';
import { href } from '../../shell/route';
import { CostChip, DurationChip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import { IdChip } from '../../ui/kit';
import { StatusIcon, StatusMark } from '../../ui/StatusIcon';
import type { FirstCallWait } from './useFirstCall';
import './quickstart.css';

const HINT = 'Checks every 3 seconds. Run the snippet in your terminal.';

// hint is the line under "Waiting for the first call...": what the person does to send it. first is false in a
// project that already has calls: the wait is then for "the call", not the first one.
export function FirstCall({ wait, hint = HINT, first = true }: { wait: FirstCallWait; hint?: ReactNode; first?: boolean }): ReactElement {
  const call = wait.call;
  const id = call ? call.call_id || call.id || '' : '';
  return (
    <div className="qs-first">
      <div className={call ? 'qs-wait qs-done' : 'qs-wait'} role="status">
        {call ? <StatusIcon tone="ok" label="Arrived" size={20} /> : <span className="qs-pulse" aria-hidden="true" />}
        <span className="qs-wait-t">
          <b>{call ? (first ? 'The first call arrived' : 'The call arrived') : first ? 'Waiting for the first call...' : 'Waiting for the call...'}</b>
          {!call && <small>{hint}</small>}
          {!call && wait.error && <small>Could not check for calls: {wait.error.message}</small>}
        </span>
      </div>
      {call && (
        <div className="qs-call">
          <div className="qs-call-h">
            <StatusMark value={call.status} />
            <span className="qs-call-op">{call.operation ? <EntityLink kind="operation" name={call.operation} /> : NONE}</span>
            {id && <IdChip value={id} label="call id" />}
            <span className="qs-sp" />
            {call.started_at && <small>Started {utcTime(call.started_at)} UTC</small>}
          </div>
          <div className="qs-call-m">
            {call.model && <EntityLink kind="model" name={call.model} variant="tag" />}
            {call.vendor && <EntityLink kind="vendor" name={call.vendor} variant="tag" />}
            {call.latency_ms !== undefined && <DurationChip ms={call.latency_ms} />}
            {call.cost_usd !== undefined && <CostChip usd={call.cost_usd} />}
            <span className="qs-sp" />
            {id && <a className="qlink" href={href('calls', id)}>Open the call</a>}
          </div>
        </div>
      )}
    </div>
  );
}
