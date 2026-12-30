// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Creating and editing a suite from the app. NewSuiteButton sits in the Suites tab's header; a suite's row opens
// SuiteEditor on it from its More menu (Suites.tsx), and EditSuiteButton is the same as a button for another
// place. Each needs the role a suite write needs and draws nothing without it. A new suite starts on a
// step of templates (suiteTemplates.ts). SuiteEditor is the suite's form in ObjectEditor's wide drawer: what it
// tests (calls, agent traces or sessions; the operation, the dataset, the trace filter, the cases the gate counts
// and how many times each case runs), then its checks as cards (SuiteChecks.tsx), where a case passes, the gate,
// what it guards and live scoring (SuiteBar.tsx). Every change goes through patch, so a field the form does not
// show (a key it does not know, or what it guards on a stored trace or session suite) is written back as it was. A
// trace filter is checked as the Traces page checks its own: the server's trace list reads it, and a filter it
// refuses shows its message under the field and holds the review. Styled by suite-editor.css.
import { type ReactElement, useEffect, useMemo, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject } from '../../api/types';
import { andList } from '../../lib/describeChange';
import { count } from '../../lib/format';
import { editRole, patch, unlessDefault, useSharedGet } from '../../lib/objects';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { Combobox, type Option } from '../../ui/Combobox';
import { NumberField, Section } from '../../ui/form';
import { type FormContext, useFormProblem } from '../../ui/formContext';
import { Button, Field, Segmented } from '../../ui/kit';
import { ObjectEditor } from '../../ui/ObjectEditor';
import { OperationPicker } from '../../ui/pickers';
import { TemplateStart } from '../registry/TemplateStart';
import type { SuiteSpec } from './evals';
import { OptionalField } from './OptionalField';
import { type EvalSplit, type EvalSubject, type GateSpec, scorersChanged, SPLITS, SUBJECTS, subjectOf, suiteProblems } from './suite';
import { GateSection, GuardSection, LiveSection, PassingSection } from './SuiteBar';
import { Checks } from './SuiteChecks';
import { SUITE_TEMPLATES, type SuiteTemplate } from './suiteTemplates';
import './suite-editor.css';

type Dataset = components['schemas']['Dataset'];
type DatasetList = components['schemas']['DatasetList'];

// header is the button of the page's header, the size every list's header button has.
export interface NewSuiteButtonProps { onSaved(o: ApiObject): void; header?: boolean }
export interface EditSuiteButtonProps { suite: ApiObject; onSaved(o: ApiObject): void }

const NAME_HINT = 'Lowercase letters, digits, dots and dashes. It cannot change later.';
// A new suite starts with no check, its operation and dataset empty, so they read as not picked yet.
const INITIAL = { scorers: [] } as SuiteSpec;

function notice(before: SuiteSpec | undefined, after: SuiteSpec) {
  return before && scorersChanged(before, after) ? <p>The next run uses these checks. Past runs keep their scores.</p> : undefined;
}

const DATASETS = '/admin/v1/eval/datasets';
// WHERE_WAIT is how long the form waits after the last key before it asks whether the filter parses.
const WHERE_WAIT = 400;

// NewSuiteButton opens the editor on a new suite, for a role that may write suites.
export function NewSuiteButton({ onSaved, header }: NewSuiteButtonProps): ReactElement | null {
  const session = useSession();
  const [open, setOpen] = useState(false);
  if (!can(session, editRole('suite'))) return null;
  const close = () => setOpen(false);
  return (
    <>
      <Button variant="primary" icon="plus" size={header ? 'sm' : 'md'} onClick={() => setOpen(true)}>New suite</Button>
      {open && (
        <SuiteEditor onClose={close} onSaved={(o) => {
          close();
          onSaved(o);
        }} />
      )}
    </>
  );
}

// EditSuiteButton opens the editor on a stored suite, for a role that may write suites. A delete reaches
// onSaved too, with the suite marked deleted, so the list reads itself again. The sheet is drawn in the
// table's right-aligned actions cell (Panel has no portal); a sheet starts its own text over (sheet.css), so
// it takes nothing from the cell.
export function EditSuiteButton({ suite, onSaved }: EditSuiteButtonProps): ReactElement | null {
  const session = useSession();
  const [open, setOpen] = useState(false);
  if (!can(session, editRole('suite'))) return null;
  const close = () => setOpen(false);
  return (
    <>
      <Button size="sm" variant="ghost" aria-label={`Edit ${suite.name}`} onClick={() => setOpen(true)}>Edit</Button>
      {open && (
        <SuiteEditor object={suite} onClose={close}
          onSaved={(o) => {
            close();
            onSaved(o);
          }}
          onDeleted={() => {
            close();
            onSaved({ ...suite, deleted: true });
          }} />
      )}
    </>
  );
}

// suiteReady says a new suite's required fields are filled: a suite of calls names its operation and its dataset.
// Its checks are a list, not a field: the review says when there is none.
const suiteReady = (draft: SuiteSpec) => subjectOf(draft) !== 'call' || (!!draft.operation && !!draft.dataset);

// waitsFor says what Review and create waits for on a new suite, each required field still empty by its name:
// "Review and create waits for a name, the operation it tests and a dataset." Nothing once all are filled. The
// button's own tooltip says only that fields are missing, and a tooltip is not read on a phone or without a
// hover, so the form says which ones in a line of its own.
export function waitsFor(draft: SuiteSpec, name: string): string | undefined {
  const missing = [
    !name.trim() && 'a name',
    subjectOf(draft) === 'call' && !draft.operation && 'the operation it tests',
    subjectOf(draft) === 'call' && !draft.dataset && 'a dataset',
  ].filter((m): m is string => !!m);
  return missing.length ? `Review and create waits for ${andList(missing)}.` : undefined;
}

// SuiteEditor creates a suite (object absent) or edits a stored one. A new suite starts on the template step: a
// card picks the template the form opens filled from (it says which beside its title), and Empty suite opens it
// empty; Review and create waits for what the suite tests. onSaved gets the saved suite; Delete is offered when
// onDeleted is given.
export function SuiteEditor({ object, onClose, onSaved, onDeleted }: {
  object?: ApiObject;
  onClose(): void;
  onSaved(o: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  // start is what a new suite starts from: undefined while the template step is open, then the template picked, or
  // 'scratch'.
  const [start, setStart] = useState<SuiteTemplate | 'scratch' | undefined>(object ? 'scratch' : undefined);
  if (start === undefined) {
    return (
      <TemplateStart title="New suite" icon="suite" question="What should it check?"
        lede="A template fills the checks and the gate. You pick what it tests, and everything stays editable before you create it."
        templates={SUITE_TEMPLATES} onPick={(key) => setStart(SUITE_TEMPLATES.find((t) => t.key === key))}
        scratch="Empty suite" onScratch={() => setStart('scratch')} onClose={onClose} />
    );
  }
  const template = start === 'scratch' ? undefined : start;
  return (
    <ObjectEditor<SuiteSpec> kind="suite" noun="suite" object={object} wide initial={template?.initial ?? INITIAL} suggestedName={template?.name}
      sub={template && `From the template ${template.title}`} ready={suiteReady} nameHint={NAME_HINT} problem={suiteProblems}
      notice={notice} onClose={onClose} onSaved={onSaved} onDeleted={onDeleted}>
      {(draft, set, ctx) => <SuiteForm draft={draft} set={set} ctx={ctx} />}
    </ObjectEditor>
  );
}

// SuiteForm is the form's sections, top to bottom.
function SuiteForm({ draft, set, ctx }: { draft: SuiteSpec; set(next: SuiteSpec): void; ctx: FormContext<SuiteSpec> }): ReactElement {
  const subject = subjectOf(draft);
  const scorers = draft.scorers ?? [];
  const datasets = useSharedGet<DatasetList>(DATASETS).data?.datasets;
  const whereProblem = useWhereProblem(subject === 'call' ? undefined : draft.where);
  useFormProblem(whereProblem ? { field: 'where', message: whereProblem } : undefined);
  // keptDataset is the picked dataset if it still fits the suite after a change of what it scores or of
  // its operation, else none, so the person picks one that does. Kept while the list is not read.
  const keptDataset = (s: EvalSubject, operation: string | undefined) => {
    if (!draft.dataset || !datasets) return draft.dataset;
    const d = datasets.find((x) => x.name === draft.dataset);
    return d && fits(d, s, operation) ? draft.dataset : undefined;
  };
  // A suite of calls takes no trace filter and no wait for a trace to finish. A suite of traces or sessions
  // has no operation, so nothing to be the main suite of, no prompts to guard and no floor to hold.
  const setSubject = (s: EvalSubject) =>
    set(patch(draft, s === 'call'
      ? {
          subject: unlessDefault<EvalSubject>(ctx.stored, 'subject', s, 'call'), where: undefined, dataset: keptDataset(s, draft.operation),
          online: draft.online && patch(draft.online, { settle: undefined }),
        }
      : { subject: s, operation: undefined, dataset: keptDataset(s, undefined), default: undefined, promotes: undefined, floor: undefined }));
  const waits = ctx.isNew && !ctx.readOnly ? waitsFor(draft, ctx.name) : undefined;
  return (
    <div className="se-form">
      {waits && <p className="se-waits" role="status">{waits}</p>}
      <Section title="What it tests" hint="The operation whose answers this suite scores, and the cases it runs.">
        <div className="field" data-field="subject">
          <span className="se-lbl">It scores</span>
          <Segmented<EvalSubject> label="It scores" value={subject} onChange={(s) => s !== subject && setSubject(s)}
            options={SUBJECTS.map((s) => ({ value: s.value, label: s.label }))} />
          <div className="field-hint">{SUBJECTS.find((s) => s.value === subject)?.hint}</div>
        </div>
        <div className="se-grid">
          {subject === 'call' && (
            <Field label="Operation" hint="Every case runs through this operation's setup." data-field="operation" error={ctx.errorFor('operation')}>
              <OperationPicker value={draft.operation ?? null}
                onChange={(v) => set(patch(draft, { operation: v ?? undefined, dataset: keptDataset('call', v ?? undefined) }))} />
            </Field>
          )}
          <DatasetField draft={draft} set={set} error={ctx.errorFor('dataset')} />
        </div>
        {subject !== 'call' && (
          <OptionalField label="Which traces" data-field="where" error={ctx.errorFor('where') ?? whereProblem}
            hint="A filter in the language of the Traces page, such as agent:refunds tool:search. Empty scores every trace.">
            <input className="input mono" value={draft.where ?? ''} placeholder="agent:refunds" autoComplete="off" spellCheck={false}
              onChange={(e) => set(patch(draft, { where: e.target.value || undefined }))} />
          </OptionalField>
        )}
        <CasesFields draft={draft} set={set} ctx={ctx} />
      </Section>

      <Section title="Checks" className="se-sec" data-field="scorers" aside={<span className="se-n">{count(scorers.length)}</span>}
        hint="Each check scores an answer from 0 to 1. They run in this order, so put cheap ones first: a broken answer never pays for a judge.">
        <Checks scorers={scorers} subject={subject} errorFor={ctx.errorFor} onChange={(next) => set(patch(draft, { scorers: next }))} />
      </Section>

      <PassingSection spec={draft} set={set} errorFor={ctx.errorFor} />
      <GateSection spec={draft} set={set} errorFor={ctx.errorFor} />
      {subject === 'call' && <GuardSection spec={draft} set={set} stored={ctx.stored} errorFor={ctx.errorFor} />}
      <LiveSection spec={draft} set={set} errorFor={ctx.errorFor} />
    </div>
  );
}

// CasesFields are the cases this suite runs: the cases the gate counts, only some of them and the seed that
// picks them (gate.split, gate.sample and gate.seed, which bobr eval gate reads), and how many times each case
// runs (repeats, the default of every run). An empty gate is removed, so a new suite keeps the server's gate.
// A gate on held-out cases of a dataset with none can only answer undecided: a warning says so.
function CasesFields({ draft, set, ctx }: { draft: SuiteSpec; set(next: SuiteSpec): void; ctx: FormContext<SuiteSpec> }) {
  const gate: GateSpec = draft.gate ?? {};
  const setGate = (changes: Partial<GateSpec>) => {
    const next = patch(gate, changes);
    set(patch(draft, { gate: Object.keys(next).length ? next : undefined }));
  };
  const split = gate.split || 'holdout';
  const picked = useSharedGet<DatasetList>(DATASETS).data?.datasets?.find((d) => d.name === draft.dataset);
  const noHeldOut = split === 'holdout' && picked !== undefined && picked.holdout === 0;
  return (
    <>
      <div className="field" data-field="gate.split">
        <span className="se-lbl">Cases the gate counts</span>
        <Segmented<EvalSplit> label="Cases the gate counts" value={split} options={SPLITS.map((s) => ({ value: s.value, label: s.label }))}
          onChange={(v) => v !== split && setGate({ split: unlessDefault<EvalSplit>(ctx.stored?.gate, 'split', v, 'holdout') })} />
        <div className="field-hint">The gate decides on a run over these cases, and answers undecided on any other. Held out is the honest score: nobody tunes on those cases.</div>
        {noHeldOut && (
          <p className="se-warn" role="note">
            {`${picked.name} has no held-out cases yet, so this gate can only answer undecided. `}
            <button type="button" className="se-wlink" onClick={() => setGate({ split: 'all' })}>Count all cases</button>
            {', or '}
            <a href={href('datasets', picked.name)}>mark cases as held out in {picked.name}</a>.
          </p>
        )}
      </div>
      <div className="se-grid three">
        <Field label="Only some cases" hint="bobr eval gate runs only this many of them, picked by the seed. Empty runs them all."
          data-field="gate.sample" error={ctx.errorFor('gate.sample')}>
          <NumberField value={gate.sample ?? null} integer above={0} unit="cases" placeholder="All"
            onChange={(v) => setGate({ sample: v ?? undefined })} />
        </Field>
        <Field label="Seed" hint="The same seed picks the same cases again." data-field="gate.seed" error={ctx.errorFor('gate.seed')}>
          <NumberField value={gate.seed ?? null} integer min={-Number.MAX_SAFE_INTEGER} max={Number.MAX_SAFE_INTEGER} placeholder="0"
            onChange={(v) => setGate({ seed: v ?? undefined })} />
        </Field>
        <Field label="Runs each case" hint="Each repeat is another call. Use 3 or more when answers vary a lot." data-field="repeats" error={ctx.errorFor('repeats')}>
          <NumberField value={draft.repeats ?? null} integer min={1} max={10} unit="times" placeholder="1"
            onChange={(v) => set(patch(draft, { repeats: v ?? undefined }))} />
        </Field>
      </div>
    </>
  );
}

// useWhereProblem is why the server refuses a trace filter, or undefined: it asks the trace list, which reads
// the same language, once the typing stops, as the Traces page shows a filter its list refuses (a 400 and
// its message). Any other answer says nothing: the save's own check still runs.
function useWhereProblem(where: string | undefined): string | undefined {
  const [answer, setAnswer] = useState<{ where: string; message?: string }>();
  useEffect(() => {
    if (!where?.trim()) return;
    let live = true;
    const timer = setTimeout(() => {
      api.get<unknown>('/admin/v1/traces', { q: where, limit: 1 }).then(
        () => live && setAnswer({ where }),
        (err: unknown) => live && setAnswer({ where, message: err instanceof ApiError && err.status === 400 ? err.message : undefined }),
      );
    }, WHERE_WAIT);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [where]);
  return where?.trim() && answer?.where === where && answer.message ? `The filter does not parse: ${answer.message}` : undefined;
}

const casesText = (d: Dataset) => `${count(d.cases)} ${d.cases === 1 ? 'case' : 'cases'}: ${count(d.dev)} dev, ${count(d.holdout)} held out`;

// fits says a dataset can feed a suite: a set of cases, of the suite's operation for calls (any
// operation while none is picked), of the same subject for traces and sessions.
function fits(d: Dataset, subject: EvalSubject, operation: string | undefined): boolean {
  if (d.kind !== 'cases') return false;
  if (subject !== 'call') return d.subject === subject;
  return (d.subject ?? 'call') === 'call' && (!operation || d.operation === operation);
}

// DatasetField picks the suite's dataset from the datasets that fit it. Required for calls, optional
// for traces and sessions.
function DatasetField({ draft, set, error }: { draft: SuiteSpec; set(next: SuiteSpec): void; error?: string }) {
  const subject = subjectOf(draft);
  const operation = subject === 'call' ? draft.operation : undefined;
  const list = useSharedGet<DatasetList>(DATASETS);
  const options = useMemo<Option[]>(
    () => (list.data?.datasets ?? []).filter((d) => fits(d, subject, operation)).map((d) => ({ value: d.name, hint: casesText(d) })),
    [list.data, subject, operation],
  );
  const words = SUBJECTS.find((s) => s.value === subject)?.words ?? subject;
  const none = list.data && !options.length ? (operation ? `No dataset for ${operation} yet.` : `No dataset of ${words} yet.`) : undefined;
  const failed = list.error !== undefined
    ? `The list could not be read: ${list.error instanceof ApiError ? list.error.message : 'something went wrong'}. Type a name instead.`
    : undefined;
  return (
    <OptionalField label="Dataset" optional={subject !== 'call'} data-field="dataset" error={error}
      hint={none && <><span>{none}</span> <a href={href('datasets')}>Open Datasets</a></>}>
      <Combobox value={draft.dataset ?? null} options={options} placeholder="Pick a dataset" clearable={subject !== 'call'} allowCustom={!!failed}
        loading={list.loading && !list.data} emptyText={failed ?? none ?? 'No dataset matches.'}
        onChange={(v) => set(patch(draft, { dataset: v ?? undefined }))} />
    </OptionalField>
  );
}
