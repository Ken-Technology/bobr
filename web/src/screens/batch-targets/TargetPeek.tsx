// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One batch target beside the list, in the kit's Peek: every number the answer carries for it, one a line. A phone's
// two-line row leaves out the vendor's model, the lane, the cancel time, the batches in flight and the samples;
// they are all here. The list holds the target already, so the peek asks the server nothing.
import type { ReactNode } from 'react';
import { count, percent } from '../../lib/format';
import { Chip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import { Button, EmptyState, Icon } from '../../ui/kit';
import { Peek } from '../../ui/Peek';
import { Progress } from '../../ui/Progress';
import { KeyValues } from '../../ui/ValueRows';
import { Lane } from '../batch-jobs/BatchJobs';
import { busyRate, cancelMs, failRate, inFlight, num, sourceOf, span, type Target, targetName, times } from './targets';

// PRIORS is what the numbers of a target are before it has samples; the list says the same under its table.
export const PRIORS = 'A target plans with its priors until it has 10 samples.';

// InFlight is a target's vendor batches in flight against its max_active, "2 of 10", over the kit's Progress;
// nothing for a lane that has no such limit.
export function InFlight({ t }: { t: Target }) {
  const f = inFlight(t);
  if (!f) return null;
  return (
    <span className="bt-fl">
      {f.text}
      <Progress className="bt-prog" value={num(t.in_flight) ?? 0} max={t.max_active} label="Batches in flight" />
    </span>
  );
}

// Source is where a target's numbers come from, a word in the secondary tone: it is no status, a target has none.
// SpanChip is a turnaround, a latency or a cancel time as the kit's measure chip, the clock and the time, in the
// list's cell and in the target's peek. The time may run to hours, so its words are span's, not the chip's own.
export function SpanChip({ ms }: { ms: number }) {
  return <Chip icon="clock">{span(ms)}</Chip>;
}

export function Source({ t }: { t: Target }) {
  return <span className="muted">{sourceOf(t) === 'measured' ? 'Measured' : 'Prior'}</span>;
}

// lines are the target's facts, each a name and its value; a number the answer or the lane does not have is
// left out, so no line reads as a dash.
function lines(t: Target): [string, ReactNode][] {
  const { p50, p95 } = times(t);
  // The batch lane is timed from submit to end; sync and flex by the call.
  const timed = t.target.lane === 'batch' ? 'Turnaround' : 'Latency';
  const samples = num(t.stats.samples);
  const cancel = cancelMs(t);
  const fail = failRate(t);
  const busy = busyRate(t);
  const all: [string, ReactNode | undefined][] = [
    ['Model', <EntityLink kind="model" name={t.model} variant="tag" />],
    ['Vendor', <EntityLink kind="vendor" name={t.target.vendor} />],
    ['Vendor model', <span className="mono">{t.target.vendor_model}</span>],
    ['Lane', <Lane lane={t.target.lane} />],
    // Counted from 0, as a call's attempts name their tier.
    ['Tier', count(t.tier)],
    ['Source', <Source t={t} />],
    ['Samples', samples === undefined ? undefined : count(samples)],
    [`${timed} p50`, p50 === undefined ? undefined : <SpanChip ms={p50} />],
    [`${timed} p95`, p95 === undefined ? undefined : <SpanChip ms={p95} />],
    ['Cancel', cancel === undefined ? undefined : <SpanChip ms={cancel} />],
    ['Row failures', fail === undefined ? undefined : percent(fail)],
    ['Vendor busy', busy === undefined ? undefined : percent(busy)],
    ['In flight', inFlight(t) ? <InFlight t={t} /> : undefined],
  ];
  return all.filter((l): l is [string, ReactNode] => l[1] !== undefined);
}

// target is the open one, or undefined when the address names none the server lists: the peek then says so and
// offers the way back (listHref, the list as it is filtered).
export function TargetPeek({ target, position, onPrev, onNext, onClose, listHref }: {
  target: Target | undefined;
  position?: string;
  onPrev?(): void;
  onNext?(): void;
  onClose(): void;
  listHref: string;
}) {
  if (!target) {
    return (
      <Peek title="Batch target" onClose={onClose}>
        <EmptyState icon="gauge" title="No batch target at this address" action={<Button variant="primary" href={listHref}>Back to Batch targets</Button>}>
          The address names a target this server does not list.
        </EmptyState>
      </Peek>
    );
  }
  return (
    <Peek title={<span className="mono">{targetName(target)}</span>} position={position} onPrev={onPrev} onNext={onNext} onClose={onClose} link>
      <KeyValues plain className="bt-facts" rows={lines(target)} />
      <p className="note"><Icon name="info" size={14} />{PRIORS}</p>
    </Peek>
  );
}
