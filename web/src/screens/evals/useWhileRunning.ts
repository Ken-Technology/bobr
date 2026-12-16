// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useRef } from 'react';
import type { EvalRun } from './evals';

// RUN_POLL is how often a run's page reads a running run again, as Calibrate follows its run.
export const RUN_POLL = 3000;

// useWhileRunning calls refresh each time the page reads run again while it runs, and once more on the read that
// finds it ended, so a section that reads its own data follows the run without remounting. The first read calls
// nothing: the section has just read its data. A run not read yet (undefined) calls nothing either.
export function useWhileRunning(run: Pick<EvalRun, 'status'> | undefined, refresh: () => void): void {
  const last = useRef<string | undefined>(undefined);
  const call = useRef(refresh);
  call.current = refresh;
  useEffect(() => {
    if (!run) return;
    if (last.current !== undefined && (run.status === 'running' || last.current === 'running')) call.current();
    last.current = run.status;
    // run is a new object on each read of the page, the signal to read again.
  }, [run]);
}

// useLastData is data, or while a read again fails (data undefined) what the same key read last, so a section
// that follows a running run keeps its numbers through one failed read. A new key starts over.
export function useLastData<T>(key: string | null, data: T | undefined): T | undefined {
  const kept = useRef<{ key: string | null; data: T } | undefined>(undefined);
  if (data !== undefined) kept.current = { key, data };
  else if (kept.current?.key !== key) kept.current = undefined;
  return data ?? kept.current?.data;
}
