// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Stop and Run again in a run's header, for the role change or above. Stop ends a running or paused run
// (POST /admin/v1/eval/runs/{id}/stop) after a confirm; the answers and scores it has are kept. Run again
// opens Start a run on a finished run's suite. Neither takes a note: a run is not a config change. Rescore
// stays in the CLI.
import { type ReactElement, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { navigate } from '../../shell/route';
import { can, useSession } from '../../session/session';
import { ConfirmDialog } from '../../ui/form';
import { Button } from '../../ui/kit';
import type { EvalRunDetail } from './evals';
import { runHref } from './RunState';
import { StartRun } from './StartRun';

const messageOf = (err: unknown) => (err instanceof ApiError ? err.message : 'Something went wrong. Try again.');
const runPath = (id: string) => `/admin/v1/eval/runs/${encodeURIComponent(id)}`;

// canStop and canRunAgain say which action a run's status and kind allow: a running or paused run stops; a
// finished run (done, stopped or failed) of a suite, of kind run or rescore, runs again.
export const canStop = (run: Pick<EvalRunDetail, 'status'>) => run.status === 'running' || run.status === 'paused';
export const canRunAgain = (run: Pick<EvalRunDetail, 'status' | 'kind' | 'suite'>) =>
  !!run.suite && (run.kind === 'run' || run.kind === 'rescore') && !canStop(run);

// RunActions is the header's buttons. onChanged reads the run again after a stop.
export function RunActions({ run, onChanged }: { run: EvalRunDetail; onChanged(): void }): ReactElement | null {
  const session = useSession();
  const [open, setOpen] = useState<'stop' | 'again' | null>(null);
  if (!can(session, 'change')) return null;
  return (
    <>
      {canStop(run) && <Button size="sm" onClick={() => setOpen('stop')}>Stop</Button>}
      {canRunAgain(run) && <Button size="sm" onClick={() => setOpen('again')}>Run again</Button>}
      {open === 'stop' && (
        <StopDialog run={run} onClose={() => setOpen(null)}
          onStopped={() => {
            setOpen(null);
            onChanged();
          }} />
      )}
      {open === 'again' && (
        <StartRun suite={run.suite} onClose={() => setOpen(null)}
          onStarted={(next) => {
            setOpen(null);
            navigate(runHref(next.id));
          }} />
      )}
    </>
  );
}

function StopDialog({ run, onClose, onStopped }: { run: EvalRunDetail; onClose(): void; onStopped(): void }): ReactElement {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const stop = async () => {
    setBusy(true);
    setError(undefined);
    try {
      await api.send<unknown>('POST', `${runPath(run.id)}/stop`);
      onStopped();
    } catch (err) {
      setError(messageOf(err));
      setBusy(false);
    }
  };
  return (
    <ConfirmDialog title={`Stop run ${run.id}?`} confirmLabel="Stop run" danger busy={busy} error={error} onConfirm={() => void stop()}
      onClose={() => !busy && onClose()}>
      <p>The run ends now. The answers and scores it has are kept, and its summary covers them.</p>
    </ConfirmDialog>
  );
}
