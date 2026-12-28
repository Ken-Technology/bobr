// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Home: what needs a decision, what a new project still has to set up, the last 24 hours in four tiles, and
// four short tables (agents, operations, traces, budgets), each with a link to its whole list. The row's
// requests are sent first, then the tiles' and the tables'; the inbox items are the sidebar's read, and one more
// when something that fails now is not among them (NeedsYou.tsx). The page is the kit's 1064px column.
import { type ReactElement, useEffect, useRef } from 'react';
import { useStored } from '../../lib/stored';
import { can, useSession } from '../../session/session';
import { useRoute } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Checklist } from '../../ui/Checklist';
import { toast } from '../../ui/Toast';
import { QUICKSTART } from './links';
import { NeedsYou, useNeedsYou } from './NeedsYou';
import { useStartReads } from './Start';
import { stepsOf } from './steps';
import { nothingToList, Summary, type SummaryReads, useSummaryReads } from './Summary';
import { callsOf } from './summary';
import { Today } from './Today';

// The server lists a trace once it has written its summary, which a job does every 5 seconds: a read made right
// after the spans came in may not have the trace yet. So the traces are read once more this long after each read.
export const SUMMARY_MS = 6000;
// The least time between two reads of the page: coming back to a tab says so twice (the tab shows, the window
// takes the focus).
export const AGAIN_MS = 5000;

export function Home(): ReactElement {
  const s = useSession();
  const now = useRef(new Date()).current;
  // The row is hidden per project, in this browser: dismissed by the person, or every step done.
  const [hidden, setHidden] = useStored<boolean>(`bobr-home-start:${s.principal?.project ?? ''}`, false);
  const admin = can(s, 'admin');
  const start = useStartReads(!hidden, admin);
  const needs = useNeedsYou();
  const sum = useSummaryReads(admin, now);

  // Home reads again when the person comes back to it: the tab shows again, or the window takes the focus after
  // a call sent from a terminal. Every read keeps what it shows until its new answer comes. The inbox has its own
  // timer (inbox/count.ts).
  const again = useRef<{ all(): void; traces(): void }>({ all: () => undefined, traces: () => undefined });
  again.current = {
    all: () => {
      start.reload();
      sum.reload();
    },
    traces: sum.traces.reload,
  };
  // read is every read asked again now, and the traces once more a moment later.
  const read = useRef<() => void>(() => undefined);
  useEffect(() => {
    let last = Date.now();
    let late: number | undefined;
    const later = () => {
      window.clearTimeout(late);
      late = window.setTimeout(() => again.current.traces(), SUMMARY_MS);
    };
    read.current = () => {
      last = Date.now();
      again.current.all();
      later();
    };
    const back = () => {
      if (document.visibilityState !== 'visible' || Date.now() - last < AGAIN_MS) return;
      read.current();
    };
    later();
    document.addEventListener('visibilitychange', back);
    window.addEventListener('focus', back);
    return () => {
      window.clearTimeout(late);
      document.removeEventListener('visibilitychange', back);
      window.removeEventListener('focus', back);
    };
  }, []);

  // The sheet that sends a call stands over Home at an address of its own (screens/quickstart), and the shell keeps
  // Home as it is under it: nothing is read while the sheet is open. When the sheet closes, the address is Home's
  // again and Home reads again, however soon: the key made in the sheet and the call sent from it are new.
  const under = useRoute().path !== 'home';
  const was = useRef(under);
  useEffect(() => {
    if (was.current && !under) read.current();
    was.current = under;
  }, [under]);

  const steps = !hidden && start.settled ? stepsOf(start.reads, now) : [];
  const allDone = steps.length > 0 && !start.failed && steps.every((x) => x.done);
  useEffect(() => {
    if (allDone) setHidden(true);
  }, [allDone, setHidden]);
  // A project whose calls go through is past its first steps: the block folds to one row.
  const folded = steps.some((x) => x.key === 'call' && x.done);

  // The card "Send your first call" opens the sheet until the first call; after it the card leads to the calls,
  // and this link beside the day's numbers is Home's way to the sheet. It is also the way once the row is hidden.
  // It waits for what tells it whether a call was sent (the row, or the tiles when the row is hidden), so it is
  // drawn once, with its words. With the row hidden and nothing to list, the block of a new project holds the page's
  // filled "Send your first call": the link would open the same sheet, so it is left out, and with no call in the
  // tiles it waits for the lists to say which it is.
  const inRow = !hidden && (!start.settled || steps.some((x) => x.key === 'call' && !x.done));
  const sent = folded || callsOf(sum.tiles.data) > 0;
  const lists: SummaryReads = { admin, now, keys: start.keys, budgets: start.budgets, callers: sum.callers, operations: sum.operations, traces: sum.traces };
  const nothing = nothingToList(lists);
  const inBlock = hidden && (nothing ?? !sent);
  const send = inRow || inBlock || (!folded && sum.tiles.loading && !sum.tiles.data) ? undefined : { label: sent ? 'Send another call' : 'Send a call', href: QUICKSTART };

  // The ledger the row read holds no call: the day's tiles then say "No calls yet", not only that the day had none.
  const noCall = steps.length > 0 && start.reads.calls?.calls.length === 0;

  const dismiss = () => {
    setHidden(true);
    toast({ message: 'Hid Get started.', action: { label: 'Undo', run: () => setHidden(false) } });
  };

  return (
    <div className="hm">
      <SectionHeader tab="home" />
      <div className="scroll">
        <div className="content">
          {needs.items.length > 0 && <NeedsYou {...needs} canChange={can(s, 'change')} />}
          {steps.length > 0 && !allDone && <Checklist title="Get started" steps={steps} onDismiss={dismiss} folded={folded} />}
          <Today q={sum.tiles} send={send} never={noCall} />
          <Summary {...lists} started={!hidden && !allDone} />
        </div>
      </div>
    </div>
  );
}
