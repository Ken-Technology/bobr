// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The one settings form every level of the registry uses: the project defaults, a group, an operation, a
// variant and a tenant override each set the same fields. A field reads its label, its control, then what it
// is, then where the value in force comes from: set here, inherited from a level above, or not set anywhere.
// Every change goes through patch, so a field the form does not draw is written back as it was. Styled by
// settings-form.css.
import './settings-form.css';
import { Fragment, type HTMLAttributes, type ReactElement, type ReactNode, useId, useMemo, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import type { components } from '../../api/schema';
import type { ApiObject, GroupSpec, ModelSpec, OperationSpec, Settings, SettingsSpec, ThinkingLevel } from '../../api/types';
import { count } from '../../lib/format';
import { patch, priceUsd, specKey, useObjects } from '../../lib/objects';
import { levelsOf, useModelThinking } from '../../lib/thinking';
import { href } from '../../shell/route';
import { Combobox, type Option } from '../../ui/Combobox';
import { EntityLink } from '../../ui/EntityLink';
import { NOT_SET, NumberField, RowList, Section, Select } from '../../ui/form';
import { type Problem, useFormProblem } from '../../ui/formContext';
import { Flag } from '../../ui/Flag';
import { Button } from '../../ui/kit';
import { PromptPicker } from '../../ui/pickers';
import { LEVEL_WORDS, ThinkingSelect } from '../../ui/ThinkingSelect';
import { CacheFields } from './CacheFields';
import { PrivacyFields } from './PrivacyFields';
import { FromName, PageRow, SheetSection, notSetWords, usePageForm, useSheetSection } from './SettingLine';
import {
  byName, effectiveRoute, effectiveSettings, narrow, type PrivacyNeed, type Registry, type SettingKey, served, type Source, specOf,
} from './registry';
import { settingText } from './Settings';

type FamilySpec = components['schemas']['FamilySpec'];
type PromptRef = NonNullable<Settings['prompt']>;

export type SettingsLevel = 'project' | 'group' | 'operation' | 'variant' | 'override';
// The blocks of the form, in its order: 'cache' is drawn by CacheFields.tsx, 'privacy' by PrivacyFields.tsx.
export type SettingsSection = 'model' | 'output' | 'cache' | 'data' | 'privacy';
// What the levels above give one field, and where from, in words: "group support", "project defaults",
// "operation support.reply".
export interface FromAbove { value: unknown; from: string }
export type Inherited = Partial<Record<keyof Settings, FromAbove>>;

// The fields this form draws, in its order.
type Drawn = 'model' | 'vendors' | 'thinking' | 'max_tokens' | 'temperature' | 'prompt' | 'capture' | 'eval_gate';

const LABEL: Record<Drawn, string> = {
  model: 'Model', vendors: 'Vendor order', thinking: 'Thinking', max_tokens: 'Max tokens', temperature: 'Temperature', prompt: 'Prompt',
  capture: 'Capture', eval_gate: 'Eval gate',
};

const WHAT: Record<Drawn, string> = {
  model: 'The model calls run on. Pick a family to follow its current model.',
  vendors: "The vendors to try, in order, one per tier. Empty uses the model's own route.",
  thinking: 'How hard the model thinks before it answers. Higher costs more and takes longer.',
  max_tokens: 'The most tokens one answer may have.',
  temperature: 'How varied the answers are. 0 gives the same answer to the same request.',
  prompt: 'A stored prompt the call starts from.',
  capture: 'Keep the text of calls, for review and evals.',
  eval_gate: 'Whether evals must pass before a production move.',
};

// MORE is what one line cannot hold, behind a help mark beside the field's label.
const MORE: Partial<Record<Drawn, string>> = {
  eval_gate: 'Advisory shows what the evals say and never refuses the move. Required refuses anything but a pass. Off asks nothing. '
    + 'Lowering the gate needs the admin role.',
};

// UNSET_RUNS is what a call runs with when no level sets the field, as the server resolves it.
const UNSET_RUNS: Record<Drawn, string> = {
  model: 'the model the request names',
  vendors: "the model's own route",
  thinking: "the model's default",
  max_tokens: "the model's default",
  temperature: "the model's default",
  prompt: "the request's own messages",
  capture: 'on',
  eval_gate: 'off',
};

// UNSET_NOTE is the line under a control nobody set, in a sheet: what a call then runs with, in a sentence. The
// control itself reads "Not set", so the line does not say the two words again.
const UNSET_NOTE: Record<Drawn, string> = {
  model: 'Uses the model the request names.',
  vendors: "Uses the model's own route.",
  thinking: "Uses the model's default.",
  max_tokens: "Uses the model's default.",
  temperature: "Uses the model's default.",
  prompt: "Uses the request's own messages.",
  capture: 'Capture is on.',
  eval_gate: 'The gate is off.',
};

// A block's title, its hint, and inside: what its fold holds, in a line a closed fold says beside its title.
const SECTIONS: Record<SettingsSection, { title: string; hint(gate: boolean): string; inside(gate: boolean): string }> = {
  model: { title: 'Model and thinking', hint: () => 'What the calls run on, through which vendors, and how hard the model thinks.',
    inside: () => 'Model, vendor order and thinking.' },
  output: { title: 'Answer', hint: () => 'How long and how varied an answer is, and the prompt a call starts from.',
    inside: () => 'Max tokens, temperature and the stored prompt.' },
  data: {
    title: 'Text and evals',
    hint: (gate) => (gate ? 'Whether bobr keeps the text of calls, and whether evals must pass before a production move.'
      : 'Whether bobr keeps the text of calls.'),
    inside: (gate) => (gate ? 'Capture and the eval gate.' : 'Capture.'),
  },
  cache: {
    title: 'Cache',
    hint: () => 'bobr can answer a repeated request from its own cache, and plans each vendor\'s prompt cache. These settings go together: if you set any '
      + 'of them here, none of them comes from the level above.',
    inside: () => 'Saved answers for repeated requests, and prompt-cache plans.',
  },
  privacy: { title: 'Privacy and picks', hint: () => 'What a vendor must offer to serve these calls, and which models a caller may choose.',
    inside: () => 'Vendor rules, regions, model picks, tenant keys and the flex lane.' },
};

const ALL: SettingsSection[] = ['model', 'output', 'cache', 'data', 'privacy'];

// The data-field of each field a block can draw, without the form's path: what a fold watches for a problem. The
// test "lists in settingsFields every field the form can draw" fails when a new field is missing here.
const BLOCK_FIELDS: Record<SettingsSection, string[]> = {
  model: ['model', 'vendors', 'thinking'],
  output: ['max_tokens', 'temperature', 'prompt'],
  cache: [
    'cache', 'cache.response', 'cache.ttl_seconds', 'cache.ttl_custom', 'cache.scope', 'cache.sampling', 'cache.buckets', 'cache.ignore_fields',
    'cache.plan', 'cache.hold_ms', 'cache.predict',
  ],
  data: ['capture', 'eval_gate'],
  privacy: ['privacy.zdr', 'privacy.no_training', 'privacy.regions', 'picks', 'tenant_keys', 'flex'],
};

// settingsFields is every data-field a settings form at path can draw, or only those of sections: a fold around
// a form, or around one of its blocks, opens when a problem names one of them.
export const settingsFields = (path: string, sections: SettingsSection[] = ALL): string[] =>
  sections.flatMap((s) => BLOCK_FIELDS[s].map((f) => (path ? `${path}.${f}` : f)));
const UNSORTED = 'unsorted'; // the group the gateway puts an operation in that it adds on a first call
const THE_OPERATION = 'the operation'; // where a variant's inherited value comes from when its operation sets it
const CAPTURE_ADMIN = 'Changing capture needs the admin role.';
const EMPTY_OP: OperationSpec = { group: '', type: 'chat' };

const same = (a: unknown, b: unknown) => specKey(a) === specKey(b);

// isSet mirrors the server, as effectiveSettings in registry.ts reads it: an empty string or list, a
// max_tokens of 0 and an absent value are not set; a temperature of 0 and a capture of false are.
function isSet(key: string, v: unknown): boolean {
  if (v === undefined || v === null || v === '') return false;
  if (Array.isArray(v)) return v.length > 0;
  return !(key === 'max_tokens' && v === 0);
}

// heldIn is how many fields of a block this level sets: a fold that holds one starts open, and a closed one says
// the number. The cache block is set whole, so it counts once.
function heldIn(key: SettingsSection, s: Settings | undefined): number {
  const own = (s ?? {}) as Record<string, unknown>;
  if (key === 'cache') return s?.cache ? 1 : 0;
  if (key !== 'privacy') return BLOCK_FIELDS[key].filter((k) => isSet(k, own[k])).length;
  const need: PrivacyNeed = s?.privacy ?? {};
  return [
    need.zdr === true, need.no_training === true, (need.regions ?? []).length > 0, s?.picks !== undefined && s.picks !== null,
    isSet('tenant_keys', own.tenant_keys), s?.flex !== undefined && s.flex !== null,
  ].filter(Boolean).length;
}

// FoldSection is the kit's folding Section for fields most objects leave alone, in this form's words. It starts
// closed, unless it holds a value (held, how many of its fields are set) or startOpen says so. A problem that names
// one of its fields (fields, each a data-field) is the Section's problem: the kit opens the fold on it, so the
// editor can show that field and put the focus in it, and keeps it open while the problem stands. Closed, its
// title row says what it holds: "2 set", or with noun "2 variants", and what is inside (inside, else the hint). On
// the page (PageForm) every fold starts closed, whatever it holds: the page is for finding a setting, and the closed
// row says how many are set. wrong is a problem in it by itself, for a caller that names no fields. A person can
// close and open it, in a form nobody can change too.
export function FoldSection({ title, hint, inside = hint, held, noun, fields = [], errorFor, wrong, startOpen, className, children }: {
  title: string;
  hint?: ReactNode;
  inside?: ReactNode;
  held: number;
  noun?: [one: string, many: string];
  fields?: string[];
  errorFor?(field: string): string | undefined;
  wrong?: boolean;
  startOpen?: boolean;
  className?: string;
  children: ReactNode;
}): ReactElement {
  const page = usePageForm();
  const named = !!wrong || !!errorFor && fields.some((f) => errorFor(f) !== undefined);
  const holds = noun ? `${count(held)} ${held === 1 ? noun[0] : noun[1]}` : `${count(held)} set`;
  return (
    <Section fold title={title} hint={hint} className={className} defaultOpen={!!startOpen || (held > 0 && !page)} problem={named}
      foldNote={held > 0 ? holds : undefined} aside={inside && <span className="sf-in">{inside}</span>}>
      {children}
    </Section>
  );
}

// GATE_WORDS are the eval gate's choices as its list names them.
const GATE_WORDS = { required: 'Required', advisory: 'Advisory', off: 'Off' } as const;
type Gate = keyof typeof GATE_WORDS;

// FORM_WORDS are the words the form's own lists use for a stored value: the thinking levels and the eval gate.
const FORM_WORDS: Partial<Record<Drawn, Record<string, string>>> = { thinking: LEVEL_WORDS, eval_gate: GATE_WORDS };

// words is a value as the lines under the fields and the review say it.
function words(key: Drawn, v: unknown): string {
  if (key === 'capture' && typeof v === 'boolean') return v ? 'on' : 'off';
  // A level or a gate is a word of the form's own list ("Low", "Required"), never the stored value.
  if (typeof v === 'string' && FORM_WORDS[key]?.[v]) return FORM_WORDS[key]![v];
  if (key === 'prompt' && typeof v === 'object' && v !== null && typeof (v as PromptRef).name === 'string') {
    const p = v as PromptRef;
    return p.version ? `${p.name}, version ${p.version}` : `${p.name}, label ${p.label || 'production'}`;
  }
  return settingText(key, v);
}

// inheritedFor is what the levels above a level give, for the "Inherited" lines. It follows effectiveSettings
// in registry.ts: a narrower level wins, and a level that sets another model and no vendors drops the vendors
// above it. eval_gate is never inherited by a variant or an override (they cannot set it).
export function inheritedFor(r: Registry, at:
  | { level: 'project' }
  | { level: 'group' }
  | { level: 'operation'; group?: string }
  | { level: 'variant'; operation: OperationSpec }
  | { level: 'override'; operation?: string; group?: string }): Inherited {
  if (at.level === 'project') return {};
  const project = r.settings ? specOf<SettingsSpec>(r.settings) : undefined;
  let op = EMPTY_OP;
  let opName: string | undefined;
  let groupName: string | undefined;
  if (at.level === 'operation') groupName = at.group;
  else if (at.level === 'variant') {
    op = at.operation;
    groupName = op.group;
  } else if (at.level === 'override') {
    if (at.operation !== undefined) {
      opName = at.operation;
      const o = byName(r.operations, at.operation);
      if (o) op = specOf<OperationSpec>(o);
      groupName = op.group || undefined;
    } else groupName = at.group;
  }
  const group = byName(r.groups, groupName);
  const from: Record<Source, string> = {
    project: 'project defaults',
    group: `group ${group?.name}`,
    operation: opName ? `operation ${opName}` : THE_OPERATION,
    variant: 'the variant',
  };
  const out: Inherited = {};
  const groupSpec = group ? specOf<GroupSpec>(group) : undefined;
  const eff = effectiveSettings(op, groupSpec, project);
  for (const [key, e] of Object.entries(eff) as [SettingKey, { value: unknown; source: Source }][]) {
    if (key === 'eval_gate' && (at.level === 'variant' || at.level === 'override')) continue;
    out[key] = { value: e.value, from: from[e.source] };
  }
  // Privacy narrows over every level above that requires something, as effectivePrivacy in registry.ts reads
  // it. Picks, tenant_keys and flex come whole from the narrowest level above that sets them; a stored
  // picks: {} (models null) is an empty list, which turns picks off.
  let need: PrivacyNeed = {};
  const needFrom: string[] = [];
  const levels: [string, Settings | undefined][] = [[from.project, project?.defaults], [from.group, groupSpec?.settings], [from.operation, op.settings]];
  for (const [name, s] of levels) {
    const own = narrow(s?.privacy, undefined);
    if (Object.keys(own).length) {
      need = narrow(need, own);
      needFrom.push(name);
    }
    if (s?.picks !== undefined && s.picks !== null) out.picks = { value: { ...s.picks, models: s.picks.models ?? [] }, from: name };
    if (typeof s?.tenant_keys === 'string' && s.tenant_keys !== '') out.tenant_keys = { value: s.tenant_keys, from: name };
    if (s?.flex !== undefined && s.flex !== null) out.flex = { value: s.flex, from: name };
  }
  if (needFrom.length) out.privacy = { value: need, from: needFrom.join(' and ') };
  return out;
}

const SET_HERE = 'Set here';

// Line is one field of the form, in two parts (sf-fl, sf-fc): the label and one line of what the field is, then the
// control, the form's problem with it, notes, and last where the value in force comes from. In a section of a sheet
// (SheetSection) it is the kit's field, in the sheet's right column: what the field is stands behind the help mark
// after its label, with what one line cannot hold (MORE), and still describes the control. A field this level sets
// says so once, at the end of its label's row: "Set here" and, beside it, the small button that clears it and says
// so, Clear (sf-set); a level that may not clear it has the words alone. The line under the control then says only
// what more there is to say (what the value stands over), so a plain "Set here" is there for a screen reader alone.
// quiet keeps that line for a screen reader too: a note over it already says what a person needs. field is its
// data-field, the full dot path ("settings.model"). The control gets id and aria-describedby.
function Line({ k, field, id, group, source, here, error, onClear, children, notes, by, quiet }: {
  k: Drawn;
  field: string;
  id: string;
  group?: boolean; // the control is a group of controls: the label names it by aria-labelledby, not for=
  source: ReactNode;
  here: boolean; // this level sets the field
  error?: string;
  onClear?(): void;
  children: ReactNode;
  notes?: ReactNode;
  by?: ReactNode; // who sets the field below this level: under the field in a sheet, beside its label on the page
  quiet?: boolean;
}) {
  const root = useRef<HTMLDivElement>(null);
  const page = usePageForm();
  const section = useSheetSection();
  const clear = () => {
    // The button goes once the field is clear, so the focus goes to the field's first control.
    flushSync(() => onClear!());
    root.current?.querySelector<HTMLElement>('input:not(:disabled), select:not(:disabled), button:not(:disabled)')?.focus();
  };
  if (page) {
    // The control itself is cleared, and says what an unset value does.
    return (
      <PageRow id={id} label={LABEL[k]} group={group} what={WHAT[k]} more={MORE[k]} by={by} data-field={field}>
        {children}
        {error && <div className="field-err" id={`${id}-err`}>{error}</div>}
        {notes}
        <div className="sf-src sr" id={`${id}-src`}><span>{source}</span></div>
      </PageRow>
    );
  }
  const name = group ? <span className="sf-l" id={`${id}-l`}>{LABEL[k]}</span> : <label htmlFor={id} id={`${id}-l`}>{LABEL[k]}</label>;
  return (
    <div ref={root} className="field sf-f" data-field={field}>
      <div className="sf-fl">
        <div className="sf-lh">
          {name}
          {section
            ? <Flag compact icon="info" label={`About ${LABEL[k]}`} help={[WHAT[k], MORE[k]].filter(Boolean).join(' ')} />
            : MORE[k] && <Flag compact icon="info" label={`About ${LABEL[k]}`} help={MORE[k]!} />}
          {here && (
            <span className="sf-set">
              <span aria-hidden="true">Set here</span>
              {onClear && <Button size="xs" variant="ghost" className="sf-x" aria-label={`Clear ${LABEL[k]}`} onClick={clear}>Clear</Button>}
            </span>
          )}
        </div>
        <div className={section ? 'sf-what sr' : 'sf-what'} id={`${id}-what`}>{WHAT[k]}</div>
      </div>
      <div className="sf-fc">
        {children}
        {error && <div className="field-err" id={`${id}-err`}>{error}</div>}
        {notes}
        {by && <div className="sf-note sf-below">{by}</div>}
        <div className={quiet || (here && source === SET_HERE) ? 'sf-src sr' : 'sf-src'} id={`${id}-src`}><span>{source}</span></div>
      </div>
    </div>
  );
}

// modelHint is a model's line in the list: its types and its price per 1M tokens.
function modelHint(o: ApiObject): string | undefined {
  const s = specOf<ModelSpec>(o);
  const price = s.price?.input !== undefined && s.price.output !== undefined
    ? `${priceUsd(s.price.input)} in, ${priceUsd(s.price.output)} out per 1M tokens` : undefined;
  return [(s.types ?? []).join(', '), price].filter(Boolean).join(', ') || undefined;
}

// VendorRows is the vendor order: a row per vendor, each a pick from the vendors of the model's live route
// that no other row has. A row not picked yet stays in the form, not in the spec, and holds the review back.
function VendorRows({ value, options, onChange, disabled, field, ...rest }: {
  value: string[];
  options: string[];
  onChange(v: string[]): void;
  disabled?: boolean;
  field: string; // the data-field its problem names
} & Pick<HTMLAttributes<HTMLDivElement>, 'id' | 'aria-describedby'>) {
  const [rows, setRows] = useState<string[]>(value);
  // A value that is not these rows (the latest version loaded) replaces them.
  if (!same(rows.filter(Boolean), value)) setRows(value);
  useFormProblem(rows.some((v) => !v) ? { field, message: 'Pick a vendor in each row of the vendor order, or remove the row.' } : undefined);
  return (
    <RowList<string> {...rest} rows={rows} label={LABEL.vendors} addLabel="Add a vendor" reorder blank={() => ''}
      max={Math.max(options.length, rows.length)}
      onChange={(next) => {
        setRows(next);
        const picked = next.filter(Boolean);
        if (!same(picked, value)) onChange(picked);
      }}
      render={(row, set, i) => (
        <Select className="sf-name" value={row} placeholder="Pick a vendor" aria-label={`Vendor ${i + 1}`} disabled={disabled} onChange={set}
          options={options.filter((v) => v === row || !rows.includes(v)).map((v) => ({ value: v, label: v }))} />
      )} />
  );
}

// PromptField is a stored prompt, then how the call picks its version: by a label (empty is production) or one
// pinned version. It writes { name, label } or { name, version }, never both.
function PromptField({ value, onChange, disabled, id, describedBy, field, placeholder }: {
  value: PromptRef | undefined;
  onChange(v: PromptRef | undefined): void;
  disabled?: boolean;
  id: string;
  describedBy: string;
  field: string; // the data-field its problem names
  placeholder?: string;
}) {
  const labels = useObjects('prompt_labels');
  const [byState, setBy] = useState<'label' | 'version'>(value?.version !== undefined ? 'version' : 'label');
  const by = value?.version !== undefined ? 'version' : byState;
  const name = typeof value?.name === 'string' ? value.name : undefined;
  const options = useMemo<Option[]>(() => {
    const o = byName(labels.data ?? [], name);
    const map = specOf<{ labels?: Record<string, number> | null }>(o).labels ?? {};
    return Object.entries(map).sort(([x], [y]) => (x < y ? -1 : 1)).map(([l, v]) => ({ value: l, hint: `version ${v}` }));
  }, [labels.data, name]);
  let problem: Problem | undefined;
  if (name && by === 'version' && value?.version === undefined) problem = { field, message: 'Enter the prompt version to pin, or pick the prompt by label.' };
  else if (value?.version !== undefined && !(Number.isInteger(value.version) && value.version >= 1)) {
    problem = { field, message: 'A pinned prompt version is a whole number, 1 or more.' };
  }
  useFormProblem(problem);
  return (
    <>
      <PromptPicker id={id} className="sf-name" aria-describedby={describedBy} value={name ?? null} clearable disabled={disabled} placeholder={placeholder}
        onChange={(n) => onChange(n === null ? undefined : { name: n, ...(by === 'label' && value?.label ? { label: value.label } : {}) })} />
      {name && (
        <div className="sf-pr">
          <Select<'label' | 'version'> value={by} aria-label="Pick the prompt by" disabled={disabled} className="sf-by"
            options={[{ value: 'label', label: 'Label' }, { value: 'version', label: 'Pinned version' }]}
            onChange={(v) => {
              setBy(v);
              onChange({ name });
            }} />
          {by === 'label' ? (
            <Combobox className="sf-pv sf-name" aria-label="Prompt label" value={value?.label || null} options={options} allowCustom clearable placeholder="production"
              loading={labels.loading && !labels.data} disabled={disabled}
              onChange={(l) => onChange(l ? { name, label: l } : { name })} />
          ) : (
            <NumberField className="sf-pv" aria-label="Prompt version" value={value?.version ?? null} integer min={1} disabled={disabled}
              onChange={(v) => onChange(v === null ? { name } : { name, version: v })} />
          )}
        </div>
      )}
    </>
  );
}

// SettingsForm draws the fields of one Settings object at one level. value undefined: the level sets nothing.
// With fold the blocks are sections of the sheet, and all but the first fold (FoldSection).
// Each field shows its control, then what it is, then where the value in force comes from.
// sections limits the blocks drawn (default: all). A field the form does not draw is kept as it is.
// onChange gets undefined once no field is left set, so a spec does not gain an empty settings: {}.
// path is where this Settings object sits in the spec ("settings", "defaults", "variants.0.settings"):
// each field's data-field is its full dot path, path.key, and its problems name that. errorFor is the
// editor's ctx.errorFor, so a problem the editor shows is also written under its field. stored is the
// saved Settings at path (from ctx.stored), for the rules that let through what is already stored: below
// admin a stored privacy requirement stays on, and a cache default the stored block did not hold is not
// written. Without it, the value the form first drew counts as stored. group is the operation's group, for an
// operation and its variants: in group unsorted a call names its own model, so the thinking select there is not
// for the model inherited from the group or the project defaults. levelRefused is the editor's answer, by the
// server's own rule (lib/thinking operationRefusals), to whether the thinking level set here will not save: the
// operation editor gives it for the operation and each variant, as only it sees the whole operation (a variant's
// level refused once the operation's model changes). Without it the form compares with stored.
export function SettingsForm({
  value, onChange, level, inherited, admin, sections = ALL, disabled, path = 'settings', errorFor, stored, below, group, levelRefused, fold, about,
}: {
  value: Settings | undefined;
  onChange(next: Settings | undefined): void; // undefined once no field is left set
  level: SettingsLevel;
  inherited: Inherited;
  admin: boolean; // capture needs admin to change; below it the field is read-only with a hint
  sections?: SettingsSection[];
  disabled?: boolean;
  path?: string; // default "settings"
  errorFor?(field: string): string | undefined;
  stored?: Settings;
  // below is a line under a field, by key: the project defaults name the groups and operations that set it.
  below?: Partial<Record<Drawn, ReactNode>>;
  group?: string;
  levelRefused?: boolean;
  // fold: the blocks are sections of the sheet the form sits in (ui Section): "Model and thinking" stays open and
  // the others fold, each open when this level sets one of its fields and when a problem names one. about is one
  // more sentence for the first section's hint: what setting a field at this level means. Without fold the blocks
  // are drawn open under small titles, for a form inside a section or a row.
  fold?: boolean;
  about?: string;
}): ReactElement {
  const uid = useId();
  const page = usePageForm();
  const [first] = useState(value);
  const own = (value ?? {}) as Record<string, unknown>;
  const models = useObjects('model');
  const families = useObjects('family');

  const write = (changes: Partial<Settings>) => {
    const next = patch(value ?? {}, changes);
    onChange(Object.keys(next).length ? next : undefined);
  };

  // A level that sets another model and no vendors drops the vendor order above it.
  const above: Inherited = { ...inherited };
  if (isSet('model', own.model) && own.model !== inherited.model?.value && !isSet('vendors', own.vendors)) delete above.vendors;

  const modelName = isSet('model', own.model) ? own.model : above.model?.value;
  const run = served({ models: models.data ?? [], families: families.data ?? [] }, typeof modelName === 'string' ? modelName : undefined);
  const caps = run.spec?.capabilities;
  // Until the lists answer, no note says a model is unknown.
  const known = models.data !== undefined && families.data !== undefined;
  const vendorOptions = useMemo(
    () => [...new Set(effectiveRoute(run.spec).tiers.flatMap((t) => (t.vendors ?? []).map((v) => v.vendor)))],
    [run.spec],
  );
  const modelOptions = useMemo<Option[]>(() => [
    ...(models.data ?? []).map((o) => ({ value: o.name, hint: modelHint(o), group: 'Models' })),
    ...(families.data ?? []).map((o) => ({ value: o.name, hint: `follows ${specOf<FamilySpec>(o).current}`, group: 'Families' })),
  ], [models.data, families.data]);

  const fieldOf = (k: Drawn) => (path ? `${path}.${k}` : k);
  const errorOf = (k: Drawn) => errorFor?.(fieldOf(k));
  const ids = (k: Drawn) => ({
    id: `${uid}-${k}`,
    describedBy: [`${uid}-${k}-what`, errorOf(k) && `${uid}-${k}-err`, `${uid}-${k}-src`].filter(Boolean).join(' '),
  });
  const locked = (k: Drawn) => disabled || (k === 'capture' && !admin);
  // thinkingModel is the one model a level set here runs on, as the server reads it (internal/thinking Runs), and
  // the thinking select offers that model's levels: an operation's or a variant's own model, else the one it
  // inherits, except in group unsorted, where a call names its own model and it beats the group's and the project
  // defaults'; an override's own model. The project defaults, a group and an override with no model of its own
  // reach several models: none, and the select offers the six levels.
  const ownModel = isSet('model', own.model) ? String(own.model) : undefined;
  const inheritedModel = typeof above.model?.value === 'string' && above.model.value ? above.model.value : undefined;
  const thinkingModel = level === 'operation' || level === 'variant'
    ? ownModel ?? (group === UNSORTED && above.model?.from !== THE_OPERATION ? undefined : inheritedModel)
    : level === 'override' ? ownModel : undefined;
  // levels is the levels of the model in force, by the server's rule (internal/thinking LevelsOf): the levels route's
  // answer for thinkingModel, read once here and handed to the select; while it loads, and where a level reaches
  // several models, the model's route as the registry holds it (levelsOf). A form without the thinking field (the
  // privacy drawer) reads none. noThinking: that model lists none, so bobr sends it none, whatever a level sets.
  const think = useModelThinking(sections.includes('model') ? thinkingModel : undefined);
  const levels = think.data?.levels ?? (run.spec ? levelsOf(run.spec) : undefined);
  const noThinking = !!levels && levels.length === 0;
  // refused: the level set here is one the model lacks, and the model or the level is not what is stored, so the
  // server refuses the save (internal/store/thinking_check.go; the editor holds the review with the same rule, in
  // lib/thinking operationRefusals, and gives its answer as levelRefused). Then the select stays on and says what to
  // pick or to clear it, and nothing says "ignores it".
  const saved = stored ?? first;
  const ownLevel = typeof own.thinking === 'string' && own.thinking ? own.thinking : undefined;
  const refused = levelRefused ?? (thinkingModel !== undefined && !!levels && ownLevel !== undefined && !levels.includes(ownLevel)
    && !(levels.length === 0 && ownLevel === 'none') && (ownLevel !== saved?.thinking || own.model !== saved?.model));
  // thinkingOff: for an operation or a variant whose calls run a model with no thinking control, the select is off and
  // a level set here or above says it is ignored, unless the level set here is refused. The project defaults, a group
  // and an operation in group unsorted reach calls that may run another model, so there the select stays on, with a
  // note (in group unsorted, for the calls that name a model). An override's own model is said by the select itself.
  const thinkingOff = noThinking && (level === 'operation' || level === 'variant') && thinkingModel !== undefined && !refused;
  // fromName is where an inherited value comes from, with a group's or an operation's name a link (SettingLine.tsx).
  const fromName = (f: string): ReactNode => <FromName from={f} />;
  // modelLink is a model setting's value: a link to the family's page when it names a family, else to the model's.
  const modelLink = (m: string): ReactNode => (byName(families.data ?? [], m)
    ? <a className="ent mono" href={href('families', m)}>{m}</a>
    : <EntityLink kind="model" name={m} preview={false} />);
  // valueOf is a value in words, as words says it, with a model's, each vendor's and a prompt's name a link.
  const valueOf = (k: Drawn, v: unknown): ReactNode => {
    if (k === 'model' && typeof v === 'string') return modelLink(v);
    if (k === 'vendors' && Array.isArray(v)) {
      return v.map((x, i) => <Fragment key={i}>{i > 0 && ', '}<EntityLink kind="vendor" name={String(x)} preview={false} /></Fragment>);
    }
    if (k === 'prompt' && v && typeof v === 'object' && typeof (v as PromptRef).name === 'string') {
      const p = v as PromptRef;
      return <><EntityLink kind="prompt" name={p.name} preview={false} />{p.version ? `, version ${p.version}` : `, label ${p.label || 'production'}`}</>;
    }
    return words(k, v);
  };
  const source = (k: Drawn): ReactNode => {
    const from = above[k];
    const was = from && <>{valueOf(k, from.value)}, from {fromName(from.from)}</>;
    if (k === 'thinking' && refused) {
      const m = run.model ?? thinkingModel;
      return <>Set here: {words(k, own[k])}, which {m ? modelLink(m) : m} does not take</>;
    }
    if (k === 'thinking' && thinkingOff && (isSet(k, own[k]) || from)) {
      return isSet(k, own[k]) ? `Set here: ${words(k, own[k])}, but this model ignores it` : <>Inherited: {was}, but this model ignores it</>;
    }
    if (isSet(k, own[k])) {
      if (!from) return SET_HERE;
      // The label's row says "Set here": the line under the control starts at what the value stands over, and a
      // screen reader, whose control is described by this line alone, reads the two words first.
      const start = <span className="sr">{SET_HERE}, </span>;
      return same(from.value, own[k])
        ? <>{start}<span className="sf-more">the same as {fromName(from.from)}</span></>
        : <>{start}<span className="sf-more">over {valueOf(k, from.value)} from {fromName(from.from)}</span></>;
    }
    // On the page the control itself says what an unset value does, and this line is for a screen reader.
    return from ? <>Inherited: {was}</> : page ? `${NOT_SET}: ${UNSET_RUNS[k]}` : UNSET_NOTE[k];
  };
  const line = (k: Drawn, control: ReactNode, o: { group?: boolean; notes?: ReactNode; quiet?: boolean } = {}) => (
    <Line k={k} field={fieldOf(k)} id={ids(k).id} group={o.group} source={source(k)} here={isSet(k, own[k])} error={errorOf(k)}
      notes={o.notes} by={below?.[k]} quiet={o.quiet}
      onClear={isSet(k, own[k]) && !locked(k) ? () => write({ [k]: undefined } as Partial<Settings>) : undefined}>
      {control}
    </Line>
  );

  const unset = (k: Drawn) => notSetWords(page, UNSET_RUNS[k]);
  // inForce is an empty number field's placeholder: the value a level above gives, else NOT_SET. The line under the
  // field says where that value comes from, or what a call runs with when no level sets one.
  const inForce = (k: 'max_tokens' | 'temperature') => (above[k] ? words(k, above[k]!.value) : unset(k));
  const num = (k: 'max_tokens' | 'temperature') => (typeof own[k] === 'number' ? (own[k] as number) : null);
  const maxTokens = num('max_tokens');
  const temperature = num('temperature');
  const vendors = Array.isArray(own.vendors) ? (own.vendors as string[]) : [];
  // order is the vendor order in force: the one set here, else the one inherited (above drops it when this level
  // sets another model).
  const order = vendors.length ? vendors : Array.isArray(above.vendors?.value) ? (above.vendors.value as string[]) : undefined;
  // stray is a vendor of the order that the live route of the model in force does not have: the server refuses it.
  const stray = known && run.spec ? vendors.find((v) => !vendorOptions.includes(v)) : undefined;
  const strayText = stray !== undefined && `Vendor ${stray} is not in the live route of ${run.model}. Remove it, or pick another model.`;
  // vendorNote is what the form says about the order under it: a vendor the route lacks, or why no vendor can be
  // picked yet.
  const vendorNote = strayText || (known && !run.spec
    && (modelName ? `${String(modelName)} is not in the registry, so its vendors are not known.` : 'Pick a model first: the vendors come from its route.'));
  // The review waits for each value the server would refuse, in a block the form draws, all at once.
  const output = sections.includes('output');
  useFormProblem(sections.includes('model') && strayText ? { field: fieldOf('vendors'), message: strayText } : undefined);
  useFormProblem(output && maxTokens !== null && (maxTokens < 0 || !Number.isInteger(maxTokens))
    ? { field: fieldOf('max_tokens'), message: 'Max tokens is a whole number, 0 or more.' } : undefined);
  useFormProblem(output && temperature !== null && temperature < 0 ? { field: fieldOf('temperature'), message: 'Temperature is 0 or more.' } : undefined);

  const thinking = typeof own.thinking === 'string' ? (own.thinking as ThinkingLevel) : undefined;
  // The cache and privacy blocks get the form's own props; what they write is normalized as write does.
  const blockProps = {
    value, level, inherited, admin, disabled, path, errorFor, saved: stored ?? first,
    onChange: (next: Settings) => onChange(Object.keys(next).length ? next : undefined),
  };
  const gate = level === 'project' || level === 'group' || level === 'operation';
  const note = (text: string | false | undefined) => (text ? <div className="sf-note">{text}</div> : null);
  const block = (key: SettingsSection, fields: ReactNode) => {
    if (!sections.includes(key)) return null;
    const { title } = SECTIONS[key];
    const hint = SECTIONS[key].hint(gate);
    const inside = SECTIONS[key].inside(gate);
    // On the page the section around the form has the title: what every project sets is drawn straight in it.
    if (page && (key === 'model' || key === 'output')) return <div className="stg-rows" role="group" aria-label={title}>{fields}</div>;
    if (!fold && !page) {
      return (
        <div className="sf-block" role="group" aria-labelledby={`${uid}-${key}-h`}>
          <h4 id={`${uid}-${key}-h`}>{title}</h4>
          <p className="sf-bd">{hint}</p>
          <div className="sf-fields">{fields}</div>
        </div>
      );
    }
    // A section of the sheet is the kit's own: its fields are the kit's fields (SheetSection).
    const sectioned = <SheetSection.Provider value={!page}>{fields}</SheetSection.Provider>;
    if (key === 'model') return <Section className="sf-sec" title={title} hint={about ? `${hint} ${about}` : hint}>{sectioned}</Section>;
    // A form that draws one block alone (the privacy drawer) has nothing to fold away: the block is an open section.
    if (sections.length === 1) return <Section className="sf-sec" title={title} hint={hint}>{sectioned}</Section>;
    return (
      <FoldSection className="sf-sec" title={title} hint={hint} inside={inside} held={heldIn(key, value)} fields={settingsFields(path, [key])} errorFor={errorFor}>
        {sectioned}
      </FoldSection>
    );
  };

  // The fieldset disables every control at once, the buttons of the rows too.
  return (
    <fieldset className={fold ? 'sf sf-folds' : 'sf'} disabled={disabled}>
      {block('model', (
        <>
          {line('model', (
            <Combobox id={ids('model').id} className="sf-name" aria-describedby={ids('model').describedBy} value={typeof own.model === 'string' && own.model ? own.model : null}
              options={modelOptions} clearable placeholder={unset('model')} disabled={disabled}
              loading={models.loading && !models.data} allowCustom={models.error !== undefined}
              emptyText={models.error !== undefined ? 'The models could not be read. Type a name instead.' : 'No model matches.'}
              onChange={(m) => write({ model: m ?? undefined })} />
          ))}
          {line('vendors', (
            <VendorRows id={ids('vendors').id} aria-describedby={ids('vendors').describedBy} disabled={disabled} field={fieldOf('vendors')}
              value={vendors} options={vendorOptions}
              onChange={(v) => write({ vendors: v.length ? v : undefined })} />
          ), {
            group: true,
            notes: note(vendorNote),
            // One line under the order: a note about the model stands in for what an empty order uses.
            quiet: !!vendorNote && !vendors.length && !above.vendors,
          })}
          {line('thinking', (
            <ThinkingSelect id={ids('thinking').id} model={thinkingModel} value={thinking} disabled={disabled || thinkingOff}
              thinking={think} vendors={order} mustFix={refused} said={!!errorOf('thinking')} unsetLabel={unset('thinking')}
              onChange={(t) => write({ thinking: t as ThinkingLevel | undefined })} />
          ), {
            notes: note(noThinking && (thinkingOff
              ? `bobr sends ${run.model} no thinking level. Pick a model that lists thinking levels to set one.`
              : thinkingModel === undefined
                && `${run.model} has no thinking control: calls on it ignore this level. It applies to ${level === 'operation' || level === 'variant'
                  ? 'calls that name a model' : 'operations that pick a model'} with thinking levels.`)),
          })}
        </>
      ))}
      {block('output', (
        <>
          {line('max_tokens', (
            <NumberField id={ids('max_tokens').id} aria-describedby={ids('max_tokens').describedBy} value={maxTokens || null} integer min={0}
              unit="tokens" placeholder={inForce('max_tokens')} disabled={disabled} onChange={(v) => write({ max_tokens: v ? v : undefined })} />
          ), { notes: note(!!caps?.max_output_tokens && `${run.model} writes at most ${count(caps.max_output_tokens)} tokens`) })}
          {line('temperature', (
            <NumberField id={ids('temperature').id} aria-describedby={ids('temperature').describedBy} value={temperature} min={0} step={0.1}
              placeholder={inForce('temperature')} disabled={disabled} onChange={(v) => write({ temperature: v ?? undefined })} />
          ), { notes: note(!!caps?.no_temperature && `${run.model} takes no temperature`) })}
          {line('prompt', (
            <PromptField id={ids('prompt').id} describedBy={ids('prompt').describedBy} disabled={disabled} field={fieldOf('prompt')} placeholder={page ? unset('prompt') : undefined}
              value={typeof own.prompt === 'object' && own.prompt !== null ? (own.prompt as PromptRef) : undefined}
              onChange={(p) => write({ prompt: p })} />
          ))}
        </>
      ))}
      {block('cache', <CacheFields {...blockProps} />)}
      {block('data', (
        <>
          {line('capture', (
            <Select<'inherit' | 'on' | 'off'> id={ids('capture').id} aria-describedby={ids('capture').describedBy} disabled={locked('capture')}
              value={own.capture === true ? 'on' : own.capture === false ? 'off' : 'inherit'}
              options={[{ value: 'inherit', label: unset('capture') }, { value: 'on', label: 'On' }, { value: 'off', label: 'Off' }]}
              onChange={(v) => write({ capture: v === 'inherit' ? undefined : v === 'on' })} />
          ), { notes: note(!admin && CAPTURE_ADMIN) })}
          {gate && line('eval_gate', (
            <Select<'inherit' | Gate> id={ids('eval_gate').id} aria-describedby={ids('eval_gate').describedBy}
              disabled={disabled} value={typeof own.eval_gate === 'string' && own.eval_gate ? (own.eval_gate as Gate) : 'inherit'}
              options={[{ value: 'inherit', label: unset('eval_gate') }, ...(Object.keys(GATE_WORDS) as Gate[]).map((value) => ({ value, label: GATE_WORDS[value] }))]}
              onChange={(v) => write({ eval_gate: v === 'inherit' ? undefined : v })} />
          ))}
        </>
      ))}
      {block('privacy', <PrivacyFields {...blockProps} />)}
    </fieldset>
  );
}
