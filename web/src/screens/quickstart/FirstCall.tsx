// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// FirstCall draws one wait for a first call (useFirstCall): a pulse and a hint while it waits, then the call that
// arrived, with what it ran on, how long it took and what it cost. Its banner says how the call ended (outcome.ts):
// green for one that went through; red for one that was refused or failed, with the server's reason and what to do.
// The block is one live region, so a screen reader hears the arrival. The call's status is the kit's mark
// (StatusMark), its operation, model and vendor the kit's tags, each a link with its card, its latency and cost the
// kit's measure chips: nothing here reads a status word or writes a number itself.
import { type ReactElement, type ReactNode, useEffect, useRef } from 'react';
import { utcTime } from '../../lib/format';
import { href } from '../../shell/route';
import { DurationChip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import { IdChip } from '../../ui/kit';
import { StatusIcon, StatusMark } from '../../ui/StatusIcon';
import { CallCost } from '../calls/CallCost';
import { outcomeOf } from './outcome';
import type { FirstCallWait } from './useFirstCall';
import './quickstart.css';

const HINT = 'Checks every 3 seconds. Run the snippet in your terminal.';

// hint is the line under "Waiting for the first call...": what the person does to send it. first is false in a
// project that already has calls: the wait is then for "the call", not the first one. Once the call arrived the
// line says the asking has stopped, then after, what the caller knows comes next ("Home updates when you close
// this sheet."). After a call that did not go through the asking goes on, and the line says that instead.
// idle is for a wait that has not begun, when there is no key to wait for yet: the same box with a still mark and "Not
// waiting yet", over idle, which says what starts it. Without it the box waits.
// link is the card's own "Open the call": a caller whose bar holds that button says false, so the way to the call
// is on the screen once.
// The card is headed "Call" and the call's id: a call always has an id, and not always an operation. It arrived
// a moment ago by what the wait is, so the card says "just now" and reads no clock; the title holds when the call
// started, as the server wrote it.
// The block comes into view when a call arrives, once: a later call that failed too moves nothing under a person who
// reads the snippet, and the one that then goes through does. It moves with no animation, so reduced motion asks for
// nothing else.
export function FirstCall({ wait, hint = HINT, first = true, after, link = true, idle }: {
  wait: FirstCallWait; hint?: ReactNode; first?: boolean; after?: ReactNode; link?: boolean; idle?: ReactNode;
}): ReactElement {
  const call = wait.call;
  const id = call ? call.call_id || call.id || '' : '';
  const end = call && outcomeOf(call);
  const block = useRef<HTMLDivElement>(null);
  const went = end?.ok;
  useEffect(() => {
    if (went !== undefined) block.current?.scrollIntoView?.({ block: 'nearest' });
  }, [went]);
  return (
    <div className="qs-first" ref={block}>
      <div className={end ? `qs-wait ${end.ok ? 'qs-done' : 'qs-fail'}` : 'qs-wait'} role="status">
        {end ? <StatusIcon tone={end.ok ? 'ok' : 'fail'} label={end.word} size={20} /> : <span className={idle ? 'qs-still' : 'qs-pulse'} aria-hidden="true" />}
        <span className="qs-wait-t">
          <b>{end ? `${first ? 'The first call' : 'The call'} ${end.said}` : idle ? 'Not waiting yet' : first ? 'Waiting for the first call...' : 'Waiting for the call...'}</b>
          {!end && <small>{idle || hint}</small>}
          {end?.why && <small className="qs-why" title={end.why}>{end.why}</small>}
          {end && !end.ok && (
            <small>
              {end.noModel ? <><a className="link" href={href('models')}>Add a model</a>, then run it again.</>
                : end.why ? 'Fix that, then run it again.' : 'Open the call to see why, then run it again.'} Still checking every 3 seconds.
            </small>
          )}
          {!end?.ok && wait.error && <small>Could not check for calls: {wait.error.message}</small>}
          {end?.ok && <small>Stopped checking.{after ? <> {after}</> : null}</small>}
        </span>
      </div>
      {call && (
        <div className="qs-call">
          <div className="qs-call-h">
            <StatusMark value={call.status} />
            <b className="qs-call-n">Call</b>
            {id && <IdChip value={id} label="call id" />}
            <span className="qs-sp" />
            <small>
              {call.started_at
                ? <time dateTime={call.started_at} title={`Started ${utcTime(call.started_at)} UTC`}>Arrived just now</time>
                : 'Arrived just now'}
            </small>
          </div>
          <div className="qs-call-m">
            {call.operation && <EntityLink kind="operation" name={call.operation} variant="tag" />}
            {call.model && <EntityLink kind="model" name={call.model} variant="tag" />}
            {call.vendor && <EntityLink kind="vendor" name={call.vendor} variant="tag" />}
            {call.latency_ms !== undefined && <DurationChip ms={call.latency_ms} />}
            {call.cost_usd !== undefined && <CallCost usd={call.cost_usd} status={call.status} />}
            {link && id && (
              <>
                <span className="qs-sp" />
                <a className="qlink" href={href('calls', id)}>Open the call</a>
              </>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
