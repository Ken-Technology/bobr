// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// How far the running runs of a list are: each one's cases with a result, of the cases it reads. The list's own
// answer does not hold it (a run in a list has no count of its cases), so each running run is read once, as its
// page reads it, and a run on one split reads its dataset's counts too, once for a dataset. A run whose total is
// not known, or whose read fails, has no entry: its row then says nothing rather than a guess.
import { useEffect, useState } from 'react';
import { api } from '../../api/client';
import type { EvalRunDetail } from './evals';
import type { RunListItem } from './runs';
import { runTotal } from './tested';

export interface RunProgress { done: number; total: number }

// MOST is how many running runs a list reads the progress of: the newest ones, which are the first of the list.
const MOST = 10;
const NONE: ReadonlyMap<string, RunProgress> = new Map();

type Counts = { dev: number; holdout: number };

// progressOf reads one run and answers its progress, undefined where the total is not known or the run is past it.
async function progressOf(id: string, counts: Map<string, Promise<Counts | undefined>>): Promise<RunProgress | undefined> {
  const run = await api.get<EvalRunDetail>(`/admin/v1/eval/runs/${encodeURIComponent(id)}`);
  const t = run.tested;
  if (!t) return undefined;
  let split: Counts | undefined;
  if (t.dataset && (t.split === 'dev' || t.split === 'holdout')) {
    let read = counts.get(t.dataset);
    if (!read) counts.set(t.dataset, (read = api.get<Counts>(`/admin/v1/eval/datasets/${encodeURIComponent(t.dataset)}`).catch(() => undefined)));
    split = await read;
  }
  const total = runTotal(t, split);
  return total !== undefined && total > 0 && t.cases <= total ? { done: t.cases, total } : undefined;
}

// useRunProgress is the progress of the running runs among runs, by run id. It reads again when the running runs
// are other ones; until an answer comes, and for every other run, there is no entry.
export function useRunProgress(runs: readonly RunListItem[]): ReadonlyMap<string, RunProgress> {
  const key = runs.filter((r) => r.status === 'running').slice(0, MOST).map((r) => r.id).join('\n');
  const [state, setState] = useState<{ key: string; found: ReadonlyMap<string, RunProgress> }>();
  useEffect(() => {
    if (!key) return;
    let live = true;
    const counts = new Map<string, Promise<Counts | undefined>>();
    const ids = key.split('\n');
    void Promise.all(ids.map((id) => progressOf(id, counts).catch(() => undefined))).then((all) => {
      if (!live) return;
      setState({ key, found: new Map(ids.flatMap((id, i) => (all[i] ? [[id, all[i]] as const] : []))) });
    });
    return () => {
      live = false;
    };
  }, [key]);
  return key && state?.key === key ? state.found : NONE;
}
