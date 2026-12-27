// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// New experiment and Edit, as a typed form in the wide ObjectEditor drawer: what it tests, the variants and the
// control, what decides it, how it splits, the plan from the server's planner, and whether it stops itself. Every
// change goes through patch, so the lifecycle fields (state, started_at, ended_at, end_reason, shipped) and anything
// else the form does not show are written back as stored, and a default the person leaves alone stays unwritten.
// ExperimentSpec in api/openapi.yaml is the shape; ExperimentSpec.validate in internal/core/ab.go the rules.
import './form.css';
import { Fragment, type ReactElement, type ReactNode, useCallback, useId, useMemo, useRef } from 'react';
import type { components } from '../../api/schema';
import type { ApiObject, OperationSpec, Settings } from '../../api/types';
import { count, dateShort } from '../../lib/format';
import { changeLines, patch, unlessDefault, useObjects, useSharedGet } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { Combobox, MultiSelect } from '../../ui/Combobox';
import { NumberField, RowList, Section, Select, Switch } from '../../ui/form';
import { EntityLink } from '../../ui/EntityLink';
import { Button, ErrorState, Field, Icon, Segmented } from '../../ui/kit';
import { type FormContext, ObjectEditor, type Problem, useFormProblem } from '../../ui/ObjectEditor';
import { ObjectPicker } from '../../ui/pickers';
import { Sheet } from '../../ui/Sheet';
import { Missing } from '../judges/Missing';
import { PlaceTitle } from '../registry/placeTitle';
import { countsOutcomes, findMeasure, fromShown, isCallMeasure, type Measure, measureLabel, toShown, unitLabel, useMeasures } from './measures';
import { type Plan, planNote, usePlan } from './plan';
import { lower, SPLIT_BY, stopWords } from './words';

type S = components['schemas'];
type Spec = S['ExperimentSpec'];
type Guard = S['Guardrail'];
type Unit = S['UnitKind'];
type Measures = ReturnType<typeof useMeasures>;

// refText names a pinned prompt as Bind and an include do: support/reply@v3, support/reply@staging, or
// support/reply@production when it names neither.
const refText = (r: NonNullable<Settings['prompt']>) => `${r.name}@${r.version ? `v${r.version}` : (r.label ?? 'production')}`;

const NAME_HINT = 'Lowercase letters, digits, dots, dashes and underscores. It cannot change later.';
const FROZEN_HINT = 'It cannot change once the experiment runs.';
const TYPED_HINT = 'An outcome or a score your app or a judge reports: outcome:<name>, outcome_value:<name> or score:<name>.';
// STARTED are the states after a start: the operation, the control and the unit are kept from then on.
const STARTED = new Set(['running', 'stopped', 'concluded']);
const WEEK = 604800;

const UNITS: { value: Unit; label: string; text: ReactNode }[] = [
  { value: 'unit', label: 'By unit', text: <>The <span className="mono">X-Bobr-Unit</span> id your app sends, such as a ticket or a conversation. Best for outcomes.</> },
  { value: 'tenant', label: 'By tenant', text: 'A whole customer sees one variant. Slower: there are fewer of them.' },
  { value: 'entity', label: 'By entity', text: <>The <span className="mono">X-Bobr-Entity</span> id your app sends, such as an account or a lead.</> },
  { value: 'call', label: 'Per call', text: 'Each call is drawn on its own. Fastest, but outcomes cannot count.' },
];
const NOUN: Record<Unit, string> = { unit: 'units', tenant: 'tenants', entity: 'entities', call: 'calls' };
const ONE: Record<Unit, string> = { unit: 'unit', tenant: 'tenant', entity: 'entity', call: 'call' };
const WINDOWS: [number, string][] = [[3600, '1 hour'], [86400, '1 day'], [259200, '3 days'], [WEEK, '7 days'], [1209600, '14 days'], [2592000, '30 days']];
const ALPHAS = [0.01, 0.05, 0.1, 0.2];
const IN: Record<number, string> = { 0.01: '1 test in 100 finds', 0.05: '1 test in 20 finds', 0.1: '1 test in 10 finds', 0.2: '1 test in 5 finds' };
const MODE_HINT = {
  sequential: 'Look any time and stop as soon as it decides. Needs a few more units.',
  fixed: 'Narrower intervals and fewer units, but read it only once, at the size you set. Looking early breaks it.',
};

const cx = (...n: (string | false | undefined)[]) => n.filter(Boolean).join(' ');
const round = (n: number) => Number(n.toPrecision(12));
const pct = (f: number) => `${round(f * 100)}%`;
const confidence = (alpha: number) => pct(1 - alpha);
// alphaHint says what a confidence means: "At 95%, 1 test in 20 finds a change that is not there."
const alphaHint = (alpha: number) => `At ${confidence(alpha)}, ${IN[alpha] ?? `${round(alpha * 100)} tests in 100 find`} a change that is not there.`;
const andList = (xs: string[]) => (xs.length < 2 ? xs.join('') : `${xs.slice(0, -1).join(', ')} and ${xs.at(-1)}`);

// windowWords is an outcome window in words: "7 days", or for a value the list lacks "2 hours".
function windowWords(seconds: number): string {
  const preset = WINDOWS.find(([s]) => s === seconds);
  if (preset) return preset[1];
  const [n, word] = seconds % 3600 === 0 ? [seconds / 3600, 'hour'] : seconds % 60 === 0 ? [seconds / 60, 'minute'] : [seconds, 'second'];
  return `${count(n)} ${word}${n === 1 ? '' : 's'}`;
}

// Arm is one variant of an operation, as the form lists it.
interface Arm { name: string; weight: number; settings?: Settings }

// armsOf is an operation's variants; an operation with none has one, default, with every call.
export function armsOf(op: OperationSpec | undefined): Arm[] {
  const v = op?.variants ?? [];
  return v.length ? v.map((x) => ({ name: x.name, weight: x.weight ?? 0, settings: x.settings })) : [{ name: 'default', weight: 1 }];
}

export const opSpec = (list: ApiObject[] | undefined, name: string) => list?.find((o) => o.name === name)?.spec as unknown as OperationSpec | undefined;
const OWN = ['model', 'vendors', 'prompt', 'thinking', 'max_tokens', 'temperature'];

// settingsWords says what a variant sets on top of its operation: "small-1, prompt support/reply@staging,
// thinking low, 600 max tokens", or "the operation's settings". A prompt is named as Bind and an include name it
// (refText): support/reply@v3, support/reply@staging.
export function settingsWords(s: Settings | undefined): string {
  const parts: string[] = [];
  if (s?.model) parts.push(s.model);
  if (s?.vendors?.length) parts.push(`vendors ${s.vendors.join(' then ')}`);
  if (s?.prompt) parts.push(`prompt ${refText(s.prompt)}`);
  if (s?.thinking) parts.push(`thinking ${s.thinking}`);
  if (s?.max_tokens !== undefined) parts.push(`${count(s.max_tokens)} max tokens`);
  if (s?.temperature != null) parts.push(`temperature ${s.temperature}`);
  const more = Object.entries(s ?? {}).filter(([k, v]) => !OWN.includes(k) && v != null).length;
  if (more) parts.push(more === 1 ? '1 more setting' : `${more} more settings`);
  return parts.length ? parts.join(', ') : "the operation's settings";
}

// VariantSettings is settingsWords with the model as a link to its page, with its preview: "small-2, 64 max tokens".
export function VariantSettings({ settings }: { settings?: Settings }): ReactElement {
  const model = settings?.model;
  if (!model) return <>{settingsWords(settings)}</>;
  const rest = settingsWords({ ...settings, model: undefined });
  return <><EntityLink kind="model" name={model} />{rest !== "the operation's settings" && `, ${rest}`}</>;
}

// betterOf is the primary measure's direction: the spec's, else the measure's own.
const betterOf = (s: Spec, measures: Measure[]) => s.primary?.better ?? findMeasure(s.primary?.metric ?? '', measures)?.better ?? 'lower';
const usesOutcomes = (s: Spec) => [s.primary?.metric ?? '', ...(s.guardrails ?? []).map((g) => g.metric), ...(s.metrics ?? [])].some(countsOutcomes);

// guardWords is one guardrail in words: "error rate no more than 0.5 points worse".
function guardWords(g: Guard, measures: Measure[]): string {
  const m = findMeasure(g.metric, measures);
  const n = toShown(m, g);
  const unit = unitLabel(m, !!g.relative);
  const amount = unit === '%' ? `${n}%` : unit === 'USD' ? `$${n}` : unit ? `${n} ${unit}` : String(n);
  return `${lower(measureLabel(g.metric, measures))} no more than ${amount} worse`;
}

// describeNew is the review of a new experiment: every field it sets, and the defaults it relies on, in words.
function describeNew(s: Spec, name: string, arms: Arm[], measures: Measure[]): string[] {
  const control = s.control ?? 'default';
  const others = arms.map((a) => a.name).filter((n) => n !== control);
  const split = SPLIT_BY[s.unit ?? 'unit'];
  const conf = confidence(s.alpha || 0.05);
  const lines = [`Creates the experiment ${name} on ${s.operation}, as a draft. Nothing changes for users until it starts.`];
  lines.push(others.length ? `Compares ${andList(others)} against ${control}, split ${split}.`
    : `Has only ${control} to compare, split ${split}: add a variant on the operation's page before it starts.`);
  lines.push(`Decides on ${lower(measureLabel(s.primary.metric, measures))}: ${betterOf(s, measures)} is better.`
    + (s.mde ? ` Plans for a ${pct(s.mde)} change at ${conf} confidence.` : ` Reads it at ${conf} confidence.`));
  if (s.guardrails?.length) lines.push(`Guardrails: ${s.guardrails.map((g) => guardWords(g, measures)).join('; ')}.`);
  if (s.metrics?.length) lines.push(`Also shows ${andList(s.metrics.map((x) => lower(measureLabel(x, measures))))}.`);
  if (usesOutcomes(s)) lines.push(`Counts outcomes for ${windowWords(s.outcome_window_seconds || WEEK)} after a unit's first call.`);
  lines.push(s.mode === 'fixed' ? `Reads the result once, at ${count(s.planned_units ?? 0)} ${NOUN[s.unit ?? 'unit']} per variant.` : 'Reads the result as it goes.');
  lines.push(stopWords(s));
  return lines;
}

// FIELDS are the form's fields in its order: the keys each reads, its label, and its value in words with the
// defaults applied, for the review of an edit.
const FIELDS: [string, string, (s: Spec, m: Measure[]) => string][] = [
  ['operation', 'Operation', (s) => s.operation],
  ['control', 'Control', (s) => s.control ?? 'default'],
  ['primary', 'Primary measure', (s, m) => lower(measureLabel(s.primary?.metric ?? '', m))],
  ['primary', 'Better is', (s, m) => betterOf(s, m)],
  ['guardrails', 'Guardrails', (s, m) => (s.guardrails?.length ? s.guardrails.map((g) => guardWords(g, m)).join('; ') : 'none')],
  ['metrics', 'Also show', (s, m) => (s.metrics?.length ? s.metrics.map((x) => lower(measureLabel(x, m))).join(', ') : 'none')],
  ['unit', 'Split', (s) => SPLIT_BY[s.unit ?? 'unit']],
  ['outcome_window_seconds', 'Count outcomes for', (s) => windowWords(s.outcome_window_seconds || WEEK)],
  ['mde', 'Smallest change worth seeing', (s) => (s.mde ? pct(s.mde) : 'not set')],
  ['mode', 'Read the result', (s) => (s.mode === 'fixed' ? 'once, at a set size' : 'as it goes')],
  ['alpha', 'Confidence', (s) => confidence(s.alpha || 0.05)],
  ['planned_units', 'Units per variant', (s) => (s.planned_units ? count(s.planned_units) : 'not set')],
  ['auto_stop', 'Stop when a guardrail breaks', (s) => (s.auto_stop === false ? 'off' : 'on')],
];

// describeEdit is the review of an edit in the form's words, then any key the form does not know, as changeLines
// words it, so nothing changes unseen.
function describeEdit(before: Spec, after: Spec, measures: Measure[]): string[] {
  const lines: string[] = [];
  for (const [, label, words] of FIELDS) {
    const [a, b] = [words(before, measures), words(after, measures)];
    if (a !== b) lines.push(`${label}: ${a} to ${b}`);
  }
  const known = new Set(FIELDS.map(([k]) => k));
  const rest = (s: Spec) => Object.fromEntries(Object.entries(s).filter(([k]) => !known.has(k)));
  return [...lines, ...changeLines(rest(before), rest(after))];
}

const RUNNING_NOTICE = 'It keeps running while you save: no phase starts and no unit changes variant. '
  + 'Operation, control and split cannot change while it runs.';

function notice(before: Spec | undefined): ReactNode {
  return before?.state === 'running' ? <p>{RUNNING_NOTICE}</p> : undefined;
}

// problem is the form's check before the dry run: every problem at once, so the person fixes them in one pass.
// stored is the saved spec the draft is based on: an mde it already holds passes. With no catalog read, the
// server checks the names.
function problem(d: Spec, measures: Measure[], stored: Spec | undefined): Problem[] | undefined {
  const notMeasure = (x: string) => `${x} is not a measure: pick one from the list, or type outcome:, outcome_value: or score: and a name.`;
  const check = (x: string): string | undefined => {
    if (!measures.length) return undefined;
    const m = findMeasure(x, measures);
    if (!m) return notMeasure(x);
    return m.decides ? undefined : `${m.label} is only shown: it never decides. Pick another measure.`;
  };
  const out: Problem[] = [];
  if (!d.operation) out.push({ field: 'operation', message: 'Pick an operation.' });
  const primary = d.primary?.metric ? check(d.primary.metric) : 'Pick the measure that decides.';
  if (primary) out.push({ field: 'primary.metric', message: primary });
  for (const [i, g] of (d.guardrails ?? []).entries()) {
    const bad = !g.metric || !(g.max_worse > 0) ? 'pick a measure and how much worse it may get.' : check(g.metric);
    if (bad) out.push({ field: 'guardrails', message: `Guardrail ${i + 1}: ${bad}` });
  }
  const shown = (d.metrics ?? []).find((x) => measures.length && !findMeasure(x, measures));
  if (shown) out.push({ field: 'metrics', message: notMeasure(shown) });
  if (d.mde && d.mde !== stored?.mde && !(d.mde >= 0.01 && d.mde <= 0.99)) {
    out.push({ field: 'mde', message: 'The smallest change worth seeing is a percent from 1 to 99.' });
  }
  if (d.mode === 'fixed' && !(d.planned_units && d.planned_units >= 1)) out.push({ field: 'planned_units', message: 'Once at a set size needs the units per variant.' });
  return out.length ? out : undefined;
}

// experimentMissing is what Review and create still waits for, in the form's order and in words.
export function experimentMissing(d: Spec): string[] {
  return [...(d.operation ? [] : ['an operation']), ...(d.primary?.metric ? [] : ['a primary measure'])];
}

// New experiment (no object) or edit of a stored one, in a wide ObjectEditor drawer. When the stored
// experiment has started (state running, stopped or concluded), operation, control and unit are read only.
export function ExperimentForm(p: { object?: ApiObject; operation?: string; onClose(): void; onSaved(saved: ApiObject): void }): ReactElement {
  const m = useMeasures();
  const ops = useObjects('operation');
  // name is the Name field as the form last drew it: the review of a new experiment says it.
  const name = useRef('');
  const initial = useMemo(() => ({ operation: p.operation ?? '', primary: { metric: 'cost_per_call' }, mde: 0.05 }) as Spec, [p.operation]);
  return (
    <ObjectEditor<Spec> kind="experiment" noun="experiment" object={p.object} wide nameHint={NAME_HINT} initial={initial}
      // Review and create waits for what every experiment has: its operation and its primary measure. The form
      // says which of them is missing in words (Missing), since the held button says it only on hover.
      ready={(d) => experimentMissing(d).length === 0}
      problem={(d, _name, saved) => problem(d, m.measures, saved)}
      describe={(before, after) => (before ? describeEdit(before, after, m.measures)
        : describeNew(after, name.current, armsOf(opSpec(ops.data, after.operation)), m.measures))}
      notice={notice} onClose={p.onClose} onSaved={p.onSaved}>
      {(draft, set, ctx) => {
        name.current = ctx.name;
        // started follows the saved spec, also after Load the latest version.
        return <ExperimentFields draft={draft} set={set} ctx={ctx} started={STARTED.has(ctx.stored?.state ?? '')} m={m} />;
      }}
    </ObjectEditor>
  );
}

// EditExperiment reads the stored experiment and opens ExperimentForm on it. The sheet ObjectEditor opens on it holds
// its place while it loads, under ObjectEditor's title for a stored object (PlaceTitle) and at the same width, so
// nothing moves when the experiment arrives.
export function EditExperiment({ name, onClose, onSaved }: { name: string; onClose(): void; onSaved(saved: ApiObject): void }): ReactElement {
  const object = useApi<ApiObject>(`/admin/v1/objects/experiment/${encodeURIComponent(name)}`);
  if (object.data) return <ExperimentForm object={object.data} onClose={onClose} onSaved={onSaved} />;
  return (
    <Sheet size="wide" className="oe oe-sheet" initialFocus="title" cancelLabel="Close" onClose={onClose}
      title={<PlaceTitle noun="experiment" name={name} />}>
      <div className="oe-fields">
        {object.error ? <ErrorState error={object.error} onRetry={object.reload} /> : <p className="exf-quiet">Loading the experiment</p>}
      </div>
    </Sheet>
  );
}

// sharesHint says where each variant's share of traffic is picked: at the start, or once it has started, by Ramp on
// the experiment's page (the form edits a running experiment too).
const sharesHint = (started: boolean) =>
  (started ? "Ramp on the experiment's page changes each one's share of traffic." : "You pick each one's share of traffic when you start.");

interface FieldsProps { draft: Spec; set(next: Spec): void; ctx: FormContext<Spec>; started: boolean; m: Measures }

function ExperimentFields({ draft, set, ctx, started, m }: FieldsProps): ReactElement {
  const { stored, errorFor } = ctx;
  const uid = useId();
  const ops = useObjects('operation');
  const running = useSharedGet<S['ExperimentList']>('/admin/v1/experiments', { state: 'running' });
  const op = draft.operation;
  const metric = draft.primary?.metric ?? '';
  const unit = draft.unit ?? 'unit';
  const mode = draft.mode ?? 'sequential';
  const alpha = draft.alpha || 0.05;
  const outcomes = usesOutcomes(draft);
  // A measure the catalog does not know, or one that never decides, is a problem of the form (problem), not a
  // question for the planner.
  const known = !m.measures.length || !!m.find(metric)?.decides;
  const plan = usePlan(op && known && draft.mde && isCallMeasure(metric) ? { operation: op, metric, mde: draft.mde, alpha, unit } : null);

  // The operation picker's hint: how many variants, and the experiment that runs on it, if one does.
  const runningOn = useMemo(() => new Map((running.data?.experiments ?? []).map((e) => [e.spec.operation, e.name])), [running.data]);
  const opHint = useCallback((o: ApiObject) => {
    const n = armsOf(o.spec as unknown as OperationSpec).length;
    const ex = runningOn.get(o.name);
    return `${n === 1 ? '1 variant' : `${n} variants`}${ex ? `, ${ex} runs on it: one at a time` : ''}`;
  }, [runningOn]);

  // A new operation keeps the control when it has that variant, else falls back to default.
  const pickOperation = (v: string | null) => {
    const next = v ?? '';
    const keep = draft.control === undefined || armsOf(opSpec(ops.data, next)).some((a) => a.name === draft.control);
    set(patch(draft, { operation: next, ...(keep ? {} : { control: undefined }) }));
  };
  // control is written only when the pick differs from what is stored, or from default when nothing is.
  const onControl = (v: string) => set(patch(draft, { control: v === (stored?.control ?? 'default') ? stored?.control : v }));
  // A new measure takes its own direction: better is written only when it differs from the measure's.
  const pickPrimary = (v: string | null) => set(patch(draft, { primary: { metric: v ?? '' } }));
  const own = findMeasure(metric, m.measures)?.better ?? 'lower';
  const pickBetter = (b: 'lower' | 'higher') => {
    const keep = b === own && !(stored?.primary && Object.hasOwn(stored.primary, 'better'));
    set(patch(draft, { primary: keep ? { metric } : { metric, better: b } }));
  };
  const listed = m.measures.some((x) => !x.family && x.name === metric);
  const primaryHint = listed ? findMeasure(metric, m.measures)?.description : TYPED_HINT;

  const modeLabel = useId();
  const alphaLabel = useId();
  const betterLabel = useId();
  const unitLabelId = useId();
  const guardId = useId();
  const alphas = ALPHAS.includes(alpha) ? ALPHAS : [...ALPHAS, alpha].sort((a, b) => a - b);
  const windows = WINDOWS.some(([s]) => s === (draft.outcome_window_seconds || WEEK)) ? WINDOWS
    : [...WINDOWS, [draft.outcome_window_seconds!, windowWords(draft.outcome_window_seconds!)] as [number, string]].sort((a, b) => a[0] - b[0]);
  const fixedUnits = plan.plan?.units_per_arm.fixed;
  const guardError = errorFor('guardrails');

  return (
    <div className="exf">
      {ctx.isNew && <Missing parts={[...(ctx.name.trim() ? [] : ['a name']), ...experimentMissing(draft)]} />}
      <Section title="What it tests" hint="An experiment splits one operation's live calls between its variants and tells you which one is better.">
        <Field label="Operation" data-field="operation" hint={FROZEN_HINT} error={errorFor('operation')}>
          <ObjectPicker kind="operation" value={op || null} hint={opHint} disabled={started} onChange={pickOperation} />
        </Field>
        {op && <OtherTests operation={op} self={ctx.name} />}
      </Section>

      <Section title="Variants to compare"
        hint={op ? <>Each variant is a setup of <span className="mono">{op}</span>: a model, a prompt and its settings. {sharesHint(started)}</>
          : `Each variant is a setup of the operation: a model, a prompt and its settings. ${sharesHint(started)}`}>
        <div data-field="control">
          <VariantsSection operation={op} control={draft.control ?? 'default'} onControl={onControl} started={started} />
          {errorFor('control') && <div className="field-err">{errorFor('control')}</div>}
        </div>
      </Section>

      <Section title="What decides it" hint="One measure picks the winner. Guardrails are measures a variant must not make worse.">
        <div className="exf-two">
          <Field label="Primary measure" data-field="primary.metric" hint={primaryHint} error={errorFor('primary.metric')}>
            <Combobox value={metric || null} options={m.options(true)} allowCustom loading={m.loading} placeholder="Pick a measure"
              onChange={pickPrimary} />
          </Field>
          <div className="field" data-field="primary.better">
            <span className="exf-l" id={betterLabel}>Better is</span>
            <Segmented<'lower' | 'higher'> label="Better is" aria-describedby={`${betterLabel}-h`} value={draft.primary?.better ?? own} onChange={pickBetter}
              options={[{ value: 'lower', label: 'Lower' }, { value: 'higher', label: 'Higher' }]} />
            <div className="field-hint" id={`${betterLabel}-h`}>Set from the measure. Change it only for an unusual goal.</div>
          </div>
        </div>
        <div className="field" data-field="guardrails">
          <span className="exf-l" id={guardId}>Guardrails</span>
          <div className="field-hint exf-above" id={`${guardId}-h`}>bobr calls one broken only when it is sure, never on one bad reading.</div>
          <RowList<Guard> label="Guardrails" addLabel="Add a guardrail" rows={draft.guardrails ?? []}
            aria-describedby={cx(`${guardId}-h`, guardError && `${guardId}-e`) || undefined}
            // A new row has no limit yet, so its field starts empty: typing 5 gives 5, not 05.
            blank={() => ({ metric: '' }) as Guard}
            onChange={(rows) => set(patch(draft, { guardrails: unlessDefault(stored, 'guardrails', rows, []) }))}
            render={(g, setRow, i) => <GuardRow g={g} set={setRow} i={i} m={m} />} />
          {guardError && <div className="field-err" id={`${guardId}-e`}>{guardError}</div>}
        </div>
        <Field label="Also show" data-field="metrics" hint="Shown in the report for context. They never decide." error={errorFor('metrics')}>
          <MultiSelect value={draft.metrics ?? []} options={m.options(false)} allowCustom loading={m.loading} placeholder="Add a measure"
            onChange={(v) => set(patch(draft, { metrics: unlessDefault(stored, 'metrics', v, []) }))} />
        </Field>
      </Section>

      <Section title="Who gets which variant" hint="What bobr splits on: everything with the same id keeps the same variant for the whole test.">
        <div className="field" data-field="unit">
          <span className="exf-l" id={unitLabelId}>Split by</span>
          <div role="radiogroup" aria-labelledby={unitLabelId} className="exf-cards">
            {UNITS.map((u) => (
              <label key={u.value} className={cx('exf-card', unit === u.value && 'on', started && 'off')}>
                <input type="radio" name={`${uid}-unit`} value={u.value} checked={unit === u.value} disabled={started} aria-label={u.label}
                  aria-describedby={`${uid}-${u.value}`} onChange={() => set(patch(draft, { unit: unlessDefault(stored, 'unit', u.value, 'unit') }))} />
                <span className="exf-ct">
                  <b aria-hidden="true">{u.label}</b>
                  <span id={`${uid}-${u.value}`}>{u.text}</span>
                </span>
              </label>
            ))}
          </div>
          {started && <div className="field-hint">{FROZEN_HINT}</div>}
        </div>
        {outcomes && (
          <Field label="Count outcomes for" data-field="outcome_window_seconds" hint="After a unit's first call. An outcome that comes later does not count.">
            <Select value={String(draft.outcome_window_seconds || WEEK)}
              options={windows.map(([s, words]) => ({ value: String(s), label: s === WEEK ? `${words}, the default` : words }))}
              onChange={(v) => set(patch(draft, { outcome_window_seconds: unlessDefault(stored, 'outcome_window_seconds', Number(v), WEEK) }))} />
          </Field>
        )}
        {outcomes && unit === 'call' && <p className="exf-warn" role="status">Per call, outcomes cannot count: pick another split to use outcome measures.</p>}
      </Section>

      <Section title="The plan"
        hint={op ? <>How long the test takes to tell, from <span className="mono">{op}</span>'s calls in the last 14 days.</>
          : "How long the test takes to tell, from the operation's calls in the last 14 days."}>
        <Field label="Smallest change worth seeing" data-field="mde" className="exf-mde" error={errorFor('mde')}
          hint="Smaller changes need many more units: half the change takes four times as long.">
          <NumberField value={draft.mde ? round(draft.mde * 100) : null} unit="%" min={1} max={99}
            onChange={(v) => set(patch(draft, { mde: v === null ? undefined : round(v / 100) }))} />
        </Field>
        <div className="field" data-field="mode">
          <span className="exf-l" id={modeLabel}>Read the result</span>
          <Segmented<'sequential' | 'fixed'> label="Read the result" aria-describedby={`${modeLabel}-h`} value={mode}
            options={[{ value: 'sequential', label: 'As it goes' }, { value: 'fixed', label: 'Once, at a set size' }]}
            onChange={(v) => set(patch(draft, {
              mode: unlessDefault(stored, 'mode', v, 'sequential'),
              // Units per variant belong to the fixed mode: leaving it drops a number typed there.
              ...(v === 'sequential' && !(stored && Object.hasOwn(stored, 'planned_units')) ? { planned_units: undefined } : {}),
            }))} />
          <div className="field-hint" id={`${modeLabel}-h`}>{MODE_HINT[mode]}</div>
        </div>
        <div className="field" data-field="alpha">
          <span className="exf-l" id={alphaLabel}>Confidence</span>
          <Segmented label="Confidence" aria-describedby={`${alphaLabel}-h`} value={String(alpha)}
            options={alphas.map((a) => ({ value: String(a), label: confidence(a) }))}
            onChange={(v) => set(patch(draft, { alpha: unlessDefault(stored, 'alpha', Number(v), 0.05) }))} />
          <div className="field-hint" id={`${alphaLabel}-h`}>{alphaHint(alpha)}</div>
        </div>
        {mode === 'fixed' && (
          <div className="exf-units">
            <Field label="Units per variant" data-field="planned_units" hint="bobr shows no verdict before each variant reaches it." error={errorFor('planned_units')}>
              <NumberField value={draft.planned_units ?? null} integer min={1} unit={NOUN[unit]}
                onChange={(v) => set(patch(draft, { planned_units: v ?? undefined }))} />
            </Field>
            {fixedUnits !== undefined && (
              <Button size="sm" onClick={() => set(patch(draft, { planned_units: fixedUnits }))}>{`Use the plan's ${count(fixedUnits)}`}</Button>
            )}
          </div>
        )}
        <PlanLine op={op} metric={metric} known={known} label={measureLabel(metric, m.measures)} mde={draft.mde} mode={mode} unit={unit} plan={plan} />
      </Section>

      <Section title="Stopping" hint="bobr never gives a variant more traffic by itself. It can take traffic away when something breaks.">
        <div data-field="auto_stop">
          <Switch label="Stop when a guardrail breaks" checked={draft.auto_stop ?? true}
            hint="bobr sets that variant's share to 0, stops the test and sends the ab.guardrail alert. With no guardrail, nothing stops it."
            onChange={(v) => set(patch(draft, { auto_stop: unlessDefault(stored, 'auto_stop', v, true) }))} />
        </div>
      </Section>
    </div>
  );
}

// GuardRow is one guardrail: its measure, "worse by at most", a number and its unit, the measure's or "%". The
// number shows as people read it (toShown) and is stored as the spec has it; any other key of the row is kept.
function GuardRow({ g, set, i, m }: { g: Guard; set(g: Guard): void; i: number; m: Measures }) {
  const measure = m.find(g.metric);
  const rel = !!g.relative;
  const has = g.max_worse !== undefined;
  const shown = has ? toShown(measure, g) : null;
  // rowWith is the row with the shown number n stored for the measure next, relative or not.
  const rowWith = (next: Measure | undefined, r: boolean, n: number | null): Guard => {
    const { relative: _, max_worse: __, ...rest } = g;
    return { ...rest, ...(n === null ? {} : { max_worse: fromShown(next, n, r) }), ...(r ? { relative: true } : {}) } as Guard;
  };
  return (
    <div className="exf-guard">
      <Combobox className="exf-gm" aria-label={`Guardrail ${i + 1} measure`} value={g.metric || null} options={m.options(true)} allowCustom
        loading={m.loading} placeholder="Pick a measure" onChange={(v) => set({ ...rowWith(m.find(v ?? ''), rel, shown), metric: v ?? '' })} />
      <span className="exf-worse">worse by at most</span>
      <NumberField className="exf-gn" aria-label={`Guardrail ${i + 1}: worse by at most`} value={shown} above={0}
        onChange={(v) => set(rowWith(measure, rel, v))} />
      <Select className="exf-gu" aria-label={`Guardrail ${i + 1} unit`} value={rel ? 'rel' : 'abs'}
        options={[{ value: 'abs', label: unitLabel(measure, false) || 'as reported' }, { value: 'rel', label: '%' }]}
        onChange={(v) => set(rowWith(measure, v === 'rel', shown))} />
    </div>
  );
}

type ExperimentList = components['schemas']['ExperimentList'];

// OtherTests says which other draft or running experiment already tests the operation, as links: two tests on one
// operation share its traffic, and only one of them is in force. It says nothing while the list loads or fails.
function OtherTests({ operation, self }: { operation: string; self?: string }): ReactElement | null {
  const list = useSharedGet<ExperimentList>('/admin/v1/experiments');
  const others = (list.data?.experiments ?? []).filter((e) => e.name !== self && e.spec.operation === operation
    && ['draft', 'running'].includes(e.spec.state ?? 'draft'));
  if (!others.length) return null;
  const running = others.some((e) => e.spec.state === 'running');
  return (
    <p className={cx('exf-other', running && 'warn')}>
      <Icon name="info" size={14} />
      <span>
        {others.map((e, i) => (
          <Fragment key={e.name}>
            {i > 0 && (i === others.length - 1 ? ' and ' : ', ')}
            <EntityLink kind="experiment" name={e.name} />{` (${e.spec.state ?? 'draft'})`}
          </Fragment>
        ))}
        {` already ${others.length === 1 ? 'tests' : 'test'} `}<span className="mono">{operation}</span>.
        {running ? ' Only one experiment on an operation is in force at a time.' : ''}
      </span>
    </p>
  );
}

// VariantsSection lists the picked operation's variants with a radio each for the control: its name, its settings
// in words and its share of calls today, from its weight over the sum. An operation with one variant points to its
// page, where a second one is added.
export function VariantsSection(p: { operation: string; control: string; onControl(v: string): void; started: boolean }): ReactElement {
  const uid = useId();
  const ops = useObjects('operation');
  const arms = armsOf(opSpec(ops.data, p.operation));
  const sum = arms.reduce((n, a) => n + a.weight, 0);
  const missing = !!p.operation && !!ops.data && !p.started && !arms.some((a) => a.name === p.control);
  useFormProblem(missing ? { field: 'control', message: `${p.operation} has no variant ${p.control}: pick the control.` } : undefined);
  if (!p.operation) return <p className="exf-quiet">Pick an operation to see its variants.</p>;
  return (
    <>
      <div className="exf-arms" role="radiogroup" aria-label="Control" aria-describedby={`${uid}-h`}>
        <div className="exf-arms-h" aria-hidden="true"><span>Control</span><span>Variant</span></div>
        {arms.map((a) => (
          <label key={a.name} className={cx('exf-arm', a.name === p.control && 'on', p.started && 'off')}>
            <input type="radio" name={`${uid}-control`} value={a.name} checked={a.name === p.control} disabled={p.started}
              aria-label={a.name} aria-describedby={`${uid}-${a.name}`} onChange={() => p.onControl(a.name)} />
            <span className="exf-arm-m">
              <span className="mono exf-arm-n" aria-hidden="true">{a.name}</span>
              <span className="exf-arm-s" id={`${uid}-${a.name}`}>
                {settingsWords(a.settings)}
                {sum > 0 && <>{' · '}{`${Math.round((a.weight / sum) * 100)}% of calls today`}</>}
              </span>
            </span>
          </label>
        ))}
      </div>
      <div className="field-hint" id={`${uid}-h`}>
        The control is what every other variant is measured against: usually what runs today.{p.started && ` ${FROZEN_HINT}`}
      </div>
      {arms.length === 1 && (
        <p className="exf-one">
          <span className="mono">{p.operation}</span> has one variant. Add another on the <a href={href('operations', p.operation)}>operation's page</a> to
          compare it with.
        </p>
      )}
    </>
  );
}

// PlanLine says how long the test takes, in the route's numbers, or why bobr cannot say. It asks the planner only
// once the form has what the planner takes (usePlan), and too few calls to plan from is a quiet sentence (planNote).
function PlanLine({ op, metric, known, label, mde, mode, unit, plan }: {
  op: string; metric: string; known: boolean; label: string; mde?: number; mode: 'sequential' | 'fixed'; unit: Unit;
  plan: { plan?: Plan; error?: unknown; loading: boolean };
}) {
  let body: ReactNode;
  if (!op) body = <p className="exf-quiet">Pick an operation to see how long the test takes.</p>;
  else if (!metric || !known) body = <p className="exf-quiet">Pick the measure that decides, and bobr says how long the test takes.</p>;
  else if (!isCallMeasure(metric)) {
    body = (
      <p className="exf-quiet">
        bobr can plan only on call measures such as cost, errors or latency. With an outcome or a score, start the test and watch its interval
        narrow on the report.
      </p>
    );
  } else if (!mde) body = <p className="exf-quiet">Set the smallest change worth seeing, and bobr says how long the test takes.</p>;
  else if (!(mde > 0 && mde < 1)) {
    body = <p className="exf-quiet">Set the smallest change worth seeing to a percent from 1 to 99, and bobr says how long the test takes.</p>;
  } else if (plan.error) {
    const note = planNote(plan.error, { operation: op, label, one: ONE[unit], many: NOUN[unit] });
    body = <p className={note.quiet ? 'exf-quiet' : 'exf-plan-no'}>{note.text}</p>;
  }
  else if (!plan.plan) body = <p className="exf-quiet">{`Reading ${op}'s calls`}</p>;
  else {
    const p = plan.plan;
    const fixed = mode === 'fixed';
    const units = fixed ? p.units_per_arm.fixed : p.units_per_arm.sequential;
    const days = fixed ? p.days_fixed : p.days;
    body = (
      <>
        <p className="exf-plan-big">
          About <b>{`${count(units)} ${NOUN[unit]} per variant`}</b>, about <b>{days === 1 ? '1 day' : `${count(days)} days`}</b> at today's traffic.
        </p>
        <p className="exf-plan-src">{`From ${count(p.units)} ${NOUN[unit]} since ${dateShort(p.since)}, about ${count(p.units_per_day)} new a day.`}</p>
      </>
    );
  }
  return <div className="exf-plan" role="status" aria-live="polite">{body}</div>;
}
