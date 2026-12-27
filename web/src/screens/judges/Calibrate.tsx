// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// CalibrateButton measures a judge against people's labels from its page
// (POST /admin/v1/eval/judges/{name}/calibrate), after a confirm that says about how many judge calls it
// takes. The server waits a while: a calibration that finishes in time answers with the judge's calibration,
// and onDone reads the page again; a longer one answers with its run. CalibrationRun says that run and reads
// it every 3 seconds until it ends, then onDone reads the page again. The button shows only to a session that
// may change judges, on a judge the server calibrates (not a runner or pairwise judge) with labelled answers.
// A toast says a longer calibration started, with its run one press away, and that a calibration ended; a run
// that ended without one is said in the card.
import { type ReactElement, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { ConfirmDialog } from '../../ui/form';
import { Button } from '../../ui/kit';
import { dismissToast, toast } from '../../ui/Toast';
import type { CalibrationAnswer, JudgeOverview } from './judges';
import '../../styles/entity.css';
import './calibrate.css';

type EvalRun = components['schemas']['EvalRun'];

// POLL is how often a calibration run still going is read again.
const POLL = 3000;
const runPath = (id: string) => `/admin/v1/eval/runs/${encodeURIComponent(id)}`;
// A finished calibration answers the judge's calibration (it has judge and calibration); one still going, its run.
const isAnswer = (a: CalibrationAnswer | EvalRun): a is CalibrationAnswer => 'judge' in a && 'calibration' in a;

const ENDED: Record<string, string> = { failed: 'failed', stopped: 'was stopped', paused: 'is paused' };

// calibrateWords is the confirm's sentence: the labelled answers the judge runs on, and about how many judge
// calls that takes. A panel calls each of its models on every answer.
export function calibrateWords(labels: number, models: number): string {
  const calls = labels * Math.max(models, 1);
  return `This runs the judge on ${count(labels)} labelled ${labels === 1 ? 'answer' : 'answers'}: about ${count(calls)} judge ${calls === 1 ? 'call' : 'calls'}.`;
}

// CalibrationRun is the line about a calibration run: still going, or ended without a calibration. While
// the run goes, it reads it every POLL (a read that fails is tried on the next tick) and calls onEnded once.
function CalibrationRun({ run, onEnded }: { run: EvalRun; onEnded(r: EvalRun): void }): ReactElement {
  const ended = useRef(onEnded);
  ended.current = onEnded;
  const running = run.status === 'running' ? run.id : null;
  useEffect(() => {
    if (running === null) return;
    let live = true;
    let reading = false;
    const tick = setInterval(() => {
      if (reading) return;
      reading = true;
      api.get<EvalRun>(runPath(running)).then(
        (r) => {
          if (!live || r.status === 'running') return;
          live = false;
          clearInterval(tick);
          ended.current(r);
        },
        () => {},
      ).finally(() => {
        reading = false;
      });
    }, POLL);
    return () => {
      live = false;
      clearInterval(tick);
    };
    // running is the run's id while it goes: a new run starts a new poll.
  }, [running]);

  const link = <a className="ent mono" href={href('evals', 'runs', run.id)}>{run.id}</a>;
  if (running !== null) {
    return <p className="jg-run" role="status">Calibrating in run {link}. This page updates when it ends.</p>;
  }
  const why = run.stop_reason ? `: ${run.stop_reason}` : '';
  return <p className="jg-run" role="status">The calibration run {link} {ENDED[run.status] ?? run.status}{why}.</p>;
}

// afterRun is what a run that ended leaves to say: nothing once it is done, else the run.
const afterRun = (r: EvalRun): EvalRun | null => (r.status === 'done' ? null : r);

type Props = { overview: JudgeOverview; primary?: boolean; onDone(): void; size?: 'md' | 'sm'; runInto?: HTMLElement | null; alsoInto?: HTMLElement | null };

// CalibrateButton draws Calibrate where it can work: for a session that may change judges, on a judge the
// server calibrates, with labelled answers to calibrate on. primary makes it the page's primary action. size is
// the button's (a page header's buttons are small). The line about its calibration run is drawn after the
// button; with runInto it is drawn in that element instead, where the page has the room for a sentence (the
// judge page's lead card, while the button is in the header), and nowhere while that element is not there yet.
// alsoInto is an element that gets a second, outline button of the same calibration (the empty state in the place of
// the numbers): both open the one dialog and both are off while a run is on.
export function CalibrateButton({ overview, primary, onDone, size, runInto, alsoInto }: Props): ReactElement | null {
  const mayChange = can(useSession(), 'change');
  if (!mayChange || !calibratable(overview)) return null;
  return <Calibrate overview={overview} primary={primary} onDone={onDone} size={size} runInto={runInto} alsoInto={alsoInto} />;
}

// calibratable says a calibration of this judge can start: the server calibrates its kind and people have labelled.
export const calibratable = ({ what, trust }: JudgeOverview): boolean => !what.runner && what.kind !== 'pairwise' && trust.labels_now !== 0;

function Calibrate({ overview, primary, onDone, size, runInto, alsoInto }: Props): ReactElement {
  const { judge: name, version, trust, what } = overview;
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // run is the calibration run the button says: still going, or ended without a calibration.
  const [run, setRun] = useState<EvalRun | null>(null);
  // started is the toast that says a longer calibration started. It goes when its run ends, and with the page.
  const started = useRef<string | undefined>(undefined);
  const endStarted = () => {
    if (started.current) dismissToast(started.current);
    started.current = undefined;
  };
  useEffect(() => endStarted, []);

  const calibrate = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const a = await api.send<CalibrationAnswer | EvalRun>('POST', `/admin/v1/eval/judges/${encodeURIComponent(name)}/calibrate`);
      setAsking(false);
      if (isAnswer(a) || a.status !== 'running') {
        setRun(isAnswer(a) ? null : afterRun(a));
        // A run that ended without a calibration is said in the card, where its reason is.
        if (isAnswer(a) || a.status === 'done') toast(`Calibrated the judge ${name}.`);
        onDone();
      } else {
        setRun(a);
        started.current = toast({
          message: `Started calibrating the judge ${name}.`,
          action: { label: 'Open the run', run: () => navigate(href('evals', 'runs', a.id)) },
        });
      }
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'Something went wrong.');
      // The dialog may have been closed while the server worked: it opens again to say why.
      setAsking(true);
    } finally {
      setBusy(false);
    }
  };

  // A calibration closed while the server works on it, or still running, is not started twice. The
  // button stays focusable (aria-disabled), so the focus the dialog gives back stays on it, and a
  // keyboard reaches its reason.
  const off = run?.status === 'running' ? 'A calibration is running.' : busy ? 'A calibration is starting.' : undefined;
  const line = run && <CalibrationRun run={run} onEnded={(r) => {
    endStarted();
    if (r.status === 'done') toast(`Calibrated the judge ${name}.`);
    setRun(afterRun(r));
    onDone();
  }} />;
  const button = (look: { variant: 'primary' | 'outline'; size?: 'md' | 'sm' }) => (
    <Button {...look} aria-disabled={off !== undefined || undefined} title={off} onClick={() => {
      if (off !== undefined) return;
      setError(undefined);
      setAsking(true);
    }}>
      Calibrate
    </Button>
  );
  return (
    <>
      {button({ variant: primary ? 'primary' : 'outline', size })}
      {alsoInto && createPortal(button({ variant: 'outline' }), alsoInto)}
      {runInto === undefined ? line : runInto && line ? createPortal(line, runInto) : null}
      {asking && (
        <ConfirmDialog title={`Calibrate ${name} v${version}?`} confirmLabel={busy ? 'Calibrating...' : 'Calibrate'} busy={busy} error={error}
          onConfirm={() => void calibrate()} onClose={() => setAsking(false)}>
          {calibrateWords(trust.labels_now, what.panel?.length ?? 1)}
        </ConfirmDialog>
      )}
    </>
  );
}
