// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The alert form, drawn inside ObjectEditor by AlertEditor: what the alert watches and which calls count,
// when it fires, and who it tells, with the alert's chart of the last 24 hours under it as a live preview
// drawn from the draft. Every change goes through patch, so the fields the panel sets (muted_until,
// mute_reason, disabled) and any the form does not show are kept. The measures and the values a measure
// splits by are the app's own lists, the ones Analytics offers; the channels come from the settings.
import { type HTMLAttributes, type ReactElement, useCallback, useEffect, useId, useMemo, useState } from 'react';
import type { ApiObject } from '../../api/types';
import { count } from '../../lib/format';
import { patch, useObjects } from '../../lib/objects';
import { Combobox, type Option } from '../../ui/Combobox';
import { NumberField, Section, Select } from '../../ui/form';
import { type FormContext, type Problem } from '../../ui/formContext';
import { Field, Segmented } from '../../ui/kit';
import { ObjectEditor } from '../../ui/ObjectEditor';
import { ChannelsPicker } from '../../ui/pickers';
import { BYS, MEASURES } from '../analytics/analytics';
import { bysOf, TRACE_MEASURES } from '../traces/list';
import { Chart } from './AlertChart';
import { type AlertSpec, MIN_CALLS, OPS, ruleText, type Unit, unitOf } from './alerts';
import './alert-form.css';

type Condition = AlertSpec['condition'];
type Compare = 'value' | 'previous' | 'week';
type DurUnit = 's' | 'm' | 'h';
type Rest = Omit<HTMLAttributes<HTMLDivElement>, 'onChange' | 'placeholder'>;

// A new alert reads "error rate above 5.0% over 10 minutes".
const INITIAL: AlertSpec = { measure: 'error_rate', window: '10m', condition: { op: '>', value: 0.05 } };
// MEASURE_OPTIONS are the measures an alert may watch: Analytics' calls measures, then the trace and span ones.
const MEASURE_OPTIONS: Option[] = [
  ...MEASURES.map((m) => ({ value: m.name, label: m.label, group: 'Calls' })),
  ...TRACE_MEASURES.map((m) => ({ value: m.name, label: m.label, group: 'Traces' })),
];
const MEASURE_NAMES = MEASURE_OPTIONS.map((o) => o.value);
// byOptions is what a measure splits by: a trace or span measure the dimensions of its grain, a calls measure the ledger's.
const byOptions = (measure: string): Option[] => (bysOf(measure) ?? BYS).map((b) => ({ value: b.name, label: b.label }));
const NAME_HINT = 'Lowercase letters, digits, dot, dash and underscore. Like checkout-errors.';
const PREVIEW_HINT = 'The rule as the form has it now, over the last 24 hours. A filter applies once you stop typing.';
// FILTER_WAIT is how long the chart waits after the last key in the filter before it asks again.
const FILTER_WAIT = 500;

const OP_OPTIONS = Object.entries(OPS).map(([value, label]) => ({ value: value as Condition['op'], label }));
const COMPARE_OPTIONS: { value: Compare; label: string }[] = [
  { value: 'value', label: 'The value' }, { value: 'previous', label: 'Change from the window before' }, { value: 'week', label: 'Change from a week ago' },
];
const DUR_OPTIONS: { value: DurUnit; label: string }[] = [{ value: 's', label: 'seconds' }, { value: 'm', label: 'minutes' }, { value: 'h', label: 'hours' }];
const DUR_WORDS: Record<DurUnit, string> = { s: 'second', m: 'minute', h: 'hour' };
const UNIT_TEXT: Partial<Record<Unit, string>> = { ratio: '%', usd: 'USD', ms: 'ms' };

// fix drops the float noise of a unit change: 0.07 * 100 is 7, not 7.000000000000001.
const fix = (n: number) => Number(n.toPrecision(12));
const compareOf = (spec: AlertSpec): Compare => (spec.compare === 'previous' || spec.compare === 'week' ? spec.compare : 'value');

// GO_UNITS are a Go duration's units in seconds.
const GO_UNITS: Record<string, number> = { ns: 1e-9, us: 1e-6, 'µs': 1e-6, 'μs': 1e-6, ms: 1e-3, s: 1, m: 60, h: 3600 };
const GO_PART = '(\\d+\\.?\\d*|\\.\\d+)(ns|us|µs|μs|ms|s|m|h)';
const GO_DURATION = new RegExp(`^(${GO_PART})+$`);

// seconds reads a Go duration ("90s", "10m", "1h30m", "1.5h") in seconds; undefined when it is not one.
export function seconds(d: string | undefined): number | undefined {
  if (d === '0') return 0;
  if (!d || !GO_DURATION.test(d)) return undefined;
  let total = 0;
  for (const [, n, u] of d.matchAll(new RegExp(GO_PART, 'g'))) total += Number(n) * GO_UNITS[u];
  return fix(total);
}

interface Amount { n: number | null; u: DurUnit }

// inUnits is a duration in the largest unit it is whole in: 1h30m is 90 minutes, 2h is 2 hours.
function inUnits(d: string | undefined): Amount {
  const s = seconds(d);
  if (s === undefined) return { n: null, u: 'm' };
  if (s > 0 && s % 3600 === 0) return { n: s / 3600, u: 'h' };
  if (s > 0 && s % 60 === 0) return { n: s / 60, u: 'm' };
  return { n: s, u: 's' };
}

const written = (a: Amount) => (a.n === null ? undefined : `${a.n}${a.u}`);

// durationWords is a duration in words, "90 minutes"; one that does not read stays as written.
export function durationWords(d: string): string {
  const a = inUnits(d);
  return a.n === null ? d : `${count(a.n)} ${DUR_WORDS[a.u]}${a.n === 1 ? '' : 's'}`;
}

// back is what picking a default writes for key: the stored value when it already meant the default,
// else nothing, so the key is removed. A spec that named the default keeps naming it.
function back<K extends keyof AlertSpec>(stored: AlertSpec | undefined, key: K, isDefault: (v: AlertSpec[K]) => boolean): AlertSpec[K] | undefined {
  return stored && Object.hasOwn(stored, key) && isDefault(stored[key]) ? stored[key] : undefined;
}

// measurePatch is what picking measure writes: the measure, and no by when the measure picked does not split by it,
// a pair the server refuses. A by the new measure splits by too stays.
function measurePatch(draft: AlertSpec, stored: AlertSpec | undefined, measure: string): Partial<AlertSpec> {
  if (!draft.by || !MEASURE_NAMES.includes(measure) || byOptions(measure).some((o) => o.value === draft.by)) return { measure };
  return { measure, by: back(stored, 'by', (v) => !v) };
}

// withValue is the condition with value set, or without one for an empty field.
function withValue(c: Condition | undefined, value: number | null): Condition {
  const { value: _old, ...rest } = c ?? ({ op: '>' } as Condition);
  return (value === null ? rest : { ...rest, value }) as Condition;
}

const hasValue = (c: Condition | undefined) => typeof c?.value === 'number' && Number.isFinite(c.value);

// channelsOf is the names of the settings' channels; undefined while the settings are not read.
function channelsOf(settings?: ApiObject[]): string[] | undefined {
  if (!settings) return undefined;
  const spec = settings.find((o) => o.name === 'project')?.spec as { observability?: { channels?: Record<string, unknown> } } | undefined;
  return Object.keys(spec?.observability?.channels ?? {});
}

// alertProblem is every problem that keeps a draft from review, in the form's order, so the person
// fixes them in one pass. channels and measures are checked only once their lists are read; the
// server checks them anyway.
export function alertProblem(d: AlertSpec, channels?: string[], measures?: string[]): Problem[] {
  const out: Problem[] = [];
  const add = (field: string, message: string) => out.push({ field, message });
  if (!d.measure) add('measure', 'Pick the number this alert watches.');
  else if (measures && !measures.includes(d.measure)) add('measure', `bobr has no measure named ${d.measure}. Pick one from the list.`);
  if (!d.condition || !(d.condition.op in OPS)) add('condition.op', 'Pick when it fires: above, at or above, below or at or below.');
  if (!hasValue(d.condition)) add('condition.value', 'Enter the number it fires at.');
  const w = seconds(d.window);
  if (w === undefined || w < 60 || w > 86_400) add('window', 'Enter a window from 1 minute to 24 hours.');
  if (d.for !== undefined && d.for !== '' && seconds(d.for) === undefined) add('for', 'Enter how long it must hold, or leave it empty.');
  if (d.min_calls !== undefined && !(Number.isInteger(d.min_calls) && d.min_calls >= 0)) add('min_calls', 'Enter a whole number of calls, 0 or more.');
  const missing = channels && (d.notify ?? []).find((n) => !channels.includes(n));
  if (missing) add('notify', `No channel named ${missing}. Add it on Notifications, under Channels, first.`);
  if (d.repeat !== undefined && d.repeat !== '' && seconds(d.repeat) === undefined) add('repeat', 'Enter how often to remind, or leave it empty.');
  return out;
}

// summary is the rule in one line: "error rate above 5.0% over 10 minutes for 2 minutes · tells ops".
export function summary(s: AlertSpec): string {
  const hold = s.for && seconds(s.for) ? ` for ${durationWords(s.for)}` : '';
  const tells = s.notify?.length ? ` · tells ${s.notify.join(', ')}` : ' · tells no one, shows here only';
  return `${ruleText(s)}${hold}${tells}`;
}

// liveSummary is summary for the form's top line, or what is missing while the rule is not whole.
function liveSummary(s: AlertSpec): string {
  if (!s.measure || !s.condition || !(s.condition.op in OPS) || !hasValue(s.condition) || seconds(s.window) === undefined) {
    return 'Pick a measure, a condition and a window to read the rule here.';
  }
  return summary(s);
}

// AlertEditor is the alert drawer: an ObjectEditor of kind alert, wide, with the form below and the chart
// of the last 24 hours under it, drawn from the draft. object is the stored alert; without it, name fixes a
// new alert's name, and with neither the drawer asks for one. With onDeleted, a stored alert can be deleted
// from the More menu.
export function AlertEditor({ object, name, onClose, onSaved, onDeleted }: {
  object?: ApiObject;
  name?: string;
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  const settings = useObjects('settings');
  const channels = useMemo(() => channelsOf(settings.data), [settings.data]);
  const problem = useCallback((d: AlertSpec) => alertProblem(d, channels, MEASURE_NAMES), [channels]);
  return (
    <ObjectEditor<AlertSpec> kind="alert" noun="alert" object={object} name={name} wide initial={INITIAL} nameHint={NAME_HINT} problem={problem}
      onClose={onClose}
      onSaved={(saved) => {
        onSaved(saved);
        onClose();
      }}
      onDeleted={onDeleted && (() => {
        onDeleted();
        onClose();
      })}>
      {(draft, set, ctx) => <AlertForm draft={draft} set={set} ctx={ctx} channels={channels} />}
    </ObjectEditor>
  );
}

function AlertForm({ draft, set, ctx, channels }: {
  draft: AlertSpec;
  set(next: AlertSpec): void;
  ctx: FormContext<AlertSpec>;
  channels?: string[];
}): ReactElement {
  const { stored, errorFor } = ctx;
  const picked = MEASURE_NAMES.includes(draft.measure ?? '');
  const unit = unitOf(draft.measure ?? '');
  const compare = compareOf(draft);
  const ratio = unit === 'ratio' && compare === 'value';
  const condition = draft.condition;
  const bys = useMemo(() => (picked ? byOptions(draft.measure) : []), [picked, draft.measure]);
  // The filter reaches the draft at each key, so closing asks before it is lost; the chart takes it once
  // the typing stops, or at once on Enter or on leaving the field, so it asks once per filter.
  const [chartWhere, setChartWhere] = useState(draft.where);
  useEffect(() => {
    if (draft.where === chartWhere) return;
    const t = setTimeout(() => setChartWhere(draft.where), FILTER_WAIT);
    return () => clearTimeout(t);
  }, [draft.where, chartWhere]);

  return (
    <div className="al-form-body">
      <p className="al-words al-live">{liveSummary(draft)}</p>
      <Section title="What to watch" hint="The number this alert checks, and which calls count.">
        <Field label="Measure" data-field="measure" error={errorFor('measure')}>
          <Combobox value={draft.measure || null} options={MEASURE_OPTIONS} placeholder="Pick a measure"
            onChange={(m) => set(patch(draft, measurePatch(draft, stored, m ?? '')))} />
        </Field>
        <Field label="Which calls" data-field="where" error={errorFor('where')}
          hint="In the filter language of Analytics, like operation:support.* status:error. Empty means every call.">
          <WhereInput value={draft.where} onChange={(where) => set(patch(draft, { where }))} onApply={() => setChartWhere(draft.where)} />
        </Field>
        <Field label="One line per" data-field="by" error={errorFor('by')}
          hint="Each value gets its own line and fires on its own, the top 50. Empty means one line for all calls.">
          <Combobox value={draft.by || null} options={bys} clearable allowCustom={!picked} placeholder="One line for all calls"
            emptyText={picked ? 'This measure has no values to split it by.' : 'Pick a measure first, or type a name.'}
            onChange={(by) => set(patch(draft, { by: by ?? back(stored, 'by', (v) => !v) }))} />
        </Field>
      </Section>

      <Section title="When it fires">
        <div className="field" data-field="compare">
          <span className="al-fl">Compare</span>
          <Segmented<Compare> label="Compare" className="al-seg al-cmp" value={compare} options={COMPARE_OPTIONS}
            onChange={(v) => set(patch(draft, { compare: v === 'value' ? back(stored, 'compare', (c) => !c) : v }))} />
          <div className="field-hint">The value itself, or how much it changed.</div>
        </div>
        <ConditionField condition={condition} opError={errorFor('condition.op')} valueError={errorFor('condition.value')}
          unit={compare === 'value' ? UNIT_TEXT[unit] : '% change'}
          shown={hasValue(condition) ? (ratio ? fix(condition.value * 100) : condition.value) : null}
          onOp={(op) => set(patch(draft, { condition: { ...(condition ?? {}), op } as Condition }))}
          onValue={(n) => set(patch(draft, { condition: withValue(condition, n === null ? null : ratio ? fix(n / 100) : n) }))} />
        <Field label="Over the last" data-field="window" error={errorFor('window')} hint="The calls of this window are counted, checked every minute.">
          <DurationField unitLabel="Over the last, unit" value={draft.window} onChange={(window) => set(patch(draft, { window: window ?? '' }))} />
        </Field>
        <Field label="For at least" data-field="for" error={errorFor('for')} hint="How long it must hold before it fires. Empty fires at once.">
          <DurationField unitLabel="For at least, unit" value={draft.for} placeholder="at once" onChange={(v) => set(patch(draft, { for: v }))} />
        </Field>
        <Field label="Only with at least" data-field="min_calls" error={errorFor('min_calls')}
          hint="With fewer calls in the window it decides nothing. 0 always decides.">
          <NumberField value={draft.min_calls ?? null} integer min={0} unit="calls" placeholder={`${MIN_CALLS} (default)`}
            onChange={(n) => set(patch(draft, { min_calls: n ?? undefined }))} />
        </Field>
      </Section>

      <Section title="Who to tell">
        <Notify value={draft.notify ?? []} channels={channels} error={errorFor('notify')}
          onChange={(v) => set(patch(draft, { notify: v.length ? v : back(stored, 'notify', (n) => !n?.length) }))} />
        <Field label="Remind every" data-field="repeat" error={errorFor('repeat')} hint="While it keeps firing. Empty sends one message.">
          <DurationField unitLabel="Remind every, unit" value={draft.repeat} placeholder="never" onChange={(v) => set(patch(draft, { repeat: v }))} />
        </Field>
        <div className="field" data-field="severity">
          <span className="al-fl">Severity</span>
          <Segmented<'warning' | 'critical'> label="Severity" className="al-seg" value={draft.severity === 'critical' ? 'critical' : 'warning'}
            options={[{ value: 'warning', label: 'Warning' }, { value: 'critical', label: 'Critical' }]}
            onChange={(v) => set(patch(draft, { severity: v === 'critical' ? v : back(stored, 'severity', (s) => !s || s === 'warning') }))} />
        </div>
      </Section>

      <Section title="Last 24 hours" hint={PREVIEW_HINT} className="al-preview">
        {draft.measure ? (
          <Chart name="" spec={{ ...draft, where: chartWhere, condition: condition ?? ({ op: '>' } as Condition) }}
            errorText={(m) => `The filter could not run: ${m}`} />
        ) : (
          <p className="al-chart al-msg">Pick a measure to see its chart.</p>
        )}
      </Section>
    </div>
  );
}

// WhereInput is the filter. Each key sends it to the draft, trimmed, and empty as undefined; the field
// shows it as typed, a space at the end too. onApply is leaving the field or pressing Enter.
function WhereInput({ value, onChange, onApply, ...rest }: {
  value?: string;
  onChange(v: string | undefined): void;
  onApply(): void;
} & Omit<HTMLAttributes<HTMLInputElement>, 'onChange'>) {
  const [text, setText] = useState(value ?? '');
  // What this field last wrote shows as it was typed; a filter set elsewhere (a loaded version) is read again.
  const shown = (text.trim() || undefined) === (value || undefined) ? text : value ?? '';
  return (
    <input {...rest} className="input mono" value={shown} maxLength={2048} spellCheck={false} autoComplete="off" placeholder="every call"
      onChange={(e) => {
        setText(e.target.value);
        onChange(e.target.value.trim() || undefined);
      }}
      onBlur={onApply}
      onKeyDown={(e) => {
        if (e.key !== 'Enter') return;
        e.preventDefault();
        onApply();
      }} />
  );
}

// ConditionField is when the alert fires: the comparison and the number, in the measure's unit. A
// ratio shows as a percent and a change as a percent change. Each control's wrapper carries its full
// path, condition.op and condition.value, so a problem focuses the control it is about.
function ConditionField({ condition, shown, unit, opError, valueError, onOp, onValue }: {
  condition?: Condition;
  shown: number | null;
  unit?: string;
  opError?: string;
  valueError?: string;
  onOp(op: Condition['op']): void;
  onValue(n: number | null): void;
}) {
  const id = useId();
  const errors = [opError, valueError].filter(Boolean);
  const described = errors.length ? `${id}-e` : undefined;
  return (
    <div className="field" data-field="condition" role="group" aria-labelledby={`${id}-l`}>
      <span className="al-fl" id={`${id}-l`}>Fires when it is</span>
      <div className="al-cond">
        <div className="al-op" data-field="condition.op">
          <Select<Condition['op']> aria-label="Comparison" value={condition?.op ?? ''} options={OP_OPTIONS} placeholder="Pick one" onChange={onOp}
            aria-describedby={opError ? described : undefined} aria-invalid={opError ? true : undefined} />
        </div>
        <div className="al-val" data-field="condition.value">
          <NumberField aria-label="Value" value={shown} unit={unit} aria-describedby={valueError ? described : undefined}
            aria-invalid={valueError ? true : undefined} onChange={onValue} />
        </div>
      </div>
      {described && <div id={described} className="field-err">{errors.join(' ')}</div>}
    </div>
  );
}

// DurationField is a duration as a number and a unit. It reads a Go duration and shows it in the
// largest unit it is whole in (1h30m is 90 minutes); it writes <n>s, <n>m or <n>h, and an empty
// number as undefined. The unit picked stays while the number is empty.
function DurationField({ value, onChange, placeholder, unitLabel, ...rest }: {
  value?: string;
  onChange(v: string | undefined): void;
  placeholder?: string;
  unitLabel: string;
} & Rest) {
  const [mine, setMine] = useState<Amount>(() => inUnits(value));
  // What this field last wrote shows as it was typed; anything else (the stored spec, a loaded version) is read again.
  const shown = written(mine) === (value || undefined) ? mine : inUnits(value);
  const put = (next: Amount) => {
    setMine(next);
    onChange(written(next));
  };
  return (
    <div className="al-dur">
      <NumberField {...rest} value={shown.n} integer min={0} placeholder={placeholder} onChange={(n) => put({ n, u: shown.u })} />
      <Select<DurUnit> aria-label={unitLabel} value={shown.u} options={DUR_OPTIONS} onChange={(u) => put({ n: shown.n, u })} />
    </div>
  );
}

// Notify picks the channels. With none in the settings, it says the alert still fires and shows here, and where an admin adds channels.
function Notify({ value, channels, error, onChange }: { value: string[]; channels?: string[]; error?: string; onChange(v: string[]): void }) {
  const id = useId();
  const none = channels !== undefined && channels.length === 0;
  return (
    <div className="field" data-field="notify">
      <label htmlFor={id}>Notify</label>
      <ChannelsPicker id={id} aria-describedby={`${id}-n${none ? ` ${id}-x` : ''}`} aria-invalid={error ? true : undefined} value={value}
        onChange={onChange} />
      {error ? (
        <div className="field-err" id={`${id}-n`}>{error}</div>
      ) : (
        <div className="field-hint" id={`${id}-n`}>Channels get a message when it fires and when it is back to normal.</div>
      )}
      {none && (
        <div className="field-hint" id={`${id}-x`}>
          This project has no channels yet. Without one, the alert still fires and shows on this page. An admin adds channels on
          Notifications, under Channels.
        </div>
      )}
    </div>
  );
}
