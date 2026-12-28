// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budget form, drawn inside ObjectEditor by BudgetEditor (at the end of this file): what a budget
// counts, its limit and own limits, its window, its alerts, what it does when spent, its exemptions and
// its note; and InWords, the budget in words that the editor draws above it.
// Every change goes through patch, so a field the form does not show is kept. A default the person
// picks (Dollars, Every month, UTC, alerts at 80%) is written only when the stored spec holds that key
// (unlessDefault). Each field's wrapper carries data-field, so the editor can mark, scroll to and focus
// the field a problem names (budgetProblem, and useFormProblem for state the draft does not hold).
import { type KeyboardEvent, type ReactElement, useEffect, useId, useMemo, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import type { ApiObject } from '../../api/types';
import { patch, specKey, unlessDefault, useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { MultiSelect, Combobox, type Option } from '../../ui/Combobox';
import { DateField } from '../../ui/DateField';
import { NumberField, RowList, Section, Select, Switch, TextArea } from '../../ui/form';
import { Button, ErrorState, Field, Icon, IconButton, Segmented } from '../../ui/kit';
import { type FormContext, useFormProblem } from '../../ui/formContext';
import { ObjectEditor } from '../../ui/ObjectEditor';
import { Sheet } from '../../ui/Sheet';
import {
  ChannelsPicker, GroupPicker, type MultiPickerProps, ModelPicker, ModelsPicker, OperationPicker, OperationsPicker, TenantPicker, TenantsPicker,
  VendorPicker, VendorsPicker,
} from '../../ui/pickers';
import { PlaceTitle } from '../registry/placeTitle';
import { TemplateStart } from '../registry/TemplateStart';
import {
  amount, type Badge, badge, type BudgetExemption, type BudgetMetric, type BudgetScope, type BudgetSpec, budgetProblem, dayKeyIn, exemptState,
  holdsExemption, inWords, PAYER_WORDS, recountWhy, SCOPE_ORDER, sameExemption, sameMoment, setWhenSpent, share, soFar, switchAllowed, unit,
  zoneMidnight,
} from './budgets';
import { BUDGET_TEMPLATES, type BudgetTemplate } from './budgetTemplates';
import './budget-form.css';
import { ReviewPreview } from './Preview';

type ScopeField = keyof BudgetScope;
type Dim = NonNullable<BudgetSpec['split_by']>[number];
type Window = NonNullable<BudgetSpec['window']>;

const FIELD_LABEL: Record<ScopeField, string> = {
  operation: 'Operation', group: 'Group', model: 'Model', vendor: 'Vendor', tenant: 'Tenant', caller: 'Caller', payer: 'Paid with',
};
const PLURAL: Record<ScopeField, string> = {
  operation: 'operations', group: 'groups', model: 'models', vendor: 'vendors', tenant: 'tenants', caller: 'callers', payer: 'payers',
};
const DIMS: Dim[] = ['operation', 'group', 'model', 'vendor', 'tenant'];
const MAX_SPLIT = 2;
const MAX_ALERTS = 5;
const MAX_OWN = 1000;
// RECOUNTS ends the hint of a section whose fields start a recount when changed, a plain sentence as the rest of
// the hint is. The review says what a recount does (notice), once the change is made.
const RECOUNTS = ' A change here recounts the window.';
const OPTIONAL = <span className="bud-opt">optional</span>;
const DEFAULT_ALERTS = [0.8];
const MAX_EXEMPT = 20;
const MAX_EXEMPT_MODELS = 50;
const MAX_FORMER = 1000;
const DAY = 86_400_000;
// RENAMED are the scope fields a rename leaves a former name in: the keys of former_names.
const RENAMED: ScopeField[] = ['operation', 'group', 'model', 'vendor', 'caller'];

// SPENT are the choices of When it is spent, each with its line.
const SPENT: { value: Badge; title: string; line: string }[] = [
  { value: 'observe', title: 'Watch only', line: 'Counts and alerts. Never changes a call.' },
  { value: 'soft', title: 'Reroute', line: 'Moves calls to the next vendor of their route. With none left, lets them through and alerts.' },
  { value: 'hard', title: 'Block', line: 'Refuses calls until the window starts over.' },
];
type Fail = 'open' | 'closed';

const METRIC_UNIT: Record<BudgetMetric, string> = { usd: 'USD', tokens: 'tokens', calls: 'calls' };
const WINDOW_UNIT: Record<Window, string> = { day: 'a day', week: 'a week', month: 'a month', total: 'in total' };
const WINDOW_HINT: Record<Window, string> = {
  day: 'Starts over at 00:00 every day.',
  week: 'Starts over at 00:00 every Monday.',
  month: 'Starts over at 00:00 on the 1st of every month.',
  total: 'Never starts over: it counts from the start date until you change it.',
};
const cap = (s: string) => s[0].toUpperCase() + s.slice(1);
const PAYERS: Option[] = ['operator', 'tenant'].map((value) => ({ value, label: cap(PAYER_WORDS[value]) }));

// zones are the time zones the browser knows, UTC first.
function zones(): Option[] {
  let all: string[] = [];
  try {
    all = Intl.supportedValuesOf('timeZone');
  } catch {
    // An older browser lists none: the stored zone still shows, and UTC is there.
  }
  return ['UTC', ...all.filter((z) => z !== 'UTC')].map((z) => ({ value: z }));
}

export interface BudgetFormProps {
  draft: BudgetSpec;
  set(next: BudgetSpec): void;
  ctx: FormContext<BudgetSpec>; // ctx.stored is the saved spec, absent for a new budget
}

// BudgetForm draws the budget's sections.
export function BudgetForm({ draft, set, ctx }: BudgetFormProps): ReactElement {
  const { stored, errorFor } = ctx;
  const split = draft.split_by ?? [];
  const metric = draft.metric ?? 'usd';
  const window = draft.window ?? 'month';
  const zone = draft.timezone ?? 'UTC';
  const base = `${METRIC_UNIT[metric]} ${WINDOW_UNIT[window]}`;
  const perBucket = split.length ? `${base} per ${split.join(' and ')}` : base;
  // startAt is 00:00 of day in zone, as starts_at; the stored text when it names that same moment.
  const startAt = (day: string, z: string) => {
    const at = zoneMidnight(day, z);
    return stored?.starts_at && sameMoment(stored.starts_at, at) ? stored.starts_at : at;
  };
  const startDay = draft.starts_at ? dayKeyIn(draft.starts_at, zone) ?? null : null;
  // A new zone keeps the day the budget counts from: its 00:00 moves to the new zone's. So does the day of
  // an exemption row that is new or changed; a stored entry stays as it is, an ended one too.
  const setZone = (z: string) => {
    const timezone = unlessDefault(stored, 'timezone', z, 'UTC');
    const moved = (e: BudgetExemption) => {
      const day = typeof e?.until !== 'string' || holdsExemption(stored, e) ? undefined : dayKeyIn(e.until, zone);
      return day ? { ...e, until: zoneMidnight(day, z) } : e;
    };
    const exempt = Array.isArray(draft.exempt) ? { exempt: draft.exempt.map(moved) } : {};
    set(patch(draft, { timezone, ...(startDay ? { starts_at: startAt(startDay, z) } : {}), ...exempt }));
  };

  return (
    <div className="bud-form">
      <Section title="What it counts" hint={`The calls this budget adds up. With no condition, it counts every call in the project.${RECOUNTS}`}>
        <ScopeRows field="match" label="Count calls where" add="Add a condition" scope={draft.match} empty="No condition: every call counts."
          many="A call must match every line. Inside one line, any of the values matches." error={errorFor('match')}
          onChange={(match) => set(patch(draft, { match }))} />
        <ScopeRows field="exclude" label="Leave out calls where" optional add="Add a condition" firstAdd="Leave some calls out" scope={draft.exclude}
          error={errorFor('exclude')} onChange={(exclude) => set(patch(draft, { exclude }))} />
        <SplitBy value={split} onChange={(next) => set(patch(draft, { split_by: next.length ? next : undefined }))} />
        <FormerNames value={draft.former_names} onChange={(former_names) => set(patch(draft, { former_names }))} />
      </Section>

      <Section title="Limit" hint={split.length ? 'How much each bucket may use in one window.' : 'How much it may use in one window.'}>
        <div className="bud-lim">
          <div className="field bud-metric" data-field="metric">
            <Label text="Count in" />
            <Segmented<BudgetMetric> label="Count in" value={metric}
              onChange={(m) => set(patch(draft, { metric: unlessDefault(stored, 'metric', m, 'usd') }))}
              options={[{ value: 'usd', label: 'Dollars' }, { value: 'tokens', label: 'Tokens' }, { value: 'calls', label: 'Calls' }]} />
            {stored && (stored.metric ?? 'usd') !== metric && <div className="field-hint">Changing this recounts the window.</div>}
          </div>
          <Field label="Limit" className="bud-limit" data-field="limit" error={errorFor('limit')}>
            <NumberField value={draft.limit ?? null} unit={perBucket} above={0} onChange={(v) => set(patch(draft, { limit: v ?? undefined }))} />
          </Field>
        </div>
        <OwnLimits draft={draft} set={set} unitText={base} error={errorFor('bucket_limits')} />
      </Section>

      <Section title="Window" hint={`The stretch of time the limit covers. When a window ends, the count starts again from zero.${RECOUNTS}`}>
        <div className="field" data-field="window">
          <Label text="Starts over" />
          <Segmented<Window> label="Starts over" value={window}
            onChange={(w) => set(patch(draft, { window: unlessDefault(stored, 'window', w, 'month'), ...(w === 'total' ? {} : { starts_at: undefined }) }))}
            options={[
              { value: 'day', label: 'Every day' }, { value: 'week', label: 'Every week' }, { value: 'month', label: 'Every month' },
              { value: 'total', label: 'Never' },
            ]} />
          <div className="field-hint">{WINDOW_HINT[window]}</div>
        </div>
        {window === 'total' && (
          <Field label="Counts from" hint={`From 00:00 on this day in ${zone}, the budget's time zone. Calls before it never count.`}
            className="bud-date" data-field="starts_at" error={errorFor('starts_at')}>
            <DateField value={startDay} onChange={(day) => set(patch(draft, { starts_at: day ? startAt(day, zone) : undefined }))} />
          </Field>
        )}
        <TimeZone value={zone} onChange={setZone} />
      </Section>

      <Section title="Alerts" hint={`bobr alerts once a ${split.length ? 'bucket' : 'budget'} has used each of these shares of its limit.`}>
        <Alerts draft={draft} set={set} stored={stored} />
        <Notify value={draft.notify ?? []} error={errorFor('notify')} onChange={(v) => set(patch(draft, { notify: v.length ? v : undefined }))} />
      </Section>

      <Section title="When it is spent" hint={`What happens to a call once its ${split.length ? 'bucket' : 'budget'} has reached the limit.`}>
        <WhenSpent draft={draft} set={set} stored={stored} errorFor={errorFor} />
      </Section>

      <Section title="Exemptions"
        hint={`Models that don't count toward this budget until a date, such as one a vendor gives free during a trial.${RECOUNTS}`}>
        <Exemptions draft={draft} set={set} stored={stored} errorFor={errorFor} />
      </Section>

      <Section className="bud-note-sec" title="Note" hint="Kept with the budget. Say who owns it, or why it exists." aside={OPTIONAL}>
        {/* The section's title names the field, so it has no second "Note" over it. */}
        <div className="field" data-field="note">
          <TextArea aria-label="Note" value={draft.note ?? ''} onChange={(v) => set(patch(draft, { note: v === '' ? undefined : v }))} />
        </div>
      </Section>
    </div>
  );
}

// InWords is the budget as drafted, in a few sentences (inWords), for the top of the drawer. A draft the
// sentences cannot read (a stored spec of an odd shape) shows no box rather than breaking the drawer.
export function InWords({ spec }: { spec: BudgetSpec }): ReactElement | null {
  const id = useId();
  let text: string;
  try {
    text = inWords(spec);
  } catch {
    return null;
  }
  return (
    <section className="bud-inwords" aria-labelledby={id}>
      <div className="bud-inwords-h" id={id}><Icon name="info" size={12} />In words</div>
      <p>{text}</p>
    </section>
  );
}

// Choices is a radio group of cards, each a title and a line. Tab reaches the checked one; the arrow
// keys move to the next or previous one and check it.
function Choices<T extends string>({ label, value, options, onChange }: {
  label: string;
  value: T;
  options: { value: T; title: string; line: string }[];
  onChange(v: T): void;
}) {
  const id = useId();
  const root = useRef<HTMLDivElement>(null);
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = ({ ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 } as Record<string, number>)[e.key];
    if (step === undefined || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    e.preventDefault();
    const i = (options.findIndex((o) => o.value === value) + step + options.length) % options.length;
    flushSync(() => onChange(options[i].value));
    root.current?.querySelectorAll<HTMLElement>('[role="radio"]')[i]?.focus();
  };
  return (
    <div ref={root} className="bud-choices" role="radiogroup" aria-label={label} onKeyDown={onKeyDown}>
      {options.map((o, i) => {
        const on = o.value === value;
        return (
          <button key={o.value} type="button" role="radio" aria-checked={on} tabIndex={on ? 0 : -1} className="bud-choice"
            aria-labelledby={`${id}-${i}`} aria-describedby={`${id}-${i}-d`} onClick={() => onChange(o.value)}>
            <b id={`${id}-${i}`}>{o.title}</b>
            <small id={`${id}-${i}-d`}>{o.line}</small>
          </button>
        );
      })}
    </div>
  );
}

// WhenSpent edits what the budget does once spent: the choice (mode and hard, through setWhenSpent), the
// cheaper model (switch_to, '' while on with no model picked) where the server allows one, and what
// happens while bobr can't read the budget (fail), whose default follows the choice.
function WhenSpent({ draft, set, stored, errorFor }: {
  draft: BudgetSpec;
  set(next: BudgetSpec): void;
  stored?: BudgetSpec;
  errorFor(field: string): string | undefined;
}) {
  const id = useId();
  const choice = badge(draft);
  const allowed = switchAllowed(draft);
  const on = draft.switch_to !== undefined;
  const refused = errorFor('switch');
  // Turned off while refused, the switch stays enabled until focus leaves it, so focus does not drop out of the drawer.
  const [justOff, setJustOff] = useState(false);
  const dflt: Fail = draft.hard ? 'closed' : 'open';
  const fail: Fail = draft.fail === 'open' || draft.fail === 'closed' ? draft.fail : dflt;
  const failLabel = (v: Fail, text: string) => <>{text}{v === dflt && <>{' '}<span className="bud-dflt">(default)</span></>}</>;
  return (
    <>
      <div className="field" data-field="mode">
        <Choices<Badge> label="When it is spent" value={choice} options={SPENT} onChange={(c) => set(setWhenSpent(draft, c, stored))} />
      </div>
      {/* On while refused, so it can be turned off; off and refused, it says why instead of its hint. */}
      <div className="field" data-field="switch">
        <Switch label="Run calls on a cheaper model" checked={on} disabled={!allowed.ok && !on && !justOff}
          hint={allowed.ok ? 'Once spent and no vendor is left, calls run on this model instead.' : allowed.why}
          aria-invalid={refused ? true : undefined} aria-describedby={refused ? `${id}-sw` : undefined}
          onBlur={() => setJustOff(false)}
          onChange={(v) => {
            setJustOff(!v);
            set(patch(draft, { switch_to: v ? '' : undefined }));
          }} />
        {refused && <div className="field-err" id={`${id}-sw`}>{refused}</div>}
      </div>
      {on && (
        <Field label="Cheaper model" className="bud-model" data-field="switch_to" error={errorFor('switch_to')}>
          <ModelPicker value={draft.switch_to || null} onChange={(m) => set(patch(draft, { switch_to: m ?? '' }))} />
        </Field>
      )}
      {choice !== 'observe' && (
        <div className="field" data-field="fail">
          <Label text="If bobr can't read this budget" />
          <Segmented<Fail> label="If bobr can't read this budget" value={fail}
            onChange={(v) => set(patch(draft, { fail: unlessDefault(stored, 'fail', v, dflt) }))}
            options={[{ value: 'closed', label: failLabel('closed', 'Refuse calls') }, { value: 'open', label: failLabel('open', 'Let calls through') }]} />
          <div className="field-hint">Only while bobr's database is out of reach. Let calls through when an outage would cost more than going over.</div>
        </div>
      )}
    </>
  );
}

// dayAfter is the day after day ("2026-12-11" gives "2026-12-12").
const dayAfter = (day: string) => new Date(Date.parse(`${day}T00:00:00Z`) + DAY).toISOString().slice(0, 10);

// Exemptions edits exempt: one row per entry, its models and the day it ends, written as 00:00 of that day
// in the budget's time zone. A row nobody touched, or one put back as it was, sends the stored entry as it
// is, an ended one too: the server takes an entry the stored budget holds, and a new one only when it ends
// in the future, so a new or changed row picks from tomorrow on. A row with no model or no day yet stays in
// the draft, where budgetProblem holds the review back and names the row's models or day (exempt.<i>.models,
// exempt.<i>.until), which the editor focuses.
function Exemptions({ draft, set, stored, errorFor }: {
  draft: BudgetSpec;
  set(next: BudgetSpec): void;
  stored?: BudgetSpec;
  errorFor(field: string): string | undefined;
}) {
  const id = useId();
  const zone = draft.timezone;
  const rows = draft.exempt ?? [];
  const now = new Date();
  const first = dayAfter(dayKeyIn(now.toISOString(), zone)!);
  const keep = (e: BudgetExemption) => holdsExemption(stored, e) ?? e;
  // untilOf is 00:00 of day in the zone, or the moment of a stored entry for the same models on that day,
  // so a day put back as it was sends the stored entry even when it is not at 00:00.
  const untilOf = (e: BudgetExemption, day: string) => stored?.exempt?.find((s) =>
    typeof s?.until === 'string' && dayKeyIn(s.until, zone) === day && sameExemption({ ...e, until: s.until }, s))?.until ?? zoneMidnight(day, zone);
  const bad = (i: number, part: 'models' | 'until') => errorFor(`exempt.${i}.${part}`) !== undefined;
  const error = errorFor('exempt') ?? rows.map((_, i) => errorFor(`exempt.${i}.models`) ?? errorFor(`exempt.${i}.until`)).find(Boolean);
  return (
    <div className="field bud-ex-f" data-field="exempt">
      {rows.length > 0 && (
        <div className="bud-ex bud-ex-h" aria-hidden="true"><span>Models</span><span>Until</span><span>Status</span></div>
      )}
      <RowList<BudgetExemption> rows={rows} label="Exemptions" addLabel="Add an exemption" max={MAX_EXEMPT}
        aria-describedby={`${id}-n`} blank={() => ({ models: [], until: '' })}
        onChange={(next) => set(patch(draft, { exempt: next.length ? next : unlessDefault(stored, 'exempt', [], []) }))}
        render={(e, setRow, i) => {
          const day = e.until ? dayKeyIn(e.until, zone) ?? null : null;
          const held = holdsExemption(stored, e) !== undefined;
          const state = day ? exemptState(e, now) : undefined;
          return (
            <div className="bud-ex">
              <ModelsPicker aria-label={`Models ${i + 1}`} value={e.models ?? []} max={MAX_EXEMPT_MODELS} data-field={`exempt.${i}.models`}
                aria-invalid={bad(i, 'models') || undefined} aria-describedby={bad(i, 'models') ? `${id}-n` : undefined}
                onChange={(models) => setRow(keep({ ...e, models }))} />
              <DateField aria-label={`Until ${i + 1}`} value={day} min={held ? undefined : first} data-field={`exempt.${i}.until`}
                aria-invalid={bad(i, 'until') || undefined} aria-describedby={bad(i, 'until') ? `${id}-n` : undefined}
                onChange={(d) => setRow(keep({ ...e, until: d ? untilOf(e, d) : '' }))} />
              <span className="bud-ex-s">{state && <Chip size="sm" tone={state === 'Active' ? 'run' : 'neutral'}>{state}</Chip>}</span>
            </div>
          );
        }} />
      {error ? (
        <div className="field-err" id={`${id}-n`}>{error}</div>
      ) : (
        <div className="field-hint" id={`${id}-n`}>
          Calls on these models go through and count nothing here until the date. Other budgets still count them. Up to 20.
        </div>
      )}
    </div>
  );
}

// Label is a field's name over a control that is not one input (a group of buttons, a list of rows).
function Label({ text, id, optional }: { text: string; id?: string; optional?: string }) {
  return (
    <div className="bud-lh">
      <span className="bud-ll" id={id}>{text}</span>
      {optional && <span className="bud-opt">{optional}</span>}
    </div>
  );
}

// ScopeRows edits match or exclude: one line per field, each the field and its values. A key it does not
// know stays in the scope, unseen.
function ScopeRows({ field, label, optional, add, firstAdd, empty, many, scope, error, onChange }: {
  field: 'match' | 'exclude';
  label: string;
  optional?: boolean;
  add: string;
  firstAdd?: string;
  empty?: string;
  many?: string;
  scope: BudgetScope | undefined;
  error?: string;
  onChange(next: BudgetScope | undefined): void;
}) {
  const id = useId();
  const fields = Object.keys(scope ?? {}).filter((k): k is ScopeField => (SCOPE_ORDER as string[]).includes(k));
  const free = SCOPE_ORDER.filter((f) => !fields.includes(f));
  // write keeps the order of the lines, and drops the scope when it has none left.
  const write = (entries: [string, string[]][]) => {
    const rest = Object.entries(scope ?? {}).filter(([k]) => !(SCOPE_ORDER as string[]).includes(k));
    const all = [...entries, ...rest];
    onChange(all.length ? (Object.fromEntries(all) as BudgetScope) : undefined);
  };
  const lines = fields.map((f) => [f, (scope?.[f] ?? []) as string[]] as [string, string[]]);
  const root = useRef<HTMLDivElement>(null);
  const conds = () => [...(root.current?.querySelectorAll<HTMLElement>('.bud-cond') ?? [])];
  // Add puts the focus in the new line's values and opens their list; Remove on the next line's Remove, else on Add.
  const addLine = () => {
    flushSync(() => write([...lines, [free[0], []]]));
    const input = conds().at(-1)?.querySelector<HTMLInputElement>('.combo input');
    input?.focus();
    input?.click();
  };
  const removeLine = (i: number) => {
    flushSync(() => write(lines.filter((_, j) => j !== i)));
    const left = conds();
    (left[i] ?? left[i - 1])?.querySelector<HTMLElement>('.bud-cond-rm')?.focus() ?? root.current?.querySelector<HTMLElement>('.bud-add')?.focus();
  };
  return (
    <div ref={root} className="field bud-scope-f" role="group" aria-labelledby={`${id}-l`} data-field={field}
      aria-describedby={error ? `${id}-e` : undefined}>
      <Label text={label} id={`${id}-l`} optional={optional ? 'optional' : undefined} />
      {fields.length === 0 && empty && <p className="bud-quiet">{empty}</p>}
      {fields.map((f, i) => (
        <div key={i} className="bud-cond">
          <Select<ScopeField> className="bud-cond-f" aria-label={`Field ${i + 1}`} value={f}
            options={SCOPE_ORDER.map((o) => ({ value: o, label: FIELD_LABEL[o], disabled: o !== f && fields.includes(o) }))}
            onChange={(g) => write(lines.map(([k, v]) => (k === f ? [g, []] : [k, v])))} />
          <ValuesPicker key={f} field={f} aria-label={`${FIELD_LABEL[f]} values, line ${i + 1}`} value={lines[i][1]}
            onChange={(v) => write(lines.map(([k, old]) => [k, k === f ? v : old]))} />
          <IconButton icon="trash" label="Remove this condition" className="bud-cond-rm" onClick={() => removeLine(i)} />
        </div>
      ))}
      <Button size="sm" variant="ghost" icon="plus" className="rowlist-add bud-add" disabled={!free.length} onClick={addLine}>
        {fields.length === 0 && firstAdd ? firstAdd : add}
      </Button>
      {fields.length >= 2 && many && <div className="field-hint">{many}</div>}
      {error && <div className="field-err" id={`${id}-e`}>{error}</div>}
    </div>
  );
}

// ValuesPicker picks the values of one scope field.
function ValuesPicker({ field, ...p }: { field: ScopeField } & MultiPickerProps & { 'aria-label': string }) {
  switch (field) {
    case 'operation':
      return <OperationsPicker {...p} />;
    case 'model':
      return <ModelsPicker {...p} />;
    case 'vendor':
      return <VendorsPicker {...p} />;
    case 'tenant':
      return <TenantsPicker {...p} />;
    case 'group':
      return <GroupsOrUnsorted {...p} />;
    case 'caller':
      // A caller is the key or the person that made the call, no object: any name typed is taken, as the server takes it.
      return <MultiSelect {...p} options={[]} allowCustom placeholder="Type a key's name or an email" emptyText="Type a key's name or a person's email." />;
    default:
      return <MultiSelect {...p} options={PAYERS} placeholder="Pick who paid" />;
  }
}

// GroupsOrUnsorted picks groups, and unsorted: the calls that name no operation, which is no object.
function GroupsOrUnsorted(p: MultiPickerProps & { 'aria-label': string }) {
  const list = useObjects('group');
  const options = useMemo<Option[]>(
    () => [...(list.data ?? []).filter((o) => o.name !== 'unsorted').map((o) => ({ value: o.name })), { value: 'unsorted', hint: 'Calls that name no operation' }],
    [list.data],
  );
  return <MultiSelect {...p} options={options} placeholder="Pick groups" allowCustom={list.error !== undefined} loading={list.loading && !list.data} />;
}

// SplitBy turns on a separate count for up to two dimensions, in the order they were turned on.
function SplitBy({ value, onChange }: { value: Dim[]; onChange(next: Dim[]): void }) {
  const id = useId();
  return (
    <div className="field">
      <Label text="Count separately for each" id={`${id}-l`} optional="optional, up to 2" />
      <div className="bud-dims" role="group" aria-labelledby={`${id}-l`} aria-describedby={`${id}-n`}>
        {DIMS.map((d) => {
          const on = value.includes(d);
          const off = !on && value.length >= MAX_SPLIT;
          return (
            <button key={d} type="button" className={on ? 'bud-dim on' : 'bud-dim'} aria-pressed={on} disabled={off}
              title={off ? 'At most 2' : undefined} onClick={() => onChange(on ? value.filter((x) => x !== d) : [...value, d])}>
              {d}
            </button>
          );
        })}
      </div>
      <div className="field-hint" id={`${id}-n`}>
        {value.length
          ? `One budget, with a separate count (a bucket) for each ${value.join(' and ')}. Each bucket gets the limit below.`
          : 'Off: one count for everything this budget counts.'}
      </div>
    </div>
  );
}

type FormerMap = NonNullable<BudgetSpec['former_names']>;
interface FormerRow { field: ScopeField; from: string; to: string }

// formerRows is former_names as rows, a field at a time, in the order the spec holds them.
function formerRows(names: FormerMap | undefined): FormerRow[] {
  return Object.entries(names ?? {}).flatMap(([field, m]) => Object.entries(m ?? {}).map(([from, to]) => ({ field: field as ScopeField, from, to })));
}

// formerOf is the rows as former_names. A row counts once it says both names; a former name a row above
// gives already for the same field does not count.
function formerOf(rows: FormerRow[]): FormerMap | undefined {
  const by = new Map<string, Map<string, string>>();
  for (const r of rows) {
    if (r.from === '' || r.to === '') continue;
    const m = by.get(r.field) ?? new Map<string, string>();
    if (!m.has(r.from)) m.set(r.from, r.to);
    by.set(r.field, m);
  }
  return by.size ? Object.fromEntries([...by].map(([f, m]) => [f, Object.fromEntries(m)])) : undefined;
}

// FormerNames edits former_names: a row per former name, with its field and the name it counts as now. A
// rename writes these itself, so the calls made before it keep counting; the rows let a person read, fix
// or remove one. A row with one name only, or with a former name a row above gives already, does not
// count: its line shows under it, and its data-pending holds the review (ObjectEditor), so it is not lost.
function FormerNames({ value, onChange }: { value: FormerMap | undefined; onChange(v: FormerMap | undefined): void }) {
  const id = useId();
  const [rows, setRows] = useState(() => formerRows(value));
  // A value that is not the echo of these rows (a loaded version) replaces them.
  const [seen, setSeen] = useState(value);
  if (seen !== value) {
    setSeen(value);
    if (specKey(value ?? null) !== specKey(formerOf(rows) ?? null)) setRows(formerRows(value));
  }
  const update = (next: FormerRow[]) => {
    setRows(next);
    const names = formerOf(next);
    if (specKey(names ?? null) !== specKey(value ?? null)) onChange(names);
  };
  // firstAt is, for each row, the row above that has its field's former name already (render is pure: React
  // may draw a row twice).
  const firstAt = rows.map((r, i) => {
    const j = r.from === '' ? -1 : rows.findIndex((q) => q.field === r.field && q.from === r.from);
    return j >= 0 && j < i ? j : undefined;
  });
  return (
    <div className="field" data-field="former_names">
      <Label text="Former names" optional="optional" />
      {rows.length > 0 && (
        <div className="bud-fn bud-fn-h" aria-hidden="true"><span>Field</span><span>Former name</span><span>Counts as</span></div>
      )}
      <RowList<FormerRow> rows={rows} onChange={update} label="Former names" addLabel="Add a former name" max={MAX_FORMER}
        aria-describedby={`${id}-n`} blank={() => ({ field: 'model', from: '', to: '' })}
        render={(r, setRow, i) => {
          const at = firstAt[i];
          const twice = at !== undefined ? `Row ${at + 1} has the former ${r.field} name ${r.from} already. Remove row ${i + 1}, or change it.` : undefined;
          const half = !twice && (r.from === '') !== (r.to === '') ? `Row ${i + 1} needs both names. Fill in the other one, or remove the row.` : undefined;
          const err = `${id}-${i}`;
          // The input a problem is about carries it: the former name given twice, or the name left out.
          const pending = (on: boolean) => (on ? { 'data-pending': twice ?? half, 'data-pending-shown': '', 'aria-invalid': true, 'aria-describedby': err } : {});
          return (
            <div className="bud-fn-r">
              <div className="bud-fn">
                <Select<ScopeField> aria-label={`Renamed field ${i + 1}`} value={r.field}
                  options={RENAMED.map((f) => ({ value: f, label: FIELD_LABEL[f] }))} onChange={(field) => setRow({ ...r, field })} />
                <input className="input mono" value={r.from} aria-label={`Former name ${i + 1}`} placeholder="Former name" autoComplete="off"
                  spellCheck={false} {...pending(!!twice || (!!half && r.from === ''))} onChange={(e) => setRow({ ...r, from: e.target.value })} />
                <input className="input mono" value={r.to} aria-label={`Counts as ${i + 1}`} placeholder="Name now" autoComplete="off"
                  spellCheck={false} {...pending(!!half && r.to === '')} onChange={(e) => setRow({ ...r, to: e.target.value })} />
              </div>
              {(twice ?? half) && <div className="field-err" id={err}>{twice ?? half}</div>}
            </div>
          );
        }} />
      <div className="field-hint" id={`${id}-n`}>
        A rename adds these, so the calls made under a former name keep counting, as the name it has now.
      </div>
    </div>
  );
}

interface OwnRow { value: string | null; amount: number | null; error?: string }

// limitsOf is bucket_limits as the rows say it: a row enters once it names a value.
function limitsOf(rows: OwnRow[]): Record<string, number> | undefined {
  const named = rows.filter((r) => r.value !== null).map((r) => [r.value as string, r.amount ?? 0] as const);
  return named.length ? Object.fromEntries(named) : undefined;
}

// rowsOf is the rows for limits, from a stored spec or a loaded version: a row that already says its
// value and amount stays as it is (with its error), and rows that name no value yet stay at the end.
function rowsOf(limits: Record<string, number> | undefined, old: OwnRow[]): OwnRow[] {
  const by = new Map(old.filter((r) => r.value !== null).map((r) => [r.value, r]));
  const named = Object.entries(limits ?? {}).map(([value, n]) => {
    const r = by.get(value);
    return r && (r.amount ?? 0) === n ? r : { value, amount: n };
  });
  return [...named, ...old.filter((r) => r.value === null)];
}

// SinglePicker picks one value of a split dimension.
function SinglePicker({ dim, ...p }: { dim: Dim; value: string | null; onChange(v: string | null): void; 'aria-label': string }) {
  switch (dim) {
    case 'operation':
      return <OperationPicker {...p} />;
    case 'group':
      return <GroupPicker {...p} />;
    case 'model':
      return <ModelPicker {...p} />;
    case 'vendor':
      return <VendorPicker {...p} />;
    default:
      return <TenantPicker {...p} />;
  }
}

// OwnLimits gives some buckets their own limit (bucket_limits), when the budget splits by one thing.
// A row enters the spec once it names a value, at the budget's limit. Own limits that no longer fit the
// split (it counts by two things or none, or by another one than they were made for) stay, shown as
// they are with an error, and hold the review back until the person removes them or puts the split back.
function OwnLimits({ draft, set, unitText, error }: { draft: BudgetSpec; set(next: BudgetSpec): void; unitText: string; error?: string }) {
  const id = useId();
  const split = draft.split_by ?? [];
  const dim = split.length === 1 ? split[0] : undefined;
  // madeFor is the thing the named rows were made for: the split when the first of them was named.
  const [state, setState] = useState<{ rows: OwnRow[]; madeFor?: Dim }>(() => ({ rows: rowsOf(draft.bucket_limits, []), madeFor: dim }));
  let { rows } = state;
  // The draft changed under the rows (a loaded version, a set the form ignored): follow it.
  if (specKey(limitsOf(rows) ?? null) !== specKey(draft.bucket_limits ?? null)) {
    rows = rowsOf(draft.bucket_limits, rows);
    setState({ ...state, rows });
  }
  const named = rows.some((r) => r.value !== null);
  const madeFor = named ? state.madeFor : dim;
  const wrong = named && dim !== undefined && madeFor !== undefined && madeFor !== dim
    ? `These own limits are for ${PLURAL[madeFor]}, but the budget now counts separately for each ${dim}. `
      + `Remove them, or count separately for each ${madeFor} again.`
    : undefined;
  useFormProblem(wrong ? { field: 'bucket_limits', message: wrong } : undefined);
  const fits = dim !== undefined && !wrong;
  if (!dim && !rows.length) {
    return split.length ? null : <p className="bud-quiet">To give some operations or tenants their own limit, count separately for one thing above.</p>;
  }

  const update = (next: OwnRow[]) => {
    const wasNamed = rows.some((r) => r.value !== null);
    setState({ rows: next, madeFor: wasNamed ? madeFor : dim });
    const limits = limitsOf(next);
    if (specKey(limits ?? null) !== specKey(draft.bucket_limits ?? null)) set(patch(draft, { bucket_limits: limits }));
  };
  const pick = (i: number, v: string | null) => {
    if (v !== null && rows.some((r, j) => j !== i && r.value === v)) {
      update(rows.map((r, j) => (j === i ? { ...r, error: `${v} has its own limit already.` } : r)));
      return;
    }
    const start = draft.limit > 0 ? draft.limit : null;
    update(rows.map((r, j) => (j === i ? { value: v, amount: r.amount ?? (v === null ? null : start) } : r)));
  };
  const noun = fits ? FIELD_LABEL[dim] : 'Value';
  const title = fits ? `Own limits for some ${PLURAL[dim]}` : 'Own limits';
  // The error of a split they do not fit is always shown; the editor's own (an amount of 0) after Review.
  const misfit = wrong ?? (dim ? undefined : 'Own limits need the budget to count separately for exactly one thing. Remove them, or count separately for one thing.');

  return (
    <div className="field bud-own-f" data-field="bucket_limits">
      <Label text={title} id={`${id}-l`} optional="optional" />
      <RowList<OwnRow> rows={rows} onChange={update} label={title} addLabel="Add an own limit"
        max={fits ? MAX_OWN : rows.length} blank={() => ({ value: null, amount: null })}
        render={(r, setRow, i) => (
          <div className="bud-own">
            <div className="bud-own-g">
              {fits ? (
                <SinglePicker dim={dim} aria-label={`${noun} ${i + 1}`} value={r.value} onChange={(v) => pick(i, v)} />
              ) : (
                <span className="bud-own-v mono">{r.value}</span>
              )}
              <NumberField aria-label={`Own limit ${i + 1}`} value={r.amount} unit={unitText} min={0} disabled={r.value === null}
                placeholder={r.value === null ? `Pick ${dim ? `a ${dim}` : 'a value'} first` : undefined}
                onChange={(n) => setRow({ ...r, amount: n })} />
            </div>
            {r.error && <div className="field-err">{r.error}</div>}
          </div>
        )} />
      {misfit ? (
        <div className="field-err" role="alert">{misfit}</div>
      ) : error ? (
        <div className="field-err">{error}</div>
      ) : (
        <div className="field-hint">Every other {dim} uses the limit above. Up to 1,000.</div>
      )}
    </div>
  );
}

// TimeZone picks the zone a window's 00:00 is in.
function TimeZone({ value, onChange }: { value: string; onChange(z: string): void }) {
  const options = useMemo(zones, []);
  return (
    <Field label="Time zone" hint="Where 00:00 is, for when a window starts." className="bud-tz" data-field="timezone">
      <Combobox value={value} options={options} placeholder="UTC" onChange={(z) => z && onChange(z)} />
    </Field>
  );
}

// Alerts are the shares of the limit that alert, as chips, and a way to add one. A share typed into the
// add box but not added holds the review back, so it is not lost.
function Alerts({ draft, set, stored }: { draft: BudgetSpec; set(next: BudgetSpec): void; stored?: BudgetSpec }) {
  const id = useId();
  const shares = draft.alert_at?.length ? [...draft.alert_at].sort((a, b) => a - b) : DEFAULT_ALERTS;
  const [adding, setAdding] = useState<{ n: number | null; error?: string } | null>(null);
  useFormProblem(adding && adding.n !== null ? { field: 'new_alert', message: `Finish the new alert at ${adding.n}%, or cancel it.` } : undefined);
  const open = adding !== null;
  const addBox = useRef<HTMLDivElement>(null);
  const root = useRef<HTMLDivElement>(null);
  const opened = useRef(false);
  // Opening the new alert's field puts the focus in it; closing it puts the focus back on Add an alert.
  useEffect(() => {
    if (open) addBox.current?.querySelector('input')?.focus();
    else if (opened.current) root.current?.querySelector<HTMLElement>('.bud-addalert-go')?.focus();
    opened.current = open;
  }, [open]);
  const m = draft.metric;
  // The server wants the shares low to high; back to the default alone, the key goes unless it was stored.
  const write = (next: number[]) => {
    const sorted = [...new Set(next)].sort((a, b) => a - b);
    set(patch(draft, { alert_at: unlessDefault(stored, 'alert_at', sorted, DEFAULT_ALERTS) }));
  };
  const full = shares.length >= MAX_ALERTS;

  const add = () => {
    const n = adding?.n ?? null;
    if (n === null || !Number.isInteger(n) || n < 1 || n > 100) {
      setAdding({ n, error: 'Enter a whole number from 1 to 100.' });
      return;
    }
    if (shares.some((f) => Math.abs(f * 100 - n) < 1e-9)) {
      setAdding({ n, error: `There is an alert at ${n}% already.` });
      return;
    }
    write([...shares, n / 100]);
    setAdding(null);
  };

  return (
    <div ref={root} className="field" data-field="alert_at">
      <Label text="Alert at" id={`${id}-l`} />
      <ul className="bud-chips" aria-labelledby={`${id}-l`}>
        {shares.map((f) => (
          <li key={f} className="bud-chip">
            <span>{share(f)}</span>
            {draft.limit > 0 && <span className="bud-chip-a">{amount(m, f * draft.limit)}{unit(m)}</span>}
            <button type="button" className="ibtn bud-chip-x" aria-label={`Remove the alert at ${share(f)}`} disabled={shares.length === 1}
              title={shares.length === 1 ? 'Keep at least one: with none, bobr alerts at 80%' : `Remove the alert at ${share(f)}`}
              onClick={() => write(shares.filter((x) => x !== f))}>
              <Icon name="x" size={12} />
            </button>
          </li>
        ))}
      </ul>
      {adding ? (
        <div ref={addBox} data-field="new_alert" onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            add();
          } else if (e.key === 'Escape') {
            e.preventDefault();
            setAdding(null);
          }
        }}>
          <div className="bud-addalert">
            {/* The error goes under the whole row, not under the narrow field, so it reads on one line. */}
            <div className="field bud-addalert-f">
              <label htmlFor={`${id}-n`}>New alert at</label>
              <NumberField id={`${id}-n`} value={adding.n} unit="%" integer min={1} max={100} onChange={(n) => setAdding({ n })}
                aria-invalid={adding.error ? true : undefined} aria-describedby={adding.error ? `${id}-e` : undefined} />
            </div>
            <Button size="sm" onClick={add}>Add</Button>
            <Button size="sm" variant="ghost" onClick={() => setAdding(null)}>Cancel</Button>
          </div>
          {adding.error && <div className="field-err" id={`${id}-e`}>{adding.error}</div>}
        </div>
      ) : (
        <Button size="sm" variant="ghost" icon="plus" className="rowlist-add bud-add bud-addalert-go" disabled={full} onClick={() => setAdding({ n: null })}>
          Add an alert
        </Button>
      )}
      {full && !adding && <div className="field-hint">At most 5.</div>}
    </div>
  );
}

// Notify is where alerts go: notification channels of the settings, at most five. A name that is no
// channel is refused by budgetProblem (field notify), whose error shows under the field.
function Notify({ value, error, onChange }: { value: string[]; error?: string; onChange(v: string[]): void }) {
  const id = useId();
  return (
    <div className="field" data-field="notify">
      <div className="bud-lh">
        <label htmlFor={id} className="bud-ll">Send alerts to</label>
        {OPTIONAL}
      </div>
      <ChannelsPicker id={id} aria-describedby={error ? `${id}-e ${id}-n` : `${id}-n`} aria-invalid={error ? true : undefined} value={value} max={5}
        onChange={onChange} />
      {error && <div className="field-err" id={`${id}-e`}>{error}</div>}
      <div className="field-hint" id={`${id}-n`}>
        With none, alerts show only in bobr. Channels (Slack or a webhook) are set under Settings &gt; Notifications &gt; <a href={href('channels')}>Channels</a>.
      </div>
    </div>
  );
}

// The help of a new budget's name. One line stands under the label, short enough for the label's column, and says
// what a person cannot undo; the rest stands under the field, where a line is as wide as the field.
const NAME_ROW_HINT = "It can't change later.";
const NAME_HINT = 'Lowercase letters, digits, dots, dashes and underscores. The CLI, the API and alerts use it.';
// A new budget starts with nothing set: the limit field empty (so typing 5 gives 5, not 05) and every
// other field at its default, which the review states.
const INITIAL = {} as BudgetSpec;

const objectPath = (name: string) => `/admin/v1/objects/budget/${encodeURIComponent(name)}`;

// notice says what saving starts: a new budget's first count, or a recount, naming what changed.
function notice(before: BudgetSpec | undefined, after: BudgetSpec) {
  if (!before) {
    return (
      <p>
        <b>It starts with a count.</b> A new budget first counts {soFar(after)} from the calls bobr logged, so it reads Catching up for a few seconds.
      </p>
    );
  }
  const why = recountWhy(before, after);
  if (!why) return undefined;
  return (
    <p>
      <b>Saving starts a recount.</b> {why}, so bobr counts {soFar(after)} again from the calls it logged. The budget reads Catching up for a few
      seconds. Calls keep going meanwhile.
    </p>
  );
}

// extra is the review's preview: what the budget as drafted would have done, and for a stored budget what
// it does as it is.
function extra(before: BudgetSpec | undefined, after: BudgetSpec) {
  return <ReviewPreview spec={after} before={before} />;
}

// channelsOf is the names of the settings' notification channels, the list Send alerts to picks from;
// undefined while the settings are not read, so nothing is refused before then.
function channelsOf(settings: ApiObject[] | undefined): string[] | undefined {
  if (!settings) return undefined;
  const spec = settings.find((o) => o.name === 'project')?.spec as { observability?: { channels?: Record<string, unknown> } } | undefined;
  return Object.keys(spec?.observability?.channels ?? {});
}

// EMPTY_START is the step of a new budget that opens the empty form, as a key beside the templates' own.
export const EMPTY_START = 'empty';

// OpenOn puts the editor on one field of its form as it opens: the field is scrolled to and its control takes the
// focus, before the sheet places its own (the sheet leaves a focus that is already inside it). A field the form
// does not have changes nothing.
function OpenOn({ field }: { field: string }): ReactElement {
  const at = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    const el = [...(at.current?.closest('.oe')?.querySelectorAll<HTMLElement>('[data-field]') ?? [])].find((f) => f.dataset.field === field);
    if (!el) return;
    el.scrollIntoView?.({ block: 'center' });
    el.querySelector<HTMLElement>('input, select, textarea, button')?.focus({ preventScroll: true });
  }, [field]);
  return <span ref={at} hidden />;
}

// startOf is what a step's key opens: the empty form, the template with that key, or nothing, the template step.
function startOf(key: string | undefined): BudgetTemplate | 'scratch' | undefined {
  return key === EMPTY_START ? 'scratch' : BUDGET_TEMPLATES.find((t) => t.key === key);
}

// BudgetEditor is the drawer that creates and edits a budget: the budget form in ObjectEditor, the budget in
// words above it, then a review that says the change, whether saving starts a recount, and what the budget
// would have done (the preview). object is the stored budget; without it, name reads the stored budget
// first; with neither it creates one. A new budget starts on the template step: a card picks the template the form
// opens filled from (it says which beside its title), and Empty budget opens it empty; Review and create waits for a
// limit. With onDeleted, a stored budget can be deleted from the More menu.
// Save sends the whole spec with the version the drawer opened at, so a budget changed by someone else
// meanwhile is refused (409), not overwritten.
// With onStart the caller keeps a new budget's step, in the address: start is the key of the template the form is
// filled from, EMPTY_START for the empty form, and anything else (nothing, a key no template has) the template
// step; onStart is told the pick. Without it the editor keeps the step itself.
// field is the form's field the editor opens on (its data-field, "notify" for the channels): scrolled to, with the
// focus in it, for a link that says what to set.
export function BudgetEditor({ object, name, start: asked, onStart, field, onClose, onSaved, onDeleted }: {
  object?: ApiObject;
  name?: string;
  start?: string;
  field?: string;
  onStart?(key: string): void;
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  const read = useApi<ApiObject>(object || name === undefined ? null : objectPath(name));
  const settings = useObjects('settings');
  const channels = useMemo(() => channelsOf(settings.data), [settings.data]);
  // start is what a new budget starts from: undefined while the template step is open, then the template picked, or
  // 'scratch'. A stored budget, given or read by name, has no step.
  const [own, setOwn] = useState<BudgetTemplate | 'scratch' | undefined>(object || name !== undefined ? 'scratch' : undefined);
  const start = onStart && !object && name === undefined ? startOf(asked) : own;
  const pick = (key: string) => (onStart ? onStart(key) : setOwn(startOf(key)));
  const stored = object ?? read.data;
  if (!stored && name !== undefined) {
    // The budget's place while it is read: the sheet ObjectEditor opens on it, under ObjectEditor's title for a stored
    // object (PlaceTitle), so nothing moves when the budget arrives.
    return (
      <Sheet size="wide" initialFocus="title" className="oe oe-sheet" cancelLabel="Close" onClose={onClose}
        title={<PlaceTitle noun="budget" name={name} />}>
        <div className="oe-scroll">
          {read.error ? <ErrorState error={read.error} onRetry={read.reload} /> : <p className="bud-quiet">Loading the budget</p>}
        </div>
      </Sheet>
    );
  }
  if (start === undefined) {
    return (
      <TemplateStart title="New budget" icon="budget" question="What should it limit?"
        lede="A template fills the limit, the window and what happens when it is spent. Everything stays editable before you create it."
        templates={BUDGET_TEMPLATES} onPick={pick} scratch="Empty budget" onScratch={() => pick(EMPTY_START)} onClose={onClose} />
    );
  }
  const template = start === 'scratch' ? undefined : start;
  return (
    <ObjectEditor<BudgetSpec> kind="budget" noun="budget" object={stored} wide initial={template?.initial ?? INITIAL} suggestedName={template?.name}
      sub={template && `From the template ${template.title}`} ready={(draft) => typeof draft.limit === 'number'} nameHint={NAME_HINT} nameRowHint={NAME_ROW_HINT}
      problem={(draft, _name, before) => budgetProblem(draft, before, undefined, channels)} summary={(draft) => <InWords spec={draft} />}
      notice={notice} extra={extra} onClose={onClose}
      onSaved={(saved) => {
        onSaved(saved);
        onClose();
      }}
      onDeleted={onDeleted && (() => {
        onDeleted();
        onClose();
      })}>
      {(draft, set, ctx) => <><BudgetForm draft={draft} set={set} ctx={ctx} />{field && <OpenOn field={field} />}</>}
    </ObjectEditor>
  );
}
