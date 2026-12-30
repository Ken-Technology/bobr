// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The drawer that creates and edits a rubric: what it grades and its instructions, its questions with
// their choices and scores, its failure codes and the bar a judge must reach before it may gate. Every
// change goes through patch, so a field the form does not show (min_kappa: null from bobr apply, say) is
// written back as it was. The review says the change in the form's words, names the judges it reaches and
// warns about what the server takes but a person should know, such as a question with no text. New rubric
// (on Evals > Labels) and Edit rubric (on a label queue and on a judge's What it judges card) open it in place.
import { type ReactElement, useId, useState } from 'react';
import type { ApiObject } from '../../api/types';
import { editRole, patch, unlessDefault, useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { NumberField, RowList, Section, Switch, Term, TextArea } from '../../ui/form';
import { Button, ErrorState, Field, Panel, Segmented } from '../../ui/kit';
import { type FormContext, ObjectEditor } from '../../ui/ObjectEditor';
import type { JudgeObject, RubricSpec } from './judges';
import {
  type Bar, type Choice, type Code, type Criterion, describeRubric, noText, percentOf, rubricMissing, rubricNotice, rubricProblem, rubricWarnings,
  type Subject, SUBJECTS, usedBy,
} from './rubric';
import { Missing } from './Missing';
import './rubric-form.css';

const NAME_HINT = 'Lowercase letters, digits, dots, dashes and underscores. It cannot change later.';
const KAPPA_HELP = 'A measure of agreement that discounts agreeing by chance: 1 is perfect, 0 is chance.';
const yesNo = (): Choice[] => [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }];
// A new rubric starts with one question, helpful, answered yes (1) or no (0); its text is the person's.
const INITIAL: RubricSpec = { criteria: [{ name: 'helpful', question: '', choices: yesNo() }] };

const path = (name: string) => `/admin/v1/objects/rubric/${encodeURIComponent(name)}`;
// distinct is the messages that are set, each once, in order.
const distinct = (messages: (string | undefined)[]) => [...new Set(messages.filter((m): m is string => !!m))];

// rubricReady says a new rubric's required fields are filled: it asks a question, and each question has its name.
// rubricMissing (rubric.ts) names what is not, which the form says in words while the button is held.
const rubricReady = (d: RubricSpec) => rubricMissing(d).length === 0;

// RubricEditor edits the rubric called name, or creates one when name is absent. Delete is offered when
// onDeleted is given.
export function RubricEditor({ name, onClose, onSaved, onDeleted }: {
  name?: string;
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  const titleId = useId();
  const object = useApi<ApiObject>(name === undefined ? null : path(name));
  const judges = useObjects('judge');
  if (name !== undefined && !object.data) {
    return (
      <Panel size="wide" modal initialFocus="title" className="oe" aria-labelledby={titleId} onClose={onClose}
        title={<span id={titleId} className="oe-title"><span className="oe-kind">rubric</span> <span className="oe-name">{name}</span></span>}>
        <div className="oe-scroll">
          {object.error ? <ErrorState error={object.error} onRetry={object.reload} /> : <p className="rb-quiet">Loading the rubric</p>}
        </div>
      </Panel>
    );
  }
  const users = name === undefined ? [] : usedBy(name, (judges.data ?? []) as unknown as JudgeObject[]);
  return (
    <ObjectEditor<RubricSpec> kind="rubric" noun="rubric" object={object.data} wide initial={INITIAL} nameHint={NAME_HINT} ready={rubricReady}
      problem={rubricProblem} describe={describeRubric} onClose={onClose} onSaved={onSaved} onDeleted={onDeleted}
      notice={(before, after) => {
        const said = [rubricNotice(before, after, users), ...rubricWarnings(after)].filter((t): t is string => !!t);
        return said.length > 0 && <>{said.map((t) => <p key={t}>{t}</p>)}</>;
      }}>
      {(draft, set, ctx) => <RubricForm draft={draft} set={set} ctx={ctx} />}
    </ObjectEditor>
  );
}

interface FormProps { draft: RubricSpec; set(next: RubricSpec): void; ctx: FormContext<RubricSpec> }

function RubricForm({ draft, set, ctx }: FormProps) {
  const { stored, errorFor } = ctx;
  const id = useId();
  const criteria = draft.criteria ?? [];
  const storedCriteria = Array.isArray(stored?.criteria) ? stored.criteria : [];
  const codes = draft.codes ?? [];
  const bar = draft.calibration ?? {};
  // setBar changes the bar's fields; a field set to undefined is removed, and so is an empty bar.
  const setBar = (changes: Partial<Bar>) => {
    const next = patch(bar, changes);
    set(patch(draft, { calibration: Object.keys(next).length ? next : undefined }));
  };
  const codeErrors = distinct(codes.map((_, i) => errorFor(`codes.${i}.key`)));

  return (
    <div className="rb-form">
      {/* A new rubric says what Review and create still waits for, where a person reads it. */}
      {ctx.isNew && <Missing parts={[...(ctx.name.trim() ? [] : ['a name']), ...rubricMissing(draft)]} />}
      <Section title="What it grades">
        <div className="field" data-field="subject">
          <span className="rb-l" aria-hidden="true">It grades</span>
          <Segmented<Subject> label="It grades" className="rb-seg" value={draft.subject ?? 'call'} options={SUBJECTS} aria-describedby={`${id}-subj`}
            onChange={(v) => set(patch(draft, { subject: unlessDefault(stored, 'subject', v, 'call') }))} />
          <div className="field-hint" id={`${id}-subj`}>A judge of this rubric grades this kind of answer, and only suites of the same kind can use it.</div>
        </div>
        <Field label="Instructions" hint="Read by the judge and shown to people who label. Say what to judge and what to ignore." data-field="instructions"
          error={errorFor('instructions')}>
          <TextArea value={draft.instructions ?? ''} rows={2} placeholder="For example: judge only the reply to the customer's last message."
            onChange={(v) => set(patch(draft, { instructions: v === '' ? undefined : v }))} />
        </Field>
      </Section>

      <Section title="Questions" hint="Each question is answered with one of its choices. A choice's score, from 0 to 1, is what it counts in a case's score.">
        <div className="rb-qs-f" data-field="criteria">
          <RowList<Criterion> className="rb-qs" rows={criteria} label="Questions" addLabel="Add a question" reorder min={1}
            blank={() => ({ name: '', question: '', choices: yesNo() })}
            onChange={(next) => set(patch(draft, { criteria: next }))}
            render={(c, setC, i) => (
              <Question c={c} set={setC} i={i} errorFor={errorFor} stored={storedCriteria.find((q) => q.name === c.name)} />
            )} />
          {errorFor('criteria') && <div className="field-err">{errorFor('criteria')}</div>}
        </div>
      </Section>

      <Section title="Failure codes"
        hint="Tags that say why an answer is bad. People and the judge attach them, and runs count them, so you see what fails most.">
        <div className="rb-codes-f" data-field="codes">
          {codes.length ? (
            <div className="rb-code rb-head" aria-hidden="true"><span>Code</span><span>What it means</span></div>
          ) : (
            <p className="rb-quiet">No codes. Add one when people keep writing the same reason.</p>
          )}
          <RowList<Code> rows={codes} label="Failure codes" addLabel="Add a code" blank={() => ({ key: '' })}
            onChange={(next) => set(patch(draft, { codes: unlessDefault(stored, 'codes', next, []) }))}
            render={(k, setK, i) => {
              const err = errorFor(`codes.${i}.key`);
              return (
                <div className="rb-code">
                  <div data-field={`codes.${i}.key`}>
                    <input className="input mono" aria-label={`Code ${i + 1}`} placeholder="invented_fact" value={k.key ?? ''} autoComplete="off"
                      spellCheck={false} aria-invalid={err ? true : undefined} aria-describedby={err ? `${id}-code-err` : undefined}
                      onChange={(e) => setK(patch(k, { key: e.target.value }))} />
                  </div>
                  <input className="input" aria-label={`What it means ${i + 1}`} placeholder="optional" value={k.description ?? ''} autoComplete="off"
                    onChange={(e) => setK(patch(k, { description: e.target.value === '' ? undefined : e.target.value }))} />
                </div>
              );
            }} />
          {codeErrors.length > 0 && (
            <div className="field-err" id={`${id}-code-err`}>{codeErrors.map((m) => <div key={m}>{m}</div>)}</div>
          )}
        </div>
      </Section>

      <Section title="Before it may gate" hint="The bar a judge must reach against people's labels before its scores can block a release.">
        <div className="rb-bar" data-field="calibration">
          <Field label="Labels needed" hint="Held-out labels for each question. 30 is enough to tell a good judge from a coin." data-field="calibration.min_labels"
            error={errorFor('calibration.min_labels')}>
            <NumberField value={bar.min_labels ?? null} integer min={0} unit="labels" placeholder="30"
              onChange={(v) => setBar({ min_labels: v ?? undefined })} />
          </Field>
          <KappaField value={bar.min_kappa ?? null} error={errorFor('calibration.min_kappa')} onChange={(v) => setBar({ min_kappa: v ?? undefined })} />
          <Field label="Labelled twice" hint="The share a second person labels, to see how often people agree with each other."
            data-field="calibration.double_label_share" error={errorFor('calibration.double_label_share')}>
            <NumberField value={bar.double_label_share == null ? null : percentOf(bar.double_label_share)} min={0} max={100} unit="%" placeholder="0"
              onChange={(v) => setBar({ double_label_share: v === null ? undefined : Number((v / 100).toFixed(8)) })} />
          </Field>
        </div>
      </Section>
    </div>
  );
}

// Question is one question's card: its name, its text, its choices and scores, whether they are in
// order and its weight. stored is the saved question of the same name, if any.
function Question({ c, set, i, errorFor, stored }: {
  c: Criterion;
  set(next: Criterion): void;
  i: number;
  errorFor(field: string): string | undefined;
  stored?: Criterion;
}) {
  const id = useId();
  const at = `criteria.${i}`;
  const choices = c.choices ?? [];
  const keyError = (j: number) => errorFor(`${at}.choices.${j}.key`);
  const scoreError = (j: number) => errorFor(`${at}.choices.${j}.score`);
  const choiceErrors = distinct([errorFor(`${at}.choices`), ...choices.flatMap((_, j) => [keyError(j), scoreError(j)])]);
  const note = `${id}-ch`;
  // On writes ordinal: true; off removes it, unless the saved question names it as false.
  const setOrdinal = (on: boolean) => set(patch(c, { ordinal: on ? true : stored?.ordinal === false ? false : undefined }));
  return (
    <div className="rb-q" role="group" aria-label={`Question ${i + 1}`}>
      <Field label="Name" hint="Short, as it shows in scores: helpful, on_topic." className="rb-q-name" data-field={`${at}.name`} error={errorFor(`${at}.name`)}>
        <input className="input mono" value={c.name ?? ''} autoComplete="off" spellCheck={false} onChange={(e) => set(patch(c, { name: e.target.value }))} />
      </Field>
      {/* A question with no text is saved as the server takes it; the hint warns what it means. */}
      <Field label="Question" data-field={`${at}.question`} error={errorFor(`${at}.question`)} className={noText(c) ? 'rb-q-empty' : undefined}
        hint={noText(c) ? `No question text: the judge and the people who label see only the name${c.name ? ` ${c.name}` : ''}.` : undefined}>
        <TextArea value={c.question ?? ''} rows={2} placeholder="Does the reply answer what the customer asked?"
          onChange={(v) => set(patch(c, { question: v }))} />
      </Field>
      <div className="field" data-field={`${at}.choices`}>
        <span className="rb-l" aria-hidden="true">Choices</span>
        {choices.length > 0 && <div className="rb-ch rb-head" aria-hidden="true"><span>Answer</span><span>Score</span></div>}
        <RowList<Choice> rows={choices} label="Choices" addLabel="Add a choice" reorder min={2} aria-describedby={note}
          blank={() => ({ key: '' }) as Choice}
          onChange={(next) => set(patch(c, { choices: next }))}
          render={(ch, setCh, j) => (
            <div className="rb-ch">
              <div data-field={`${at}.choices.${j}.key`}>
                <input className="input mono" aria-label={`Answer ${j + 1}`} value={ch.key ?? ''} autoComplete="off" spellCheck={false}
                  aria-invalid={keyError(j) ? true : undefined} aria-describedby={keyError(j) ? note : undefined}
                  onChange={(e) => setCh(patch(ch, { key: e.target.value }))} />
              </div>
              <div data-field={`${at}.choices.${j}.score`}>
                <NumberField aria-label={`Score ${j + 1}`} value={typeof ch.score === 'number' ? ch.score : null} min={0} max={1} step={0.05}
                  aria-invalid={scoreError(j) ? true : undefined} aria-describedby={scoreError(j) ? note : undefined}
                  onChange={(v) => setCh(patch(ch, { score: v ?? undefined }))} />
              </div>
            </div>
          )} />
        {choiceErrors.length
          ? <div className="field-err" id={note}>{choiceErrors.map((m) => <div key={m}>{m}</div>)}</div>
          : <div className="field-hint" id={note}>At least two. 1 is the best answer, 0 the worst.</div>}
      </div>
      <div className="rb-q-f">
        <Switch label="The choices are in order" data-field={`${at}.ordinal`} checked={!!c.ordinal}
          hint="From worst to best. bobr then counts a near miss as closer than a far one when it compares the judge with people."
          onChange={setOrdinal} />
        <Field label="Weight" hint="How much this question counts against the others. Empty is 1." className="rb-q-w" data-field={`${at}.weight`}
          error={errorFor(`${at}.weight`)}>
          <NumberField value={c.weight ?? null} min={0} placeholder="1" onChange={(v) => set(patch(c, { weight: v ?? undefined }))} />
        </Field>
      </div>
    </div>
  );
}

// KappaField is Agreement needed, whose hint explains the word kappa. Field's hint is plain text, so it
// is drawn here the way Field draws one: the label names the input, the hint or the error describes it.
function KappaField({ value, error, onChange }: { value: number | null; error?: string; onChange(v: number | null): void }) {
  const id = useId();
  const note = `${id}-note`;
  return (
    <div className="field" data-field="calibration.min_kappa">
      <label htmlFor={id}>Agreement needed</label>
      <NumberField id={id} aria-describedby={note} aria-invalid={error ? true : undefined} value={value} min={-1} max={1} step={0.05} unit="of 1"
        placeholder="0.60" onChange={onChange} />
      {error ? <div id={note} className="field-err">{error}</div> : (
        <div id={note} className="field-hint">
          <Term help={KAPPA_HELP}>Kappa</Term> between the judge and people, at its lower bound. 0.6 is a common bar.
        </div>
      )}
    </div>
  );
}

// NewRubricButton opens the drawer on a new rubric, for a role that may write rubrics, and opens the new
// rubric's label queue once it is saved.
export function NewRubricButton(): ReactElement | null {
  const session = useSession();
  const [open, setOpen] = useState(false);
  if (!can(session, editRole('rubric'))) return null;
  const close = () => setOpen(false);
  return (
    <>
      <Button size="sm" icon="plus" onClick={() => setOpen(true)}>New rubric</Button>
      {open && (
        <div className="rb-host">
          <RubricEditor onClose={close} onSaved={(o) => {
            close();
            navigate(href('labels', o.name));
          }} />
        </div>
      )}
    </>
  );
}

// EditRubricLink opens the drawer on a stored rubric, read by name, for a role that may write rubrics. onSaved
// gets the new version, so the page reads itself again. With onDeleted the drawer offers Delete; without it
// (a judge's page: its judge uses the rubric, so the server refuses) it does not. The drawer is drawn inside a
// header (Panel has no portal), so .rb-host gives it back the page's alignment and text size.
export function EditRubricLink({ name, onSaved, onDeleted }: {
  name: string;
  onSaved?(o: ApiObject): void;
  onDeleted?(): void;
}): ReactElement | null {
  const session = useSession();
  const [open, setOpen] = useState(false);
  if (!can(session, editRole('rubric'))) return null;
  const close = () => setOpen(false);
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>Edit rubric</Button>
      {open && (
        <div className="rb-host">
          <RubricEditor name={name} onClose={close}
            onSaved={(o) => {
              close();
              onSaved?.(o);
            }}
            onDeleted={onDeleted && (() => {
              close();
              onDeleted();
            })} />
        </div>
      )}
    </>
  );
}
