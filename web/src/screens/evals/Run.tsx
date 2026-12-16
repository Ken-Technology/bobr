// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One run at #/evals/runs/<id>, in the order a person reads it: the result, what was tested, results
// by check, the cases (with the case panel at ?case=<id>), then the numbers. Each section is its own
// file and draws its own heading, so a section with nothing to say leaves no empty heading. A change
// to a section changes that section's file, not this one.
import { useEffect, useRef } from 'react';
import { ApiError } from '../../api/client';
import { useApi } from '../../lib/useApi';
import { EmptyState, ErrorState, Icon, PageHeader } from '../../ui/kit';
import type { EvalRunDetail, GateDecision, RunDiff } from './evals';
import { RunActions } from './RunActions';
import { RunCases } from './RunCases';
import { RunChecks } from './RunChecks';
import { RunNumbers } from './RunNumbers';
import { RunResult } from './RunResult';
import { RunState } from './RunState';
import { RunTested } from './RunTested';
import { RUN_POLL, useWhileRunning } from './useWhileRunning';

const CRUMBS = [{ label: 'Evals', href: '#/evals' }];

function Title({ run, id }: { run?: EvalRunDetail; id: string }) {
  return (
    <>
      {run?.suite && (
        <>
          <span className="ev-hs mono">{run.suite}</span>
          <Icon name="chevr" size={12} className="ev-hsep" />
        </>
      )}
      <span className="mono">{id}</span>
    </>
  );
}

export function RunPage({ id, openCase }: { id: string; openCase?: string }) {
  const runAnswer = useApi<EvalRunDetail>(`/admin/v1/eval/runs/${encodeURIComponent(id)}`);
  const diff = useApi<RunDiff>(runAnswer.data ? `/admin/v1/eval/runs/${encodeURIComponent(id)}/diff` : null);
  const run = runAnswer.data;
  // A run with more than one candidate has a gate, its first candidate the baseline when it names none; an
  // imported one never decides it. The case panel reads it to say when a judge the gate leaves out scored a case.
  const gated = !!run && run.candidates.length > 1 && run.kind !== 'import';
  const gate = useApi<GateDecision>(gated ? `/admin/v1/eval/runs/${encodeURIComponent(id)}/gate` : null);
  // A running run is read again every RUN_POLL, a tick skipped while a read is in flight; its diff, its gate and
  // the sections that read their own data follow each read, and once more the read that finds it ended
  // (useWhileRunning). A paused run is not followed: nothing changes while it waits.
  const running = run?.status === 'running';
  const busy = useRef(false);
  busy.current = runAnswer.loading;
  const reloadRun = runAnswer.reload;
  useEffect(() => {
    if (!running) return;
    const tick = setInterval(() => {
      if (!busy.current) reloadRun();
    }, RUN_POLL);
    return () => clearInterval(tick);
  }, [running, reloadRun]);
  useWhileRunning(run, () => {
    diff.reload();
    gate.reload();
  });

  let body;
  if (runAnswer.error instanceof ApiError && runAnswer.error.status === 404) {
    body = <EmptyState title={`No run ${id}`} action={<a className="link" href="#/evals">All evals</a>} />;
  } else if (runAnswer.error) {
    body = <ErrorState error={runAnswer.error} onRetry={runAnswer.reload} />;
  } else if (run) {
    body = (
      <div className="content ev-content">
        <RunResult run={run} />
        <RunTested run={run} />
        <RunChecks run={run} />
        <RunCases run={run} diffs={diff.data?.diffs ?? run.summary?.diffs ?? []} gate={gate.data} openCase={openCase} />
        <h2 className="ev-h2">The numbers</h2>
        <RunNumbers run={run} gate={gate.data} diff={diff} />
      </div>
    );
  }

  return (
    <div className="ev-page">
      <PageHeader
        icon="eval"
        crumbs={CRUMBS}
        title={<Title run={run} id={id} />}
        actions={run && <><RunState run={run} /><RunActions run={run} onChanged={runAnswer.reload} /></>}
      />
      <div className="scroll">{body}</div>
    </div>
  );
}
