// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The drawer that creates and edits a judge: the rubric it grades with, whether it classifies one answer
// or compares two, the model or the panel that grades (only models that can: chat models), how it is asked
// (thinking, temperature, the longest reply, a reason per choice) and its prompt template. Every change goes
// through patch, so a field the form does not show is written back as it was. The form never writes a
// runner: a runner judge keeps its runner until the person picks a model instead. Thinking offers the levels
// of the model it runs on; a panel, the levels every model of the panel has. New judge and a judge's Edit open
// it in place.
import { type ReactElement, type ReactNode, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import type { ApiObject, ThinkingLevels } from '../../api/types';
import { editRole, patch, unlessDefault, useObjects } from '../../lib/objects';
import { LADDER } from '../../lib/thinking';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { NumberField, Section, Select, Switch, TextArea } from '../../ui/form';
import { Button, ErrorState, Field, Panel, Segmented } from '../../ui/kit';
import { type FormContext, ObjectEditor, useFormProblem } from '../../ui/ObjectEditor';
import { ModelPicker, ModelsPicker, ObjectPicker } from '../../ui/pickers';
import { LEVEL_WORDS, ThinkingSelect } from '../../ui/ThinkingSelect';
import {
  canGrade, describeJudge, gradeProblem, judgeMissing, judgeNotice, judgeProblem, type JudgeKind, KINDS, panelLevels, rubricLine, templateVars,
} from './judge';
import type { JudgeSpec, RubricSpec } from './judges';
import { Missing } from './Missing';
import './judge-form.css';

const NAME_HINT = 'Lowercase letters, digits, dots, dashes and underscores. It cannot change later.';
// A new judge classifies one answer; the rubric and the model are the person's to pick.
const INITIAL = { kind: 'classify' } as JudgeSpec;

type Grades = 'model' | 'panel';
const GRADES: { value: Grades; label: string; hint: string }[] = [
  { value: 'model', label: 'One model', hint: 'Cheapest. Fine for clear questions.' },
  { value: 'panel', label: 'A panel of 2 to 5 models', hint: 'They vote, and the majority wins. A split vote goes to people to label.' },
];
type Template = 'builtin' | 'custom';
const TEMPLATES: { value: Template; label: string; hint: string }[] = [
  {
    value: 'builtin', label: 'Built-in',
    hint: 'The built-in one shows the input, the expected answer and the answer to grade, fenced so text inside cannot pose as instructions.',
  },
  {
    value: 'custom', label: 'Custom',
    hint: 'Fence the graded text with {{nonce}} markers, as the built-in template does. bobr adds how to answer after the template.',
  },
];
const rubricHint = (o: ApiObject) => rubricLine(o.spec as unknown as RubricSpec);

// judgeReady says a new judge's required fields are filled: its rubric, and the model or the panel that grades.
// judgeMissing (judge.ts) names the ones that are not, which the form says in words while the button is held.
const judgeReady = (d: JudgeSpec) => judgeMissing(d).length === 0;

// JudgeEditor creates a judge (no object, no name) or edits a stored one: object, or name, which it reads
// first, with a loading panel of the same name meanwhile. onSaved gets the saved judge; Delete is offered
// when onDeleted is given. The caller closes the drawer in onSaved and onDeleted.
export function JudgeEditor({ object, name, onClose, onSaved, onDeleted }: {
  object?: ApiObject;
  name?: string;
  onClose(): void;
  onSaved(o: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  const titleId = useId();
  const read = useApi<ApiObject>(object || name === undefined ? null : `/admin/v1/objects/judge/${encodeURIComponent(name)}`);
  const stored = object ?? read.data;
  if (!stored && name !== undefined) {
    return (
      <Panel size="wide" modal initialFocus="title" className="oe" aria-labelledby={titleId} onClose={onClose}
        title={<span id={titleId} className="oe-title"><span className="oe-kind">judge</span> <span className="oe-name">{name}</span></span>}>
        <div className="oe-scroll">
          {read.error ? <ErrorState error={read.error} onRetry={read.reload} /> : <p className="jf-quiet">Loading the judge</p>}
        </div>
      </Panel>
    );
  }
  return (
    <ObjectEditor<JudgeSpec> kind="judge" noun="judge" object={stored} wide initial={INITIAL} nameHint={NAME_HINT} ready={judgeReady}
      problem={judgeProblem} describe={describeJudge} onClose={onClose} onSaved={onSaved} {...(onDeleted ? { onDeleted } : {})}
      // A save makes the version one above the one the draft is based on: the stored one, or the latest one after
      // Load the latest version.
      notice={(before, _after, version) => <p>{judgeNotice(!before, version + 1)}</p>}>
      {(draft, set, ctx) => <JudgeForm draft={draft} set={set} ctx={ctx} />}
    </ObjectEditor>
  );
}

interface FormProps { draft: JudgeSpec; set(next: JudgeSpec): void; ctx: FormContext<JudgeSpec> }

function JudgeForm({ draft, set, ctx }: FormProps) {
  const { stored, errorFor } = ctx;
  const rubrics = useObjects('rubric');
  // The pickers list only the models that can grade; a stored judge that names another says so under its
  // field at once, and holds the review back until it is changed.
  const cannotGrade = gradeProblem(draft, useObjects('model').data);
  useFormProblem(cannotGrade);
  const gradeError = (field: string) => errorFor(field) ?? (cannotGrade?.field === field ? cannotGrade.message : undefined);
  const rubric = rubrics.data?.find((r) => r.name === draft.rubric)?.spec as RubricSpec | undefined;
  const kind: JudgeKind = draft.kind === 'pairwise' ? 'pairwise' : 'classify';
  const grades: Grades = draft.panel !== undefined ? 'panel' : 'model';
  const custom = draft.template !== undefined;
  // kept holds what a switch took out of the spec, so switching back brings it back.
  const kept = useRef<{ model?: string; panel?: string[]; template?: string }>({});
  // Use a model instead takes its own button away: the focus goes to the Model it asks for, not the body.
  const root = useRef<HTMLDivElement>(null);
  const toModel = useRef(false);
  useEffect(() => {
    if (!toModel.current || draft.runner) return;
    toModel.current = false;
    root.current?.querySelector<HTMLElement>('[data-field="model"] input')?.focus();
  }, [draft.runner]);
  const modelInstead = () => {
    toModel.current = true;
    set(patch(draft, { runner: undefined }));
  };

  const pickGrades = (g: Grades) => {
    if (g === grades) return;
    if (g === 'panel') {
      kept.current.model = draft.model;
      set(patch(draft, { model: undefined, panel: kept.current.panel ?? [] }));
    } else {
      kept.current.panel = draft.panel;
      set(patch(draft, { panel: undefined, model: kept.current.model }));
    }
  };
  const pickTemplate = (t: Template) => {
    if ((t === 'custom') === custom) return;
    if (t === 'builtin') kept.current.template = draft.template;
    set(patch(draft, { template: t === 'custom' ? kept.current.template ?? '' : undefined }));
  };

  return (
    <div className="jf-form" ref={root}>
      {/* A new judge says what Review and create still waits for, where a person reads it. */}
      {ctx.isNew && <Missing parts={[...(ctx.name.trim() ? [] : ['a name']), ...judgeMissing(draft)]} />}
      <Section title="Rubric">
        <Field label="Rubric" hint="The questions the judge answers. People label with the same rubric." data-field="rubric" error={errorFor('rubric')}>
          <ObjectPicker kind="rubric" value={draft.rubric || null} hint={rubricHint} noneText="No rubrics yet"
            onChange={(v) => set(patch(draft, { rubric: v ?? undefined }))} />
        </Field>
      </Section>

      <Section title="Grades with">
        <SegField label="It is asked to" field="kind" value={kind} options={KINDS} onChange={(k) => set(patch(draft, { kind: k }))} />
        {draft.runner ? (
          <div className="jf-runner" data-field="runner">
            <p>
              Runs with the CLI runner <span className="mono">{draft.runner}</span>. bobr does not run it here: a run or calibration that uses it is refused.
            </p>
            <Button size="sm" onClick={modelInstead}>Use a model instead</Button>
          </div>
        ) : (
          <>
            <SegField label="Grades with" field="grades" value={grades} options={GRADES} onChange={pickGrades} />
            {grades === 'model' ? (
              <Field label="Model" hint="A strong chat model judges better." data-field="model" error={gradeError('model')}>
                <ModelPicker value={draft.model || null} filter={canGrade} onChange={(v) => set(patch(draft, { model: v ?? undefined }))} />
              </Field>
            ) : (
              <Field label="Models in the panel" hint="2 to 5 different chat models." data-field="panel" error={gradeError('panel')}>
                <ModelsPicker value={draft.panel ?? []} max={5} filter={canGrade} onChange={(v) => set(patch(draft, { panel: v }))} />
              </Field>
            )}
          </>
        )}
      </Section>

      <Section title="How it is asked">
        <div className="jf-row">
          <Field label="Thinking" hint="Not set uses the model's default. More thinking, steadier grades, more cost." data-field="thinking"
            error={errorFor('thinking')}>
            {grades === 'panel' && !draft.runner ? (
              <PanelThinking panel={draft.panel ?? []} value={draft.thinking}
                onChange={(v) => set(patch(draft, { thinking: v as JudgeSpec['thinking'] }))} />
            ) : (
              <ThinkingSelect model={draft.runner ? undefined : draft.model || undefined} value={draft.thinking}
                onChange={(v) => set(patch(draft, { thinking: v as JudgeSpec['thinking'] }))} />
            )}
          </Field>
          <Field label="Temperature" hint="0 grades the same answer the same way." data-field="temperature" error={errorFor('temperature')}>
            <NumberField value={draft.temperature ?? null} min={0} max={2} step={0.1} placeholder="Model default"
              onChange={(v) => set(patch(draft, { temperature: v ?? undefined }))} />
          </Field>
          <Field label="Longest reply" hint="0 is the model's own limit." data-field="max_tokens" error={errorFor('max_tokens')}>
            <NumberField value={draft.max_tokens ?? null} integer min={0} unit="tokens" placeholder="0"
              onChange={(v) => set(patch(draft, { max_tokens: v ?? undefined }))} />
          </Field>
        </div>
        <Switch label="Explain each choice" hint="A short reason before each choice. You read it on the case." data-field="reasoning"
          checked={!!draft.reasoning} onChange={(on) => set(patch(draft, { reasoning: unlessDefault(stored, 'reasoning', on, false) }))} />
        <SegField label="Prompt template" field="prompt_template" value={custom ? 'custom' : 'builtin'} options={TEMPLATES} onChange={pickTemplate} />
        {custom && (
          <TemplateField value={draft.template ?? ''} vars={templateVars(kind, rubric?.subject)} error={errorFor('template')}
            onChange={(v) => set(patch(draft, { template: v }))} />
        )}
      </Section>
    </div>
  );
}

// SegField is a Segmented with a label over it and the hint of the picked option under it.
function SegField<T extends string>({ label, field, value, options, onChange }: {
  label: string;
  field: string;
  value: T;
  options: { value: T; label: ReactNode; hint: string }[];
  onChange(v: T): void;
}) {
  const id = useId();
  return (
    <div className="field" data-field={field}>
      <span className="jf-l" aria-hidden="true">{label}</span>
      <Segmented<T> label={label} className="jf-seg" value={value} options={options} aria-describedby={`${id}-hint`} onChange={onChange} />
      <div className="field-hint" id={`${id}-hint`}>{options.find((o) => o.value === value)?.hint}</div>
    </div>
  );
}

// TemplateField is the custom template, and a button per variable that puts it at the cursor (in place of
// the selected text), then gives the text area the focus back with the cursor after it.
function TemplateField({ value, vars, error, onChange }: { value: string; vars: string[]; error?: string; onChange(v: string): void }) {
  const box = useRef<HTMLDivElement>(null);
  const caret = useRef<number | null>(null);
  const area = () => box.current?.querySelector('textarea') ?? null;
  useLayoutEffect(() => {
    const at = caret.current;
    const el = area();
    if (at === null || !el) return;
    caret.current = null;
    el.focus();
    el.setSelectionRange(at, at);
  }, [value]);
  const insert = (v: string) => {
    const el = area();
    const start = el?.selectionStart ?? value.length;
    const end = el?.selectionEnd ?? value.length;
    caret.current = start + v.length;
    onChange(value.slice(0, start) + v + value.slice(end));
  };
  return (
    <div className="jf-tmpl" ref={box}>
      <Field label="Template" data-field="template" error={error}>
        <TextArea mono rows={12} value={value} onChange={onChange} />
      </Field>
      <div className="jf-ins" role="group" aria-label="Insert a variable at the cursor">
        <span className="jf-ins-l" aria-hidden="true">Insert</span>
        {vars.map((v) => <Button key={v} size="xs" className="mono" onClick={() => insert(v)}>{v}</Button>)}
      </div>
    </div>
  );
}

// PanelThinking is a panel judge's Thinking field: Not set, then the levels every model of the panel has,
// lowest first, in bobr's words (each model may word them its own way). A stored level some model lacks stays
// shown, with a line that each model is sent its nearest level. With no level in common it shows a line, and
// Clear for a stored level. While the levels load, for an empty panel and for a model the server does not
// know, it offers the six levels. The server does not refuse a judge's level: a model is sent its nearest.
function PanelThinking({ id, panel, value, onChange }: {
  id?: string;
  panel: string[];
  value: string | undefined;
  onChange(v: string | undefined): void;
}) {
  const { data } = useApi<ThinkingLevels>(panel.length ? '/admin/v1/thinking/levels' : null);
  const levels = panelLevels(data?.models, panel);
  const word = (l: string) => LEVEL_WORDS[l] ?? l;
  if (levels && levels.length === 0) {
    return (
      <div className="th-pick">
        <span id={id} className="th-none">The models in the panel share no thinking level.</span>
        {value && (
          <div className="th-note">
            <span>Each model is sent its nearest level to {word(value)}, or none.</span>
            <Button size="xs" onClick={() => onChange(undefined)}>Clear</Button>
          </div>
        )}
      </div>
    );
  }
  const lacks = levels && value && !levels.includes(value) ? value : undefined;
  const options = [{ value: '', label: 'Not set' }, ...(levels ?? LADDER).map((l) => ({ value: l, label: word(l) }))];
  if (lacks) options.push({ value: lacks, label: `${word(lacks)} (not on every model in the panel)` });
  return (
    <div className="th-pick">
      <Select id={id} value={value ?? ''} options={options} onChange={(v) => onChange(v === '' ? undefined : v)} />
      {lacks && <div className="field-hint">Not every model in the panel has {word(lacks)}: each is sent its nearest level.</div>}
    </div>
  );
}

// NewJudgeButton opens the drawer on a new judge, for a role that may write judges, and opens the new judge's
// page once it is saved. header draws it at the size of a list header's button, as every list's create button is;
// in an empty state it is the page's one action, at the full size.
export function NewJudgeButton({ header }: { header?: boolean } = {}): ReactElement | null {
  const session = useSession();
  const [open, setOpen] = useState(false);
  if (!can(session, editRole('judge'))) return null;
  const close = () => setOpen(false);
  return (
    <>
      <Button variant="primary" icon="plus" size={header ? 'sm' : 'md'} onClick={() => setOpen(true)}>New judge</Button>
      {open && (
        <JudgeEditor onClose={close} onSaved={(o) => {
          close();
          navigate(href('judges', o.name));
        }} />
      )}
    </>
  );
}

// EditJudgeButton opens the drawer on a stored judge, read by name, for a role that may write judges. Its word is
// "Edit", as on every record's page: the page it stands on says what is edited. onSaved
// gets the new version, so the page reads itself again; a delete goes back to the list. The drawer is drawn
// in the page header's actions (Panel has no portal), so .jf-host gives it back the page's alignment and
// text size.
export function EditJudgeButton({ name, onSaved }: { name: string; onSaved?(o: ApiObject): void }): ReactElement | null {
  const session = useSession();
  const [open, setOpen] = useState(false);
  if (!can(session, editRole('judge'))) return null;
  const close = () => setOpen(false);
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>Edit</Button>
      {open && (
        <div className="jf-host">
          <JudgeEditor name={name} onClose={close}
            onSaved={(o) => {
              close();
              onSaved?.(o);
            }}
            onDeleted={() => {
              close();
              navigate(href('judges'));
            }} />
        </div>
      )}
    </>
  );
}
