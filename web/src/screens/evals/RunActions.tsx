// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Stop, Rescore and Run again in a run's header, for the role change or above. Stop ends a running or paused
// run (POST /admin/v1/eval/runs/{id}/stop) after a confirm; the answers and scores it has are kept. Run again
// opens Start a run on a finished run's suite. None takes a note: a run is not a config change. Rescore, on a
// done or stopped run, previews a rescore of the run (POST .../rescore?dry_run=true), then starts what it
// previewed and opens the new run. A stop, a new run and a rescore each say so in a toast, once the server
// applied it and, for a new run, on the new run's page; a refusal stays in its dialog or sheet.
import { type ReactElement, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { navigate } from '../../shell/route';
import { can, useSession } from '../../session/session';
import { ConfirmDialog, Dialog, NumberField, Switch } from '../../ui/form';
import { Button, Field } from '../../ui/kit';
import { toast } from '../../ui/Toast';
import { type EvalRun, type EvalRunDetail, plural } from './evals';
import { runHref } from './RunState';
import { TestedCard } from './RunTested';
import { type EvalRunPreview, previewLines, StartRun } from './StartRun';

type RescoreBody = components['schemas']['RescoreRequest'];

const messageOf = (err: unknown) => (err instanceof ApiError ? err.message : 'Something went wrong. Try again.');
const runPath = (id: string) => `/admin/v1/eval/runs/${encodeURIComponent(id)}`;

// canStop and canRunAgain say which action a run's status and kind allow: a running or paused run stops; a
// finished run (done, stopped or failed) of a suite, of kind run or rescore, runs again.
export const canStop = (run: Pick<EvalRunDetail, 'status'>) => run.status === 'running' || run.status === 'paused';
export const canRunAgain = (run: Pick<EvalRunDetail, 'status' | 'kind' | 'suite'>) =>
  !!run.suite && (run.kind === 'run' || run.kind === 'rescore') && !canStop(run);

// canRescore says a finished run of a suite can be scored again: a done or stopped run of kind run or rescore. The
// server refuses one with no kept answer, and the dialog shows its message.
export const canRescore = (run: Pick<EvalRunDetail, 'status' | 'kind' | 'suite'>) =>
  !!run.suite && (run.status === 'done' || run.status === 'stopped') && (run.kind === 'run' || run.kind === 'rescore');

// rescoreLines is what a rescore's preview says above what will be scored: how many kept answers it scores again, that
// every judge is asked again when fresh, then the lines previewLines writes after its count line (the cap, a paused
// start, the server's notes). The server skips an item whose kept answer has expired, so the count is the most it
// scores.
export function rescoreLines(pv: EvalRunPreview, fresh: boolean): string[] {
  const [, ...rest] = previewLines(pv);
  const first = pv.items === 0
    ? "Nothing to score: the run's dataset has no case on its split."
    : `Scores up to ${plural(pv.items, 'kept answer')} of ${plural(pv.tested.cases, 'case')} again. No candidate is called.`;
  return [first, ...(fresh ? ['Every judge is asked again: no earlier verdict is reused.'] : []), ...rest];
}

// RunActions is the header's buttons. onChanged reads the run again after a stop.
export function RunActions({ run, onChanged }: { run: EvalRunDetail; onChanged(): void }): ReactElement | null {
  const session = useSession();
  const [open, setOpen] = useState<'stop' | 'again' | null>(null);
  if (!can(session, 'change')) return null;
  return (
    <>
      {canStop(run) && <Button size="sm" onClick={() => setOpen('stop')}>Stop</Button>}
      {canRescore(run) && <RescoreButton run={run} />}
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
            // The address first: a toast belongs to the screen the address names when it is said.
            navigate(runHref(next.id));
            toast(`Started the run ${next.id}.`);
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
      toast(`Stopped the run ${run.id}.`);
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

// RescoreButton is Rescore on a finished run's page: its dialog previews the rescore and starts what it previewed,
// then opens the new run. RunActions draws it for the role change.
export function RescoreButton({ run }: { run: EvalRunDetail }): ReactElement {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>Rescore</Button>
      {open && (
        <RescoreDialog run={run} onClose={() => setOpen(false)}
          onStarted={(next) => {
            navigate(runHref(next.id));
            toast(`Started the run ${next.id}, a rescore of ${run.id}.`);
          }} />
      )}
    </>
  );
}

// RescoreDialog is the cap and the fresh switch. Preview sends them with dry_run and draws what the rescore will
// score; Rescore sends the previewed body without it. Any change clears the preview, and a preview's answer that
// comes back after a change is dropped, so the rescore starts only as previewed. An empty cap sends none: the
// server takes the suite's or the project's, and the preview shows it.
function RescoreDialog({ run, onClose, onStarted }: { run: EvalRunDetail; onClose(): void; onStarted(run: EvalRun): void }): ReactElement {
  const [cap, setCap] = useState<number | null>(null);
  const [fresh, setFresh] = useState(false);
  // preview is the server's answer to a dry run with the body it was for: Rescore sends that body.
  const [preview, setPreview] = useState<{ body: RescoreBody; answer: EvalRunPreview } | null>(null);
  const [busy, setBusy] = useState<'preview' | 'start' | null>(null);
  const [error, setError] = useState<string>();
  // edits counts the form's changes: an answer to a preview sent before the last change is dropped.
  const edits = useRef(0);
  const shown = useRef<HTMLElement>(null);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  // A new preview is brought into view under the form.
  useEffect(() => {
    if (preview) shown.current?.scrollIntoView?.({ block: 'nearest' });
  }, [preview]);
  const change = (apply: () => void) => {
    edits.current += 1;
    apply();
    setPreview(null);
    setError(undefined);
  };
  const send = async (dryRun: boolean) => {
    if (busy || (!dryRun && !preview)) return;
    if (dryRun && cap !== null && !(cap > 0)) {
      setError('Enter a spend cap above $0.');
      return;
    }
    const body: RescoreBody = dryRun ? { ...(cap !== null && { cap_usd: cap }), ...(fresh && { fresh: true }) } : preview!.body;
    const at = edits.current;
    const current = () => live.current && (!dryRun || at === edits.current);
    setBusy(dryRun ? 'preview' : 'start');
    setError(undefined);
    try {
      if (dryRun) {
        const answer = await api.send<EvalRunPreview>('POST', `${runPath(run.id)}/rescore`, body, { dryRun: true });
        if (current()) setPreview({ body, answer });
      } else {
        const next = await api.send<EvalRun>('POST', `${runPath(run.id)}/rescore`, body);
        if (live.current) onStarted(next);
      }
    } catch (err) {
      if (current()) setError(messageOf(err));
    } finally {
      if (live.current) setBusy(null);
    }
  };
  const close = () => {
    if (!busy) onClose();
  };
  const ready = !!preview && preview.answer.items > 0;
  return (
    <Dialog title={`Rescore ${run.id}`} className="ev-run" onClose={close} aria-busy={busy ? true : undefined}
      actions={
        <>
          <Button held={!!busy} onClick={close}>Cancel</Button>
          <Button variant={preview ? 'outline' : 'primary'} held={!!busy} onClick={() => void send(true)}>
            {busy === 'preview' ? 'Previewing' : 'Preview'}
          </Button>
          <Button variant={preview ? 'primary' : 'outline'} disabled={!ready} held={busy === 'start'} onClick={() => void send(false)}>
            {busy === 'start' ? 'Starting' : 'Rescore'}
          </Button>
        </>
      }>
      <div className="srun-form">
        <p className="srun-lede">
          Scores this run's kept answers again with the suite's checks as they are now, in a new run. No answer is made again, so only the
          judges spend. Preview it first: nothing is spent until you start it.
        </p>
        <Field label="Spend cap" hint="The rescore stops when it has spent this. Left empty, it takes the suite's cap, as a run does.">
          <NumberField above={0} unit="USD" value={cap} onChange={(v) => change(() => setCap(v))} />
        </Field>
        <Switch label="Ask every judge again" hint="Reuses no earlier verdict, so every judge is called again." checked={fresh}
          onChange={(v) => change(() => setFresh(v))} />
        {error && <div className="dlg-err" role="alert">{error}</div>}
        {preview && (
          <section ref={shown} className="srun-pv" aria-label="Preview">
            <h3 className="srun-h">What will be scored</h3>
            <div className="srun-pvl">{rescoreLines(preview.answer, preview.body.fresh === true).map((l) => <p key={l}>{l}</p>)}</div>
            <TestedCard tested={preview.answer.tested} />
          </section>
        )}
      </div>
    </Dialog>
  );
}
