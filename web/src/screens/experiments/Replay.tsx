// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ReplayPanel replays one phase of an experiment on an eval suite (POST /admin/v1/experiments/{name}/replay), on a
// sheet: bobr takes up to the sample of the phase's captured calls, split evenly across its arms, into a new dataset,
// and starts an eval run of the suite on it with the control as the baseline, each arm run as the registry holds it
// now. Review asks with dry_run first and says what would happen; Start replay starts the run, closes the sheet and
// says so in a toast that stays, with the way to the run. Inside the sheet an operation is plain text: a tag's
// hover card would take the sheet's Escape.
import { useId, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { andList } from '../../lib/describeChange';
import { count, money } from '../../lib/format';
import { useObjects } from '../../lib/objects';
import { href, navigate } from '../../shell/route';
import { NumberField, Section } from '../../ui/form';
import { Button, ErrorState, Field } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { useBehalf } from '../../ui/ObjectEditor';
import { Sheet } from '../../ui/Sheet';
import { toast } from '../../ui/Toast';
import { runHref } from '../evals/RunState';
import { headerProblem } from '../registry/registry';

type ReplayResponse = components['schemas']['ReplayResponse'];
const arm = (candidate: string) => candidate.replace(/^variant:/, '');
// MAX_SAMPLE is the most calls the server replays at once.
const MAX_SAMPLE = 1000;

// shares says each arm's share of the calls, control first: the server's cases come sorted by name, its candidates in
// the arms' order.
function shares(plan: ReplayResponse): string {
  const order = plan.candidates.map(arm).filter((a) => Object.hasOwn(plan.cases, a));
  const rest = Object.keys(plan.cases).filter((a) => !order.includes(a));
  return andList([...order, ...rest].map((a) => `${count(plan.cases[a])} for ${a}`));
}

export function ReplayPanel({ name, phase, operation, onClose, onStarted }: {
  name: string;
  phase: number;
  operation: string;
  onClose(): void;
  onStarted(): void;
}) {
  const suites = useObjects('suite');
  const fits = (suites.data ?? []).filter((s) => (s.spec as { operation?: string }).operation === operation).map((s) => s.name).sort();
  const [suite, setSuite] = useState('');
  const [sample, setSample] = useState<number | null>(50);
  const [reason, setReason] = useState('');
  const behalf = useBehalf();
  const [plan, setPlan] = useState<ReplayResponse>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const picked = suite || fits[0] || '';
  const title = `Replay phase ${phase} of ${name}`;
  const formId = useId();

  // send asks with dry_run while there is no plan yet, and starts the replay once there is one. A dry run sends no note.
  async function send(dry: boolean) {
    if (!sample || sample < 1 || sample > MAX_SAMPLE || !Number.isInteger(sample)) {
      return setError(`Calls to replay is a whole number from 1 to ${count(MAX_SAMPLE)}.`);
    }
    const why = reason.trim() ? headerProblem(reason) : undefined;
    if (why) return setError(why);
    if (!dry && !behalf.check()) return;
    setBusy(true);
    setError(undefined);
    try {
      const path = `/admin/v1/experiments/${encodeURIComponent(name)}/replay`;
      const res = await api.send<ReplayResponse>('POST', path, { suite: picked, phase, sample },
        dry ? { dryRun: true, onBehalfOf: behalf.value ?? behalf.dry } : { reason: reason.trim() || undefined, onBehalfOf: behalf.value });
      if (dry) {
        setPlan(res);
      } else {
        onStarted();
        onClose();
        // It stays until dismissed: the run takes a while, and this is the way to it.
        toast({
          message: `Started the replay run ${res.run_id} on the dataset ${res.dataset}. Its result shows on the Replay card when the run is done.`,
          action: { label: 'Open run', run: () => navigate(runHref(res.run_id)) },
        });
      }
    } catch (e) {
      if (!behalf.failed(e)) setError(e instanceof ApiError ? e.message : 'Something went wrong.');
    } finally {
      setBusy(false);
    }
  }

  // The two states that only say something have one way out, and no filled button.
  if (suites.error && !suites.data) {
    return (
      <Sheet title={title} onClose={onClose} cancelLabel="Close" initialFocus="title">
        <div className="exp-said"><ErrorState error={suites.error} onRetry={suites.reload} /></div>
      </Sheet>
    );
  }
  if (suites.data && !fits.length) {
    return (
      <Sheet title={title} onClose={onClose} cancelLabel="Close" initialFocus="title">
        <div className="exp-said">
          <p className="exp-line">
            No suite tests <span className="mono">{operation}</span> yet. A suite says what good means for an operation; add one
            under <a className="link" href={href('suites')}>Suites</a>, then replay.
          </p>
        </div>
      </Sheet>
    );
  }
  return (
    <Sheet title={title} onClose={onClose}
      primary={<Button type="submit" form={formId} variant="primary" disabled={busy || !picked}>{plan ? 'Start replay' : 'Review'}</Button>}>
      <form id={formId} className="exp-form" onSubmit={(e) => {
        e.preventDefault();
        void send(!plan);
      }}>
        <Section title="What to replay" hint={<>A suite that tests <span className="mono">{operation}</span>, run on calls captured in this phase.</>}>
          <Field label="Suite" hint={`The suites that test ${operation}.`}>
            <select className="input mono" value={picked} onChange={(e) => {
              setSuite(e.target.value);
              setPlan(undefined);
            }}>
              {fits.map((s) => <option key={s} value={s}>{s}</option>)}
            </select>
          </Field>
          <Field label="Calls to replay" hint="Taken from the calls captured in this phase, split evenly across the arms.">
            <NumberField value={sample} integer min={1} max={MAX_SAMPLE} onChange={(v) => {
              setSample(v);
              setPlan(undefined);
            }} />
          </Field>
          <NoteField value={reason} onChange={setReason} />
          {behalf.field}
          {plan && (
            <div role="status">
              <p className="exp-line">{`Takes calls captured in phase ${plan.phase}: up to ${shares(plan)}.`}</p>
              <p className="exp-line">{`Runs ${picked} on them, with ${arm(plan.baseline)} as the baseline. The run may spend up to ${money(plan.cap_usd)}.`}</p>
              {(plan.changed ?? []).map((a) => (
                <p key={a} className="exp-line exp-warn-t">{`${a}'s settings changed since this phase: the replay runs its current settings.`}</p>
              ))}
            </div>
          )}
          {error && <p className="exp-err" role="alert">{error}</p>}
        </Section>
      </form>
    </Sheet>
  );
}
