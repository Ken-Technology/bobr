// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One run at #/evals/runs/<id>, in the order a person reads it: the result, what was tested, results
// by check, the cases (with the case panel at ?case=<id>), then the numbers. Each section is its own
// file and draws its own heading, so a section with nothing to say leaves no empty heading. A change
// to a section changes that section's file, not this one.
import { useEffect, useRef } from 'react';
import { ApiError } from '../../api/client';
import { utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { href } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { Button, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import type { EvalRunDetail, GateDecision, RunDiff } from './evals';
import { kindWords } from './runs';
import { RunActions } from './RunActions';
import { RunCases } from './RunCases';
import { RunChecks } from './RunChecks';
import { RunNumbers } from './RunNumbers';
import { RunResult } from './RunResult';
import { RunState, RunWhy } from './RunState';
import { RunTested } from './RunTested';
import { runTotal } from './tested';
import { RUN_POLL, useLastData, useWhileRunning } from './useWhileRunning';

const EVALS = { label: 'Evals', href: '#/evals' };

// titleOf is a run's own name, the page's title: the suite it ran and when it started, "support-quality, Dec 27,
// 17:26 UTC", in UTC as the runs list's Started column is. A run of no suite is named by what it is and when:
// "Calibration run, Nov 24, 08:58 UTC", "Imported run, Dec 26, 20:26 UTC". "Run" while it is still being read.
// The run's id is the chip beside it. A phone's bar has no room for the time beside the id: the name there is the
// first half, and the time is the first fact of the line under the bar (whenOf).
function titleOf(run: EvalRunDetail | undefined, phone: boolean): string {
  if (!run) return 'Run';
  const what = run.suite || (run.kind === 'import' ? 'Imported run' : `${kindWords(run)} run`);
  return phone ? what : `${what}, ${whenOf(run)}`;
}

const whenOf = (run: EvalRunDetail) => `${utcStamp(run.created_at)} UTC`;

// kindFact is what kind of run a suite's run is, in the line under the bar, where the title names the suite: a
// rescore, a pairwise run. A plain eval run says nothing: that is what a suite's run is. A run of no suite has
// its kind in its title.
function kindFact(run: EvalRunDetail): string | undefined {
  const kind = kindWords(run);
  return run.suite && kind !== 'Eval' ? kind : undefined;
}

// RefreshFailed says a read again of the run failed while the page shows the run as it read it last.
function RefreshFailed({ error, running }: { error: unknown; running: boolean }) {
  const why = error instanceof ApiError ? error.message : 'the server did not answer';
  return (
    <p className="ev-stale" role="status">
      {`Could not refresh this run: ${why}. The page shows what it read last${running ? ', and tries again in a few seconds' : ''}.`}
    </p>
  );
}

export function RunPage({ id, openCase }: { id: string; openCase?: string }) {
  const runAnswer = useApi<EvalRunDetail>(`/admin/v1/eval/runs/${encodeURIComponent(id)}`);
  // The run, its diff and its gate as last read. A read again that fails, such as one tick of following a running
  // run, keeps them on the page and says so, and the next tick reads again; only a first read that fails, or a run
  // gone, replaces the page.
  const gone = runAnswer.error instanceof ApiError && runAnswer.error.status === 404;
  const last = useLastData(id, runAnswer.data);
  const run = gone ? undefined : last;
  // failed is the error of the last read while no read since has answered: it stays while the next read is in
  // flight (useApi clears the error as a read again starts), so the line that says so does not blink each tick.
  const failed = useRef<{ id: string; error: unknown } | undefined>(undefined);
  if (runAnswer.data !== undefined || failed.current?.id !== id) failed.current = undefined;
  if (runAnswer.error !== undefined) failed.current = { id, error: runAnswer.error };
  const diffPath = run ? `/admin/v1/eval/runs/${encodeURIComponent(id)}/diff` : null;
  const diff = useApi<RunDiff>(diffPath);
  const diffData = useLastData(diffPath, diff.data);
  // A run with more than one candidate has a gate, its first candidate the baseline when it names none; an
  // imported one never decides it. The case panel reads it to say when a judge the gate leaves out scored a case.
  const gated = !!run && run.candidates.length > 1 && run.kind !== 'import';
  const gatePath = gated ? `/admin/v1/eval/runs/${encodeURIComponent(id)}/gate` : null;
  const gate = useApi<GateDecision>(gatePath);
  const gateData = useLastData(gatePath, gate.data);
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

  // While the run is running or paused, The numbers has nothing to show until a summary or a diff comes: its
  // candidates would only say "No summary yet", which the result already says in words.
  const going = run?.status === 'running' || run?.status === 'paused';
  // A running or paused run's progress: its cases with a result of the cases it reads. One split's count comes from
  // its dataset; a run past that count shows none.
  const tested = run?.tested;
  const countsPath = going && tested?.dataset && (tested.split === 'dev' || tested.split === 'holdout')
    ? `/admin/v1/eval/datasets/${encodeURIComponent(tested.dataset)}` : null;
  const counts = useApi<{ dev: number; holdout: number }>(countsPath);
  const total = going && tested ? runTotal(tested, counts.data) : undefined;
  const progress = tested && total !== undefined && total > 0 && tested.cases <= total ? { done: tested.cases, total } : undefined;
  const diffError = diffData ? undefined : diff.error;
  const numbers = !going || Boolean(run?.summary?.candidates?.length) || Boolean(diffData?.diffs?.length || diffData?.pairwise?.length) || Boolean(diffError);

  let body;
  if (gone) {
    body = (
      <EmptyState gone icon="eval" title={`No run ${id}`} action={<Button href="#/evals">All evals</Button>}>
        No run of this project has this id.
      </EmptyState>
    );
  } else if (runAnswer.error && !run) {
    body = <ErrorState error={runAnswer.error} onRetry={runAnswer.reload} />;
  } else if (run) {
    body = (
      <div className="content ev-content">
        {failed.current && <RefreshFailed error={failed.current.error} running={running} />}
        <RunResult run={run} total={progress?.total} />
        <RunTested run={run} total={progress?.total} />
        <RunChecks run={run} />
        <RunCases run={run} diffs={diffData?.diffs ?? run.summary?.diffs ?? []} gate={gateData} openCase={openCase} />
        {numbers && (
          <>
            <h2 className="ev-h2">The numbers</h2>
            <RunNumbers run={run} gate={gateData} diff={{ data: diffData, error: diffError, reload: diff.reload }} />
          </>
        )}
      </div>
    );
  }

  // The title and the crumb line name the same thing, the run: the title is its own name (the suite and when it
  // started), the chip beside it holds its id (and copies it), and the crumb line ends with that id. The suite it
  // ran is the crumb before it, a link to the suite's runs; an import and a calibration have none.
  const kind = run && kindFact(run);
  const phone = usePhone();
  const crumbs = run?.suite ? [EVALS, { label: run.suite, href: `${href('evals')}?suite=${encodeURIComponent(run.suite)}` }] : [EVALS];

  return (
    <div className="ev-page">
      <PageHeader
        icon="eval"
        crumbs={crumbs}
        title={titleOf(run, phone)}
        label={id}
        idChip={id}
        status={run && <RunState run={run} progress={progress} words />}
        // The line under the bar: when it started on a phone, what kind of run it is when the title does not say,
        // and why the run stopped, whole: the bar has no room for a sentence.
        facts={run && (phone || kind || run.stop_reason) ? (
          <>
            {phone && <span className="ev-when">{whenOf(run)}</span>}
            {kind && <Chip className="ev-kind">{kind}</Chip>}
            {run.stop_reason && <RunWhy run={run} whole />}
          </>
        ) : undefined}
        actions={run && <RunActions run={run} onChanged={runAnswer.reload} />}
      />
      <div className="scroll">{body}</div>
    </div>
  );
}
