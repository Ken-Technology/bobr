// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Start, on a draft's page: in two steps on a sheet, as ObjectEditor does it. First the share of traffic each variant gets, with
// what the plan says at those shares; then the review of what starts, from the server's dry run of the start, an
// optional note and Start. POST /admin/v1/experiments/{name}/start writes the operation's weights and the
// experiment's state in one audited change. This form sends every variant's weight, 0 included, as whole percents
// that add up to 100, so the weights read as shares on every page. The route takes no expected_version: the server
// holds its A/B lock and refuses anything but a draft. A start the server applied says so in a toast, also when it
// answers warnings, which stay in the sheet until Done. Inside the sheet an operation is plain text: a tag's hover
// card would take the sheet's Escape.
import { Fragment, type ReactElement, type ReactNode, useEffect, useRef, useState } from 'react';
import { type ApiCheck, api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { OperationSpec } from '../../api/types';
import { count, dateShort, timeOfDay } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { useObjects } from '../../lib/objects';
import { Section } from '../../ui/form';
import { Button, ErrorState, Icon } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { useBehalf } from '../../ui/ObjectEditor';
import { Sheet } from '../../ui/Sheet';
import { toast } from '../../ui/Toast';
import { changeLines, headerProblem } from '../registry/registry';
import { EditExperiment } from './ExperimentForm';
import { isCallMeasure, type Measure, useMeasures } from './measures';
import { DEFAULT_MDE, planNote, usePlan } from './plan';
import { evenShares, ordered, TrafficShares } from './TrafficShares';
import { lower, stopWords } from './words';

type S = components['schemas'];
type Detail = S['ExperimentDetail'];
type Spec = S['ExperimentSpec'];
type Unit = S['UnitKind'];
type Shares = Record<string, number>;

const ONE: Record<Unit, string> = { unit: 'unit', tenant: 'tenant', entity: 'entity', call: 'call' };
const MANY: Record<Unit, string> = { unit: 'units', tenant: 'tenants', entity: 'entities', call: 'calls' };

const when = (iso: string) => `${dateShort(iso)}, ${timeOfDay(iso).slice(0, 5)}`;

// variantNames is an operation's variants by name; an operation with none has one, default.
export function variantNames(op: OperationSpec | undefined): string[] {
  return op?.variants?.length ? op.variants.map((v) => v.name) : ['default'];
}

// useVariants is the variants of the operation called name, from the shared list of operations; undefined while the
// list loads, or when no operation has the name.
export function useVariants(name: string): { variants?: string[]; missing: boolean; loading: boolean; error?: unknown; reload(): void } {
  const ops = useObjects('operation');
  const o = ops.data?.find((x) => x.name === name);
  return {
    variants: o ? variantNames(o.spec as unknown as OperationSpec) : undefined,
    missing: !!ops.data && !o, loading: !ops.data && !ops.error, error: ops.error, reload: ops.reload,
  };
}


// sharesProblem is what is wrong with the shares, checked before any request, or undefined.
function sharesProblem(s: Shares, variants: string[], control: string, operation: string): string | undefined {
  if (!variants.includes(control)) return `${operation} has no variant ${control}, the control. Edit the experiment, or add the variant on the operation's page.`;
  const values = variants.map((v) => lookup(s, v) ?? 0);
  if (values.some((n) => !Number.isInteger(n) || n < 0 || n > 100)) return 'Each share is a whole percent from 0 to 100.';
  if (values.reduce((a, b) => a + b, 0) !== 100) return 'Make the shares add up to 100%.';
  if (!((lookup(s, control) ?? 0) > 0)) return 'The control needs traffic: every other variant is measured against it.';
  if (!variants.some((v) => v !== control && (lookup(s, v) ?? 0) > 0)) return `Give at least one variant other than ${control} some traffic.`;
  return undefined;
}

// nodeList joins nodes into a list in words: "a", "a and b", "a, b and c".
function nodeList(xs: ReactNode[], word = 'and'): ReactNode {
  return xs.map((x, i) => <Fragment key={i}>{i === 0 ? '' : i === xs.length - 1 ? ` ${word} ` : ', '}{x}</Fragment>);
}
// code is a variant's name in a sentence: a name, in the text face, a little heavier than the words around it.
const code = (name: string) => <span className="nm">{name}</span>;

// splitWords is the split in words, each variant by its name: "From now, of demo.hello's units, 50% get default and 50% get b,
// and none get c."
function splitWords(s: Shares, variants: string[], operation: string, unit: Unit): ReactNode {
  const on = variants.filter((v) => (lookup(s, v) ?? 0) > 0).map((v) => <>{`${lookup(s, v)}% get `}{code(v)}</>);
  const off = variants.filter((v) => !((lookup(s, v) ?? 0) > 0)).map(code);
  return <>From now, of {operation}'s {MANY[unit]}, {nodeList(on)}{off.length ? <>, and none get {nodeList(off, 'or')}</> : ''}.</>;
}

// decidesWords is "It decides on cost per call: lower is better.", with the catalog's label.
function decidesWords(spec: Spec, find: (name: string) => Measure | undefined): string {
  const metric = spec.primary?.metric ?? '';
  const m = find(metric);
  return `It decides on ${lower(m?.label ?? metric)}: ${spec.primary?.better ?? m?.better ?? 'lower'} is better.`;
}

// changeWords is one object's change as the review lists it: the registry's change lines, with an operation's
// variants as one weight each ("Weight of b: 0 to 50") and an experiment's state and start in words.
function changeWords(c: S['Change']): string[] {
  const shape = (spec: unknown): Record<string, unknown> | undefined => {
    if (!spec || typeof spec !== 'object') return undefined;
    const out = { ...(spec as Record<string, unknown>) };
    if (c.kind === 'operation' && Array.isArray(out.variants)) {
      const vs = out.variants as { name: string; weight?: number }[];
      delete out.variants;
      for (const v of vs) out[`Weight of ${v.name}`] = v.weight ?? 0;
    }
    if (c.kind === 'experiment') {
      const { state, started_at: at, ...rest } = out;
      return { ...rest, State: state ?? 'draft', ...(typeof at === 'string' ? { Started: when(at) } : {}) };
    }
    return out;
  };
  const before = shape(c.before);
  const after = shape(c.after);
  return changeLines(before, after, c.revert_of, Object.keys({ ...before, ...after }));
}

interface Refusal { text: string; checks?: ApiCheck[] }
const refusalOf = (e: unknown): Refusal => (e instanceof ApiError
  ? { text: e.message, checks: e.code === 'check_failed' ? e.checks?.filter((c) => !c.ok) : undefined }
  : { text: 'Something went wrong.' });

// StartExperiment is the Start sheet of a draft. onEdited is called after the plan line's Edit saved the experiment,
// so the page reads it again.
export function StartExperiment(p: { d: Detail; onClose(): void; onStarted(): void; onEdited?(): void }): ReactElement {
  const { d } = p;
  const spec = d.spec;
  const operation = spec.operation;
  const control = spec.control ?? 'default';
  const unit = spec.unit ?? 'unit';
  // A change key names who each write is for, a dry run too; a person may.
  const behalf = useBehalf();
  const op = useVariants(operation);
  const measures = useMeasures();
  const variants = op.variants ? ordered(op.variants, control) : undefined;

  const [step, setStep] = useState<'shares' | 'review'>('shares');
  // picked is undefined until the person changes a share: until then the shares are an even split.
  const [picked, setPicked] = useState<Shares>();
  const [note, setNote] = useState<Refusal>();
  const [review, setReview] = useState<{ weights: Shares; res: S['ABWriteResult'] }>();
  const [reason, setReason] = useState('');
  const [reasonError, setReasonError] = useState<string>();
  const [busy, setBusy] = useState<'review' | 'start' | null>(null);
  const [warnings, setWarnings] = useState<ApiCheck[]>();
  const [editing, setEditing] = useState(false);
  const reasonRef = useRef<HTMLInputElement>(null);
  const box = useRef<HTMLDivElement>(null);
  const cameBack = useRef(false);

  const shares: Shares = picked ?? (variants ? evenShares(variants, control) : {});
  const problem = variants ? sharesProblem(shares, variants, control, operation) : undefined;
  const path = `/admin/v1/experiments/${encodeURIComponent(d.name)}/start`;

  // The plan at these shares: the test gets twice the smallest share of the traffic, as two arms at that share.
  const metric = spec.primary?.metric ?? '';
  const live = Object.values(shares).filter((n) => n > 0);
  const share = live.length ? Math.min(1, Number(((2 * Math.min(...live)) / 100).toPrecision(12))) : 1;
  // With no smallest change set, the plan is for a 5% change, said as such, so Start always says how long it takes.
  const mde = spec.mde || DEFAULT_MDE;
  const plan = usePlan(variants && !problem && isCallMeasure(metric)
    ? { operation, metric, mde, alpha: spec.alpha || 0.05, unit, share } : null);

  // The sheet draws its buttons in its bar, outside this component's own markup.
  const inBar = (pick: string) => box.current?.closest('.sht')?.querySelector<HTMLElement>(`.ph-acts ${pick}`);
  // The review puts the focus on the reason; Back puts it on Review, as ObjectEditor does. Each step's buttons go
  // when the other step's come, so the focus would land on the page otherwise.
  useEffect(() => {
    if (step === 'review') reasonRef.current?.focus({ preventScroll: true });
    else if (cameBack.current) inBar('.exs-go')?.focus();
    cameBack.current = false;
  }, [step]);
  // After a start that warned, the sheet's one button is Done, and it takes the focus.
  useEffect(() => {
    if (warnings) inBar('.btn')?.focus();
  }, [warnings]);

  const pick = (next: Shares) => {
    setPicked(next);
    setNote(undefined);
    setReview(undefined);
  };

  async function runReview() {
    if (busy !== null || !variants) return;
    if (problem) {
      setNote({ text: problem });
      return;
    }
    const weights = Object.fromEntries(variants.map((v) => [v, lookup(shares, v) ?? 0]));
    setNote(undefined);
    setBusy('review');
    try {
      const res = await api.send<S['ABWriteResult']>('POST', path, { weights }, { onBehalfOf: behalf.value ?? behalf.dry, dryRun: true });
      setReview({ weights, res });
      setStep('review');
    } catch (e) {
      if (!behalf.failed(e)) setNote(refusalOf(e));
    } finally {
      setBusy(null);
    }
  }

  async function start() {
    if (busy !== null || !review) return;
    const why = reason.trim() ? headerProblem(reason) : undefined;
    setReasonError(why);
    if (why || !behalf.check()) return;
    setNote(undefined);
    setBusy('start');
    let res: S['ABWriteResult'];
    try {
      res = await api.send<S['ABWriteResult']>('POST', path, { weights: review.weights }, { reason: reason.trim() || undefined, onBehalfOf: behalf.value });
    } catch (err) {
      if (!behalf.failed(err)) setNote(refusalOf(err));
      setBusy(null);
      return;
    }
    // The start wrote the operation's weights: every list of operations on the page reads them again.
    op.reload();
    setBusy(null);
    // The start is applied, with or without warnings.
    toast(`Started the experiment ${d.name}.`);
    if (res.warnings?.length) setWarnings(res.warnings);
    else p.onStarted();
  }

  const back = () => {
    cameBack.current = true;
    setNote(undefined);
    setReasonError(undefined);
    setStep('shares');
  };
  // A start on its way lands whether the sheet is open or not, so closing waits for its answer; after a start that
  // warned, closing is Done.
  const close = () => {
    if (busy === 'start') return;
    if (warnings) p.onStarted();
    else p.onClose();
  };

  if (editing) {
    return (
      <EditExperiment name={d.name} onClose={() => setEditing(false)}
        onSaved={() => {
          setEditing(false);
          p.onEdited?.();
        }} />
    );
  }

  // What starting does: the hint of the shares' section, and the sentence over a step that has no shares to show.
  const says = (
    <>
      Starting sends {operation}'s live calls to its variants at these shares.{' '}
      {unit === 'call' ? 'Each call is drawn on its own.' : `Each ${ONE[unit]} keeps its variant for the whole test.`}
    </>
  );
  const intro = <p className="exs-intro">{says}</p>;

  let planLine: ReactNode = null;
  // No smallest change set: the line says the plan is for 5%, and Edit sets one.
  const unset = !spec.mde && <>{' '}The experiment sets no smallest change worth seeing.</>;
  if (variants && isCallMeasure(metric)) {
    if (!problem && plan.error) {
      // Too few calls to plan from is said in words; a real failure leaves the line out, as the form shows it.
      const label = measures.find(metric)?.label ?? metric;
      const note = planNote(plan.error, { operation, label, one: ONE[unit], many: MANY[unit] });
      if (note.quiet) planLine = <p className="exs-plan quiet">{note.text}{unset}</p>;
    } else if (!problem && plan.plan) {
      const fixed = spec.mode === 'fixed';
      const units = fixed ? plan.plan.units_per_arm.fixed : plan.plan.units_per_arm.sequential;
      const days = fixed ? plan.plan.days_fixed : plan.plan.days;
      planLine = (
        <p className="exs-plan">
          {`${spec.mde ? 'At these shares' : `To see a ${Math.round(mde * 100)}% change at these shares`}: about ${count(units)} ${MANY[unit]} per variant, about ${days === 1 ? '1 day' : `${count(days)} days`}.`}
          {unset}
        </p>
      );
    }
  }

  // While the plan loads, or when shares leave nothing to plan, Edit still says no smallest change is set.
  if (!planLine && unset && variants && isCallMeasure(metric)) planLine = <p className="exs-plan quiet">{unset}</p>;

  let body: ReactNode;
  if (warnings) {
    body = (
      <div className="exs-done">
        <p className="exs-intro">{`${d.name} runs.`}</p>
        {warnings.map((w, i) => <p key={i} className="exp-warn-t exp-warned" role="status">{`Warning: ${w.message ?? w.name}`}</p>)}
      </div>
    );
  } else if (step === 'review' && review) {
    body = (
      <div className="oe-review">
        <p className="oe-dry">
          <Icon name="check" size={14} />
          bobr checked this with a dry run. Nothing has started yet.
        </p>
        <div className="exs-words">
          <p>{splitWords(review.weights, variants ?? Object.keys(review.weights), operation, unit)}</p>
          <p>{`Phase 1 starts. ${decidesWords(spec, measures.find)}`}</p>
          <p>{stopWords(spec)}</p>
        </div>
        <h3 className="oe-h">What it writes</h3>
        <ul className="oe-lines exs-changes">
          {review.res.changes.map((c, i) => (
            <li key={i}>
              <span className="exs-obj">{c.kind} {c.name}</span>
              <ul>{changeWords(c).map((l, j) => <li key={j}>{l}</li>)}</ul>
            </li>
          ))}
        </ul>
        {review.res.warnings && review.res.warnings.length > 0 && (
          <div className="oe-warn" role="status">
            <b>bobr warns, but would start it:</b>
            <ul>{review.res.warnings.map((w, i) => <li key={i}>{w.message ? `${w.name}: ${w.message}` : w.name}</li>)}</ul>
          </div>
        )}
        <NoteField value={reason} error={reasonError} inputRef={reasonRef} onChange={setReason} onEnter={() => void start()} />
        {behalf.field}
      </div>
    );
  } else if (op.error) {
    body = <>{intro}<ErrorState error={op.error} onRetry={op.reload} /></>;
  } else if (op.missing) {
    body = <>{intro}<p className="exp-err">{`No operation is called ${operation}: it cannot start. Edit the experiment to test another one.`}</p></>;
  } else if (!variants) {
    body = <>{intro}<p className="exs-plan quiet">{`Reading ${operation}'s variants`}</p></>;
  } else {
    body = (
      <Section title="Traffic shares" hint={says}>
        <TrafficShares variants={variants} control={control} value={shares} onChange={pick} disabled={busy !== null} />
        <div className="exs-planbox">
          <div role="status" aria-live="polite">{planLine}</div>
          {/* Edit sets the smallest change; it sits beside the plan, not inside its sentence. */}
          {!spec.mde && planLine && <Button size="xs" className="exs-edit" onClick={() => setEditing(true)}>Edit</Button>}
        </div>
      </Section>
    );
  }

  const off = busy !== null || undefined;
  // The footer says what bobr is doing, as the object editor's footer does, and why a step was refused.
  const status = busy === 'review' ? 'Checking with a dry run' : busy === 'start' ? 'Starting' : '';
  const errorView = note && (
    <div className="exs-err" role="alert">
      {note.text}
      {note.checks && note.checks.length > 0 && <ul>{note.checks.map((c, i) => <li key={i}>{c.message ? `${c.name}: ${c.message}` : c.name}</li>)}</ul>}
    </div>
  );

  const reviewing = step === 'review' && review !== undefined;
  // The sheet's bar: Cancel and Review, then Back and Start, and after a start that warned Done alone. The chevron
  // and the outline button close as close says; Back is the outline button of the review.
  return (
    <Sheet className="exs" initialFocus="title" onClose={close}
      title={`Start ${d.name}`}
      done={warnings ? 'Done' : undefined}
      cancelLabel={reviewing ? 'Back' : 'Cancel'}
      onCancel={reviewing ? () => busy === null && back() : undefined}
      primary={reviewing
        ? <Button variant="primary" aria-disabled={off} onClick={() => void start()}>Start</Button>
        : <Button variant="primary" className="exs-go" aria-disabled={off || !variants || undefined} onClick={() => void runReview()}>Review</Button>}
      footer={<div className="exs-foot" hidden={!note && status === ''}>{errorView}<span className="exs-status">{status}</span></div>}>
      <div ref={box} className="exs-body">{body}</div>
    </Sheet>
  );
}
