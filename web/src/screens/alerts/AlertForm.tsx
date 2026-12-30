// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The alert form, drawn inside ObjectEditor by AlertEditor, on the sheet: the metric (five in a switch, every other
// measure under More), the rule as a sentence with its fields in it and read back under it, the scope (the whole
// project, one operation or a filter) and who is told, with a test of the picked channels for an admin. The sheet's
// preview holds the draft's chart of the last 24 hours. Every change goes through patch, so the fields the peek
// sets (muted_until, mute_reason, disabled) and any the form does not show are kept. The measures and the values a
// measure splits by are the app's own lists, the ones the dashboards offer; the channels come from the settings.
import { type CSSProperties, type HTMLAttributes, type ReactElement, useCallback, useEffect, useId, useMemo, useState } from 'react';
import { api } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { asReview, code, describeChange } from '../../lib/describeChange';
import { count } from '../../lib/format';
import { patch, useObjects } from '../../lib/objects';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { Combobox, type Option } from '../../ui/Combobox';
import { NumberField, Section, Select } from '../../ui/form';
import { type FormContext, type Problem } from '../../ui/formContext';
import { Button, Field, Icon, Segmented } from '../../ui/kit';
import { ObjectEditor } from '../../ui/ObjectEditor';
import { ChannelsPicker, OperationPicker } from '../../ui/pickers';
import { RadioCards } from '../../ui/RadioCards';
import { BYS, MEASURES } from '../analytics/analytics';
import { type ChannelTest, messageOf, testAnswer } from '../observability/observability';
import { bysOf, TRACE_MEASURES } from '../traces/list';
import { Preview } from './AlertChart';
import { type AlertSpec, countWords, measureTitle, MIN_CALLS, minutesOf, OVER, scopeOne, seconds, sentence, type Unit, unitOf } from './alerts';
import type { AlertTemplate } from './templates';
import './alert-form.css';

type Condition = AlertSpec['condition'];
type Compare = 'value' | 'previous' | 'week';
type DurUnit = 's' | 'm' | 'h';
type WinUnit = 'm' | 'h';
type Rest = Omit<HTMLAttributes<HTMLDivElement>, 'onChange' | 'placeholder'>;
type Scope = 'all' | 'operation' | 'filter';
type Tell = 'inbox' | 'channels';

// A new alert from no template reads "Error rate is over 5.0% in the last 10 minutes".
const INITIAL: AlertSpec = { measure: 'error_rate', window: '10m', condition: { op: '>', value: 0.05 } };
// MEASURE_OPTIONS are the measures an alert may watch: the calls measures, then the trace and span ones.
const MEASURE_OPTIONS: Option[] = [
  ...MEASURES.map((m) => ({ value: m.name, label: m.label, group: 'Calls' })),
  ...TRACE_MEASURES.map((m) => ({ value: m.name, label: m.label, group: 'Traces' })),
];
const MEASURE_NAMES = MEASURE_OPTIONS.map((o) => o.value);
// byOptions is what a measure splits by: a trace or span measure the dimensions of its grain, a calls measure the ledger's.
const byOptions = (measure: string): Option[] => (bysOf(measure) ?? BYS).map((b) => ({ value: b.name, label: b.label }));
const NAME_HINT = 'Lowercase letters, digits, dot, dash and underscore. Like checkout-errors.';
// FILTER_WAIT is how long the chart waits after the last key in the filter before it asks again.
const FILTER_WAIT = 500;

const OP_OPTIONS = Object.entries(OVER).map(([value, label]) => ({ value: value as Condition['op'], label }));
// FIVE are the metrics of the switch; every other measure is under More.
const FIVE: { value: string; label: string }[] = [
  { value: 'error_rate', label: 'Error rate' }, { value: 'cost_usd', label: 'Cost' }, { value: 'latency_p95_ms', label: 'Latency p95' },
  { value: 'calls', label: 'Calls' }, { value: 'fallback_rate', label: 'Fallback rate' },
];
const MORE = 'more';
// More ends in a chevron: it opens the list of every measure under the switch.
const METRIC_OPTIONS = [...FIVE, { value: MORE, label: <>More<Icon name="chev" size={12} /></> }];
const isFive = (measure: string | undefined) => FIVE.some((f) => f.value === measure);
// oneOperation is the operation a filter names when it names one and nothing else: what the scope "One operation"
// writes, and what the list's Scope column shows as that operation's tag (scopeOne).
const oneOperation = (where: string | undefined): string | undefined => {
  const one = scopeOne(where);
  return one?.kind === 'operation' ? one.name : undefined;
};
const scopeOf = (where: string | undefined): Scope => (!where ? 'all' : oneOperation(where) !== undefined ? 'operation' : 'filter');
const COMPARE_OPTIONS: { value: Compare; label: string }[] = [
  { value: 'value', label: 'The value' }, { value: 'previous', label: 'Change from the window before' }, { value: 'week', label: 'Change from a week ago' },
];
const DUR_OPTIONS: { value: DurUnit; label: string }[] = [{ value: 's', label: 'seconds' }, { value: 'm', label: 'minutes' }, { value: 'h', label: 'hours' }];
const DUR_WORDS: Record<DurUnit, string> = { s: 'second', m: 'minute', h: 'hour' };
// The window is minutes or hours: it runs from 1 minute to 24 hours. In the sentence its unit is the short word the
// app writes a time with ("3 min ago", "2 h ago"), so the rule stays on one line beside the preview; the line that
// reads the rule back under it says the unit whole, and so does the select's tooltip.
const WIN_OPTIONS: { value: WinUnit; label: string }[] = [{ value: 'm', label: 'min' }, { value: 'h', label: 'h' }];
const WIN_WORDS: Record<WinUnit, string> = { m: 'minutes', h: 'hours' };
// How wide the unit's select is, in letters (asWide): a letter more than the word has, as "m" is a wide one.
const WIN_WIDE: Record<WinUnit, string> = { m: 'min ', h: 'h ' };
// The unit after the number. An amount has none: its "$" is before the number (NumberField's prefix).
const UNIT_TEXT: Partial<Record<Unit, string>> = { ratio: '%', ms: 'ms' };
// A value and its unit stay on one line where the rule is read back: "10 minutes" and "5.0 s" never break in two.
const UNITS = /(\d) (?=(?:ms|s|min|h|seconds?|minutes?|hours?)(?![\w]))/g;
const tied = (text: string) => text.replace(UNITS, '$1\u00a0');

// fix drops the float noise of a unit change: 0.07 * 100 is 7, not 7.000000000000001.
const fix = (n: number) => Number(n.toPrecision(12));
const compareOf = (spec: AlertSpec): Compare => (spec.compare === 'previous' || spec.compare === 'week' ? spec.compare : 'value');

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

interface Span { n: number | null; u: WinUnit }

// spanOf is a window as its field shows it, in the unit it is written in: whole hours written as hours ("2h") are
// hours, anything else is minutes ("60m" is 60, "1h30m" is 90), as the sentence reads it (lastWords).
function spanOf(w: string | undefined): Span {
  if (w && /^\d+h$/.test(w)) return { n: Number(w.slice(0, -1)), u: 'h' };
  return { n: minutesOf(w) ?? null, u: 'm' };
}

// An empty window is written as '', which the form's check then asks for.
const spanText = (a: Span) => (a.n === null ? '' : `${a.n}${a.u}`);

// measureLabel is a measure as the form names it: the label its list shows, "Cost" for cost_usd.
const measureLabel = (name: string): string | undefined => MEASURE_OPTIONS.find((o) => o.value === name)?.label;

// reviewLines is the change as the review says it: describeChange's sentences, with the measure by the name the
// form gives it ("Sets the measure to Cost.") in place of its identifier. A measure the form has no name for stays
// as it is written.
export function reviewLines(before: AlertSpec | undefined, after: AlertSpec): string[] {
  const named = (line: string, measure: string | undefined) => {
    const label = measure ? measureLabel(measure) : undefined;
    return label ? line.replace(code(measure!), label) : line;
  };
  return asReview(describeChange('alert', before ?? null, after)).map((line) => (line.includes(' the measure ') ? named(named(line, after.measure), before?.measure) : line));
}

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
  if (!d.condition || !(d.condition.op in OVER)) add('condition.op', 'Pick how it compares: over, at or over, under or at or under.');
  if (!hasValue(d.condition)) add('condition.value', 'Enter the number it fires at.');
  const w = seconds(d.window);
  if (w === undefined || w < 60 || w > 86_400) add('window', 'Enter a window from 1 minute to 24 hours.');
  if (d.for !== undefined && d.for !== '' && seconds(d.for) === undefined) add('for', 'Enter how long it must hold, or leave it empty.');
  // The minimum counts what the measure is of: calls, or the traces or the spans of a measure of theirs.
  if (d.min_calls !== undefined && !(Number.isInteger(d.min_calls) && d.min_calls >= 0)) add('min_calls', `Enter a whole number of ${countWords(d.measure ?? '')}, 0 or more.`);
  const missing = channels && (d.notify ?? []).find((n) => !channels.includes(n));
  if (missing) add('notify', `No channel named ${missing}. Add it on Notifications, under Channels, first.`);
  if (d.repeat !== undefined && d.repeat !== '' && seconds(d.repeat) === undefined) add('repeat', 'Enter how often to remind, or leave it empty.');
  return out;
}

// whole says the draft holds all a rule needs to be read back, and a new alert all it needs to be reviewed: a
// metric, a comparison, a number and a window that reads.
const whole = (s: AlertSpec) => Boolean(s.measure) && s.condition !== undefined && s.condition.op in OVER && hasValue(s.condition) && seconds(s.window) !== undefined;

// ReadBack is the rule as the form has it, in one line: the sentence in bold, how long it must hold, which calls
// count (the box always names the scope: one operation, a filter's calls, or the whole project), what it splits by,
// and how often it is checked. While the rule is not whole it says what is missing. fired is how often the rule
// would have fired, as the preview's heading says it: a phone draws the preview under the whole form, so there the
// box says it too, on a line of its own, and a person sees it while they set the number.
function ReadBack({ s, fired }: { s: AlertSpec; fired?: string }) {
  if (!whole(s)) return <p className="al-live">Pick a metric, a comparison, a number and a window to read the rule here.</p>;
  const hold = s.for && seconds(s.for) ? `, for at least ${durationWords(s.for)}` : '';
  const operation = oneOperation(s.where);
  const scope = operation ? `, for the operation ${operation}` : s.where ? `, for the calls that match ${s.where}` : ', across the whole project';
  const each = s.by ? `, for each ${s.by.replace(/_/g, ' ')}` : '';
  return (
    <p className="al-live">
      <b>{tied(sentence(s))}</b>{tied(hold)}{scope}{each}. Checked every minute.
      {fired && <span className="al-live-f">{fired} in the last 24 hours.</span>}
    </p>
  );
}

// AlertEditor is the alert's sheet: an ObjectEditor of kind alert with the form at the left and the draft's chart
// of the last 24 hours in the preview. object is the stored alert; without it a new alert starts from template's
// rule and name, or from an error rate rule with no name, and name fixes its name. A new alert is reviewed once
// its name is typed and its rule is whole (ready). With onDeleted, a stored alert can be deleted from the More menu.
export function AlertEditor({ object, name, template, onClose, onSaved, onDeleted }: {
  object?: ApiObject;
  name?: string;
  template?: AlertTemplate;
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  const settings = useObjects('settings');
  const channels = useMemo(() => channelsOf(settings.data), [settings.data]);
  const problem = useCallback((d: AlertSpec) => alertProblem(d, channels, MEASURE_NAMES), [channels]);
  const initial = template?.spec ?? INITIAL;
  // The filter the preview's chart asks with. The form sets it once the typing stops, or at once on Enter and on
  // leaving the field, so the chart asks once per filter.
  const [chartWhere, setChartWhere] = useState<string | undefined>(() => (object ? (object.spec as unknown as AlertSpec).where : initial.where));
  // How often the draft would have fired, as the preview read it from its chart: the form says it under the rule
  // on a phone, where the preview is under the whole form.
  const [fired, setFired] = useState<string>();
  // The preview is a component, as the editor calls preview while it draws and a hook may not run there.
  return (
    <ObjectEditor<AlertSpec> kind="alert" noun="alert" object={object} name={name} wide initial={initial} suggestedName={template?.name}
      sub={template && `From the template ${template.title}`} nameHint={NAME_HINT} problem={problem} ready={whole} describe={reviewLines}
      preview={(draft) => <Preview spec={draft} where={chartWhere} onFired={setFired} />}
      onClose={onClose}
      onSaved={(saved) => {
        onSaved(saved);
        onClose();
      }}
      onDeleted={onDeleted && (() => {
        onDeleted();
        onClose();
      })}>
      {(draft, set, ctx) => <AlertForm draft={draft} set={set} ctx={ctx} channels={channels} chartWhere={chartWhere} onChartWhere={setChartWhere} fired={fired} />}
    </ObjectEditor>
  );
}

function AlertForm({ draft, set, ctx, channels, chartWhere, onChartWhere, fired }: {
  draft: AlertSpec;
  set(next: AlertSpec): void;
  ctx: FormContext<AlertSpec>;
  channels?: string[];
  chartWhere?: string;
  onChartWhere(where: string | undefined): void;
  fired?: string;
}): ReactElement {
  const { stored, errorFor } = ctx;
  const phone = usePhone();
  const picked = MEASURE_NAMES.includes(draft.measure ?? '');
  const compare = compareOf(draft);
  const things = countWords(draft.measure ?? '');
  const bys = useMemo(() => (picked ? byOptions(draft.measure) : []), [picked, draft.measure]);
  // More is on from the start for a measure the switch does not hold, and stays on until one of the five is picked.
  const [more, setMore] = useState(() => !isFive(draft.measure));
  // The scope follows the filter when there is one; without one it is the card the person picked last.
  const [scope, setScope] = useState<Scope>(() => scopeOf(draft.where));
  const kind: Scope = draft.where ? (scope === 'filter' ? 'filter' : scopeOf(draft.where)) : scope;
  const noWhere = () => back(stored, 'where', (v) => !v);
  // The filter reaches the draft at each key, so closing asks before it is lost; the chart takes it once the
  // typing stops, or at once on Enter or on leaving the field.
  useEffect(() => {
    if (draft.where === chartWhere) return;
    const t = setTimeout(() => onChartWhere(draft.where), FILTER_WAIT);
    return () => clearTimeout(t);
  }, [draft.where, chartWhere, onChartWhere]);

  return (
    <div className="al-form-body">
      <Section title="Metric" hint="What the alert measures.">
        <Segmented<string> label="Metric" className="al-metric" value={more ? MORE : draft.measure} options={METRIC_OPTIONS}
          onChange={(v) => {
            setMore(v === MORE);
            if (v !== MORE) set(patch(draft, measurePatch(draft, stored, v)));
          }} />
        {more && (
          <Field label="Measure" data-field="measure" error={errorFor('measure')}>
            <Combobox value={draft.measure || null} options={MEASURE_OPTIONS} placeholder="Pick a measure"
              onChange={(m) => set(patch(draft, measurePatch(draft, stored, m ?? '')))} />
          </Field>
        )}
      </Section>

      <Section title="Rule" hint="The alert fires when this sentence is true, and clears when it stops being true.">
        <RuleSentence draft={draft} set={set} compare={compare} errorFor={errorFor} />
        <ReadBack s={draft} fired={phone ? fired : undefined} />
        {/* One line: the three choices are too long for a switch beside the preview. */}
        <Field label="Compare" data-field="compare" hint="The value itself, or how much it changed.">
          <Select<Compare> value={compare} options={COMPARE_OPTIONS}
            onChange={(v) => set(patch(draft, { compare: v === 'value' ? back(stored, 'compare', (c) => !c) : v }))} />
        </Field>
        <Field label="For at least" data-field="for" error={errorFor('for')} hint="How long it must hold before it fires. Empty fires at once.">
          <DurationField unitLabel="For at least, unit" value={draft.for} placeholder="at once" onChange={(v) => set(patch(draft, { for: v }))} />
        </Field>
        {/* The minimum counts what the measure is of, and says so: calls, or the traces or the spans of a measure of theirs. */}
        <Field label="Only with at least" data-field="min_calls" error={errorFor('min_calls')}
          hint={`With fewer ${things} in the window it decides nothing. 0 always decides.`}>
          <NumberField value={draft.min_calls ?? null} integer min={0} unit={things} placeholder={`${MIN_CALLS} (default)`}
            onChange={(n) => set(patch(draft, { min_calls: n ?? undefined }))} />
        </Field>
      </Section>

      <Section title="Scope" hint="Which calls count toward the rule.">
        <RadioCards<Scope> label="Scope" value={kind}
          onChange={(v) => {
            setScope(v);
            // The whole project has no filter, and a filter that is not one operation's is not carried into that card.
            if (v === 'all' || (v === 'operation' && scopeOf(draft.where) !== 'operation')) set(patch(draft, { where: noWhere() }));
          }}
          options={[
            { value: 'all', title: 'The whole project', hint: 'Every call counts.' },
            {
              value: 'operation', title: 'One operation', hint: 'Only its calls count.',
              body: (
                <Field label="Operation" data-field="where" error={errorFor('where')}>
                  <OperationPicker value={oneOperation(draft.where) ?? null} placeholder="Pick an operation"
                    onChange={(name) => set(patch(draft, { where: name ? `operation:${name}` : noWhere() }))} />
                </Field>
              ),
            },
            {
              value: 'filter', title: 'A filter', hint: 'The calls a filter matches.',
              body: (
                <Field label="Which calls" data-field="where" error={errorFor('where')}
                  hint="The filter Calls and Dashboards use, like operation:support.* status:error.">
                  <WhereInput value={draft.where} onChange={(where) => set(patch(draft, { where }))} onApply={() => onChartWhere(draft.where)} />
                </Field>
              ),
            },
          ]} />
        <Field label="One line per" data-field="by" error={errorFor('by')}
          hint="Each value gets its own line and fires on its own, the top 50. Empty means one line for all calls.">
          <Combobox value={draft.by || null} options={bys} clearable allowCustom={!picked} placeholder="One line for all calls"
            emptyText={picked ? 'This measure has no values to split it by.' : 'Pick a measure first, or type a name.'}
            onChange={(by) => set(patch(draft, { by: by ?? back(stored, 'by', (v) => !v) }))} />
        </Field>
      </Section>

      <Section title="Notify" hint="Where the notice goes when the alert fires and when it clears.">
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

// RuleSentence is the rule as a sentence with its fields in it: "Cost is [over] [$ 5] in [2] [h]", and for a change
// "Cost change is [over] [50 %] in [2] [h]". A ratio shows as a percent and a change as a percent change; the
// window is a number and its unit, minutes or hours, and is written as <n>m or <n>h.
// Its words are short enough for one line beside the preview at 1280px, for the five metrics of the switch and with
// room for another font: the window's unit is "min" or "h", and only "in" stands before the window. That the
// window is the last one, and what a change is against (the window before, or the same window a week ago, the
// Compare field's choice), is said whole by the line that reads the rule back under the sentence.
// Each control's wrapper carries its path (condition.op, condition.value, window), so a problem focuses the control
// it is about; the condition's message and the window's each sit in their own wrapper, on a line under the sentence.
// The sentence is one line beside the preview where its words allow: a select is as wide as the choice it shows
// (asWide), the value's field as wide as its unit needs (data-unit), and the window's number and unit are one
// joined field. The words before a field stay on its line when a longer sentence wraps.
function RuleSentence({ draft, set, compare, errorFor }: {
  draft: AlertSpec;
  set(next: AlertSpec): void;
  compare: Compare;
  errorFor(field: string): string | undefined;
}) {
  const id = useId();
  const unit = unitOf(draft.measure ?? '');
  const ratio = unit === 'ratio' && compare === 'value';
  const condition = draft.condition;
  const title = draft.measure ? measureTitle(draft.measure) : 'The metric';
  const lead = compare === 'value' ? `${title} ${title.endsWith('s') ? 'are' : 'is'}` : `${title} change is`;
  const tail = 'in';
  const opError = errorFor('condition.op');
  const valueError = errorFor('condition.value');
  const windowError = errorFor('window');
  const condErrors = [opError, valueError].filter(Boolean);
  return (
    <div className="field" role="group" aria-label="Rule">
      <div className="al-sent">
        <div className="al-cond" data-field="condition">
          <span className="al-grp">
            <span className="al-sent-w">{lead}</span>
            <span className="al-op" data-field="condition.op">
              <Select<Condition['op']> aria-label="Comparison" value={condition?.op ?? ''} options={OP_OPTIONS} placeholder="Pick one"
                style={asWide(condition?.op ? OVER[condition.op] ?? condition.op : 'Pick one')}
                aria-describedby={opError ? `${id}-c` : undefined} aria-invalid={opError ? true : undefined}
                onChange={(op) => set(patch(draft, { condition: { ...(condition ?? {}), op } as Condition }))} />
            </span>
          </span>
          <div className="al-val" data-field="condition.value" data-unit={compare !== 'value' ? 'change' : unit}>
            <NumberField aria-label="Value" prefix={compare === 'value' && unit === 'usd' ? '$' : undefined}
              unit={compare === 'value' ? UNIT_TEXT[unit] : '%'}
              value={hasValue(condition) ? (ratio ? fix(condition.value * 100) : condition.value) : null}
              aria-describedby={valueError ? `${id}-c` : undefined} aria-invalid={valueError ? true : undefined}
              onChange={(n) => set(patch(draft, { condition: withValue(condition, n === null ? null : ratio ? fix(n / 100) : n) }))} />
          </div>
          {condErrors.length > 0 && <div id={`${id}-c`} className="field-err al-sent-e">{condErrors.join(' ')}</div>}
        </div>
        <div className="al-win" data-field="window">
          <span className="al-grp">
            <span className="al-sent-w">{tail}</span>
            <WindowField value={draft.window} describedBy={windowError ? `${id}-w` : undefined} invalid={Boolean(windowError)}
              onChange={(window) => set(patch(draft, { window }))} />
          </span>
          {windowError && <div id={`${id}-w`} className="field-err al-sent-e">{windowError}</div>}
        </div>
      </div>
    </div>
  );
}

// asWide tells a select in the sentence how many letters its choice has, and the sheet makes it that wide with
// the chevron's room (alert-form.css): a short choice ("over") leaves the line to the rest. A native select is
// otherwise as wide as its longest option, which it stays on a phone, where the sentence wraps anyway.
const asWide = (words: string) => ({ '--al-w': words.length }) as CSSProperties;

// WindowField is the rule's window as a number and its unit, minutes or hours. It shows the window in the unit it
// is written in (spanOf) and writes <n>m or <n>h, and '' for an empty number. The unit picked stays while the
// number is empty.
function WindowField({ value, onChange, describedBy, invalid }: { value?: string; onChange(v: string): void; describedBy?: string; invalid: boolean }) {
  const [mine, setMine] = useState<Span>(() => spanOf(value));
  // What this field last wrote shows as it was typed; anything else (the stored spec, a loaded version) is read again.
  const shown = spanText(mine) === (value ?? '') ? mine : spanOf(value);
  const put = (next: Span) => {
    setMine(next);
    onChange(spanText(next));
  };
  // One field in two parts: the number, and its unit joined to it.
  return (
    <span className="al-span">
      <NumberField aria-label="Over the last" min={0} value={shown.n} aria-describedby={describedBy} aria-invalid={invalid ? true : undefined}
        onChange={(n) => put({ n, u: shown.u })} />
      <Select<WinUnit> aria-label="Over the last, unit" title={WIN_WORDS[shown.u]} value={shown.u} options={WIN_OPTIONS} style={asWide(WIN_WIDE[shown.u])}
        onChange={(u) => put({ n: shown.n, u })} />
    </span>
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

// Notify is who is told: the Inbox alone, or the Inbox and the channels picked. An alert that names channels opens
// on that card. With no channel in the settings it says the alert still fires and shows, and where an admin adds one.
function Notify({ value, channels, error, onChange }: { value: string[]; channels?: string[]; error?: string; onChange(v: string[]): void }) {
  const id = useId();
  const [picked, setPicked] = useState<Tell>(value.length ? 'channels' : 'inbox');
  const kind: Tell = value.length ? 'channels' : picked;
  const none = channels !== undefined && channels.length === 0;
  return (
    <div className="al-tell" data-field="notify">
      <RadioCards<Tell> label="Notify" value={kind}
        onChange={(v) => {
          setPicked(v);
          if (v === 'inbox' && value.length) onChange([]);
        }}
        options={[
          { value: 'inbox', title: 'Inbox only', hint: 'The alert shows in the Inbox. Nothing is sent.' },
          {
            value: 'channels', title: 'Channels', hint: 'The Inbox, and the channels you pick.',
            body: (
              <div className="field">
                <label htmlFor={id}>Channels</label>
                <ChannelsPicker id={id} aria-describedby={`${id}-n`} aria-invalid={error ? true : undefined} value={value} onChange={onChange} />
                {error ? (
                  <div className="field-err" id={`${id}-n`}>{error}</div>
                ) : (
                  <div className="field-hint" id={`${id}-n`}>
                    Each gets a message when it fires and when it is back to normal. Channels are set in Settings, Notifications.
                  </div>
                )}
              </div>
            ),
          },
        ]} />
      {/* Keyed by the channels: an answer is about the channels as they were picked then. */}
      <SendTest key={value.join(' ')} names={value} />
      {none && (
        <div className="field-hint">
          This project has no channels yet. Without one, the alert still fires and shows on this page. An admin adds channels on
          Notifications, under Channels.
        </div>
      )}
    </div>
  );
}

// SendTest sends one test notice to each picked channel, one after the other, and says what each answered, under
// the button. Only an admin may: the route is the settings' own. A name the settings do not hold answers that it
// does not exist.
function SendTest({ names }: { names: string[] }) {
  const admin = can(useSession(), 'admin');
  const [busy, setBusy] = useState(false);
  const [lines, setLines] = useState<{ name: string; ok: boolean; text: string }[]>([]);
  async function run() {
    setBusy(true);
    setLines([]);
    for (const name of names) {
      let answer: { ok: boolean; text: string };
      try {
        answer = testAnswer(await api.send<ChannelTest>('POST', `/admin/v1/channels/${encodeURIComponent(name)}/test`));
      } catch (e) {
        answer = { ok: false, text: messageOf(e) };
      }
      setLines((l) => [...l, { name, ...answer }]);
    }
    setBusy(false);
  }
  if (!admin || !names.length) return null;
  return (
    <div className="al-test">
      <Button icon="send" disabled={busy} onClick={() => void run()}>Send a test</Button>
      <span className="field-hint">Sends a sample notice to {names.join(', ')} now.</span>
      {lines.length > 0 && (
        <ul className="al-test-l" aria-label="Test results">
          {lines.map((l) => (
            <li key={l.name}><span role="status" className={l.ok ? undefined : 'al-test-bad'}>{l.name}: {l.text}</span></li>
          ))}
        </ul>
      )}
    </div>
  );
}
