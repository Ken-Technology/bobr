// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Home: what needs a decision, what a new project still has to set up, the last 24 hours in four tiles, and
// four short tables (agents, operations, traces, budgets), each with a link to its whole list. The row's
// requests are sent first, then the tiles' and the tables'; the inbox items are the sidebar's read. The page is
// the kit's 1064px column.
import { type ReactElement, useEffect, useRef } from 'react';
import { useStored } from '../../lib/stored';
import { can, useSession } from '../../session/session';
import { SectionHeader } from '../../shell/SectionHeader';
import { Checklist } from '../../ui/Checklist';
import { toast } from '../../ui/Toast';
import { useInboxFirst } from '../inbox/count';
import { NeedsYou } from './NeedsYou';
import { useStartReads } from './Start';
import { stepsOf } from './steps';
import { Summary, useSummaryReads } from './Summary';
import { Today } from './Today';

export function Home(): ReactElement {
  const s = useSession();
  const now = useRef(new Date()).current;
  // The row is hidden per project, in this browser: dismissed by the person, or every step done.
  const [hidden, setHidden] = useStored<boolean>(`bobr-home-start:${s.principal?.project ?? ''}`, false);
  const admin = can(s, 'admin');
  const start = useStartReads(!hidden, admin);
  const inbox = useInboxFirst();
  const sum = useSummaryReads(admin, now);

  const steps = !hidden && start.settled ? stepsOf(start.reads, now) : [];
  const allDone = steps.length > 0 && !start.failed && steps.every((x) => x.done);
  useEffect(() => {
    if (allDone) setHidden(true);
  }, [allDone, setHidden]);
  // A project that has calls is past its first steps: the block folds to one row.
  const folded = steps.some((x) => x.key === 'call' && x.done);

  const dismiss = () => {
    setHidden(true);
    toast({ message: 'Hid Get started.', action: { label: 'Undo', run: () => setHidden(false) } });
  };
  const items = inbox.data?.items ?? [];

  return (
    <div className="hm">
      <SectionHeader tab="home" />
      <div className="scroll">
        <div className="content">
          {inbox.data && items.length > 0 && (
            <NeedsYou items={items} open={inbox.data.counts.open} canChange={can(s, 'change')} reload={inbox.reload} />
          )}
          {steps.length > 0 && !allDone && <Checklist title="Get started" steps={steps} onDismiss={dismiss} folded={folded} />}
          <Today q={sum.tiles} />
          <Summary admin={admin} now={now} keys={start.keys} budgets={start.budgets} callers={sum.callers} operations={sum.operations} traces={sum.traces}
            started={!hidden && !allDone} />
        </div>
      </div>
    </div>
  );
}
