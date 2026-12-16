// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Editing a suite from the app. EditSuiteButton sits in each row of the Suites tab and opens SuiteEditor, the
// suite's form in ObjectEditor's wide drawer: what it tests (calls, agent traces or sessions; the operation,
// the dataset, the trace filter, the cases the gate counts and how many times each case runs), then its
// checks, one line each. NewSuiteButton sits in the tab's header and draws nothing yet: bobr refuses a suite
// with no checks, and this form does not add checks yet. Both need the role a suite write needs. Every change
// goes through patch, so a field the form does not show (the checks, the pass mark, the gate's limits, what
// the suite guards, live scoring, or a key the form does not know) is written back as it was. A trace filter
// is checked as the Traces page checks its own: the server's trace list reads it, and a filter it refuses
// shows its message under the field and holds the review. Styled by suite-editor.css.
import { type ReactElement, useEffect, useMemo, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject } from '../../api/types';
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
import type { SuiteSpec } from './evals';
import { OptionalField } from './OptionalField';
import {
  CHECK_TYPES, checkSummary, type EvalSplit, type EvalSubject, type GateSpec, type Scorer, SPLITS, SUBJECTS, subjectOf, suiteProblems,
} from './suite';
import './suite-editor.css';

type Dataset = components['schemas']['Dataset'];
type DatasetList = components['schemas']['DatasetList'];

export interface NewSuiteButtonProps { onSaved(o: ApiObject): void }
export interface EditSuiteButtonProps { suite: ApiObject; onSaved(o: ApiObject): void }

const DATASETS = '/admin/v1/eval/datasets';
// WHERE_WAIT is how long the form waits after the last key before it asks whether the filter parses.
const WHERE_WAIT = 400;

// NewSuiteButton is where a new suite will start. bobr refuses a suite with no checks, and this form does not
// add checks yet, so it draws nothing.
export function NewSuiteButton(_props: NewSuiteButtonProps): ReactElement | null {
  return null;
}

// EditSuiteButton opens the editor on a stored suite, for a role that may write suites. A delete reaches
// onSaved too, with the suite marked deleted, so the list reads itself again. The drawer is drawn in the
// table's right-aligned actions cell (Panel has no portal), so .se-host gives it back the page's alignment
// and text size, which it would otherwise inherit from the cell.
export function EditSuiteButton({ suite, onSaved }: EditSuiteButtonProps): ReactElement | null {
  const session = useSession();
  const [open, setOpen] = useState(false);
  if (!can(session, editRole('suite'))) return null;
  const close = () => setOpen(false);
  return (
    <>
      <Button size="sm" variant="ghost" aria-label={`Edit ${suite.name}`} onClick={() => setOpen(true)}>Edit</Button>
      {open && (
        <div className="se-host">
          <SuiteEditor object={suite} onClose={close}
            onSaved={(o) => {
              close();
              onSaved(o);
            }}
            onDeleted={() => {
              close();
              onSaved({ ...suite, deleted: true });
            }} />
        </div>
      )}
    </>
  );
}

// SuiteEditor edits a stored suite. onSaved gets the saved suite; Delete is offered when onDeleted is given.
// ObjectEditor's initial is the spec a new object starts from; a stored suite starts from its own.
export function SuiteEditor({ object, onClose, onSaved, onDeleted }: {
  object: ApiObject;
  onClose(): void;
  onSaved(o: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  return (
    <ObjectEditor<SuiteSpec> kind="suite" noun="suite" object={object} wide initial={object.spec as unknown as SuiteSpec}
      problem={suiteProblems} onClose={onClose} onSaved={onSaved} onDeleted={onDeleted}>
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
  return (
    <div className="se-form">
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
        hint="Each check scores an answer from 0 to 1, in this order. This form does not change them yet: saving keeps them as they are.">
        <CheckList scorers={scorers} />
      </Section>

      <p className="se-rest">
        This form does not show the pass mark, the gate's limits, what the suite guards or live scoring yet. Saving keeps what the suite has for them.
      </p>
    </div>
  );
}

// CasesFields are the cases this suite runs: the cases the gate counts, only some of them and the seed that
// picks them (gate.split, gate.sample and gate.seed, which bobr eval gate reads), and how many times each case
// runs (repeats, the default of every run). An empty gate is removed, so a suite that had none keeps the
// server's gate. A gate on held-out cases of a dataset with none can only answer undecided: a warning says so.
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

// CheckList is the suite's checks in the order they run, one line each: its name, its type and what it passes
// on. This form does not change them: they are written back as they are.
function CheckList({ scorers }: { scorers: Scorer[] }): ReactElement {
  if (!scorers.length) return <p className="se-quiet">No checks yet.</p>;
  return (
    <ol className="se-list">
      {scorers.map((c, i) => (
        <li key={`${i}:${c.name}`}>
          <span className="mono se-lname">{c.name}</span>
          <span className="se-ltype">{CHECK_TYPES[c.type]?.label ?? String(c.type)}</span>
          <span className="se-lsum">{checkSummary(c)}</span>
        </li>
      ))}
    </ol>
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
