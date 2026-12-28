// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges list's bulk actions: set the model, max tokens and temperature of many judges at once, rename one,
// delete many. Each drawer reviews the server's dry run of the change set before one button applies it. Every
// write of a judge is a new version, and a new version starts uncalibrated.
import { type ReactElement, useState } from 'react';
import type { ApiObject } from '../../api/types';
import { deleteWrite, howMany, patchWrite, sendWrites } from '../../lib/changeSets';
import { andList, code } from '../../lib/describeChange';
import { count, units } from '../../lib/format';
import { useObjects } from '../../lib/objects';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { Combobox } from '../../ui/Combobox';
import { NumberField, Select } from '../../ui/form';
import { Field } from '../../ui/kit';
import { renameAction } from '../../ui/RenameDrawer';
import type { JudgeObject } from './judges';
import './judges-bulk.css';

export type TempMode = 'leave' | 'default' | 'set';
export interface JudgeEdit { model: string | null; maxTokens: number | null; tempMode: TempMode; temp: number | null }

const NO_EDIT: JudgeEdit = { model: null, maxTokens: null, tempMode: 'leave', temp: null };
// The drawer names this many of the ticked judges, then "and N more".
const SHOWN = 12;
const asObject = (j: JudgeObject) => j as unknown as ApiObject; // the generated Object leaves spec open

// runsOne is true for a judge that runs one model: a runner or a panel judge names no model of its own, and the
// server takes exactly one of model, runner and panel.
const runsOne = (j: JudgeObject) => !!j.spec.model;

// judgePatch is the merge patch e makes of j's spec: only the fields e changes. The model reaches only a judge
// that runs one model. The model's default temperature removes the key, so the judge sends none.
export function judgePatch(j: JudgeObject, e: JudgeEdit): Record<string, unknown> {
  const p: Record<string, unknown> = {};
  if (e.model !== null && runsOne(j)) p.model = e.model;
  if (e.maxTokens !== null) p.max_tokens = e.maxTokens;
  if (e.tempMode === 'default') p.temperature = null;
  if (e.tempMode === 'set' && e.temp !== null) p.temperature = e.temp;
  return p;
}

// judgeProblem holds the review back: the server's own bounds (internal/core/eval_validate.go), or no change.
export function judgeProblem(e: JudgeEdit): string | undefined {
  if (e.maxTokens !== null && (!Number.isInteger(e.maxTokens) || e.maxTokens < 1)) return 'Max tokens is a whole number above 0.';
  if (e.tempMode === 'set' && (e.temp === null || e.temp < 0 || e.temp > 2)) return 'Temperature is from 0 to 2.';
  if (e.model === null && e.maxTokens === null && e.tempMode === 'leave') return 'Change at least one field.';
  return undefined;
}

// judgeEditWords is what e sets, in words for the set's title and the banner: ["max tokens to 400", "temperature to 0"].
// named writes the model's name: as it is for the title, in backticks for the banner, which draws it as a name, in the text face.
export function judgeEditWords(e: JudgeEdit, named: (name: string) => string = (n) => n): string[] {
  const w: string[] = [];
  if (e.model !== null) w.push(`the model to ${named(e.model)}`);
  if (e.maxTokens !== null) w.push(`max tokens to ${count(e.maxTokens)}`);
  if (e.tempMode === 'set' && e.temp !== null) w.push(`temperature to ${units(e.temp)}`);
  if (e.tempMode === 'default') w.push("the model's default temperature");
  return w;
}


// Names lists judge or model names, each a name in the text face (the kit's .nm), the first SHOWN of them, then
// "and N more".
function Names({ names }: { names: string[] }) {
  const more = names.length - SHOWN;
  return (
    <>
      {names.slice(0, SHOWN).map((n, i) => <span key={n}>{i > 0 && ', '}<span className="nm">{n}</span></span>)}
      {more > 0 && ` and ${count(more)} more`}
    </>
  );
}

// Now is what a judge sends today: "small-2, 300 max tokens, the model's temperature". Its model's name is a name,
// in the text face as a name is everywhere; a runner is no object of the project, and its id is in the code font.
function Now({ j }: { j: JudgeObject }) {
  const s = j.spec;
  const runs = s.model ? <span className="nm">{s.model}</span> : s.runner ? <>runner <span className="mono">{s.runner}</span></> : <>panel <Names names={s.panel ?? []} /></>;
  return (
    <>
      {runs}
      {s.max_tokens ? `, ${count(s.max_tokens)} max tokens` : ''}
      {s.temperature === undefined || s.temperature === null ? ", the model's temperature" : `, temperature ${units(s.temperature)}`}
    </>
  );
}

export function EditJudgesDrawer({ picked, onClose, onApplied }: ActionProps<JudgeObject>): ReactElement {
  const [e, setE] = useState<JudgeEdit>(NO_EDIT);
  const set = (p: Partial<JudgeEdit>) => setE((cur) => ({ ...cur, ...p }));
  const models = useObjects('model');
  const writes = picked.map((j) => ({ j, patch: judgePatch(j, e) })).filter((w) => Object.keys(w.patch).length > 0);
  const skipped = e.model !== null ? picked.filter((j) => !runsOne(j)).map((j) => j.name) : [];
  const problem = judgeProblem(e) ?? (writes.length === 0 ? 'None of these judges runs one model, so none takes a model.' : undefined);
  const noun = howMany(picked.length, 'judge');
  const words = judgeEditWords(e);
  return (
    <BulkDrawer title="Edit settings" noun={noun} problem={problem}
      send={sendWrites(writes.map((w) => patchWrite(asObject(w.j), w.patch)), words.length ? `Set ${andList(words)} on ${howMany(writes.length, 'judge')}` : undefined)}
      onClose={onClose}
      onApplied={(res) => onApplied(res, `Set ${andList(judgeEditWords(e, code))} on ${howMany(res.changes.length, 'judge')}.`)}>
      <div className="jb-now">
        <div className="jb-lbl">Now</div>
        <ul>
          {picked.slice(0, SHOWN).map((j) => <li key={j.name}><span className="nm">{j.name}</span> <span className="muted"><Now j={j} /></span></li>)}
        </ul>
        {picked.length > SHOWN && <p className="muted">and {count(picked.length - SHOWN)} more</p>}
      </div>
      <Field label="Model" hint="The model that grades. Only a judge that runs one model takes it.">
        <Combobox value={e.model} onChange={(v) => set({ model: v })} clearable placeholder="Leave as is" loading={models.loading}
          options={(models.data ?? []).map((m) => ({ value: m.name }))} />
      </Field>
      {skipped.length > 0 && (
        <p className="jb-hint">A judge that runs a panel or a runner takes no model. Left as is: <Names names={skipped} />.</p>
      )}
      <Field label="Max tokens" hint="The most the judge may write per answer it grades.">
        <NumberField value={e.maxTokens} onChange={(v) => set({ maxTokens: v })} integer min={1} placeholder="Leave as is" />
      </Field>
      <Field label="Temperature">
        <Select<TempMode> value={e.tempMode} onChange={(v) => set({ tempMode: v })} options={[
          { value: 'leave', label: 'Leave as is' },
          { value: 'default', label: "The model's default" },
          { value: 'set', label: 'Set a temperature' },
        ]} />
      </Field>
      {e.tempMode === 'set' && (
        <Field label="Temperature to send" hint="0 grades the same answer the same way each time.">
          <NumberField value={e.temp} onChange={(v) => set({ temp: v })} min={0} max={2} step={0.1} />
        </Field>
      )}
      <p className="jb-note">A changed judge gets a new version, which starts uncalibrated: its scores are shown, never counted, until it is calibrated again.</p>
    </BulkDrawer>
  );
}

export function DeleteJudgesDrawer({ picked, onClose, onApplied }: ActionProps<JudgeObject>): ReactElement {
  const noun = howMany(picked.length, 'judge');
  return (
    <BulkDrawer title="Delete" noun={noun} danger
      send={sendWrites(picked.map((j) => deleteWrite(asObject(j))), `Delete ${noun}`)}
      applyLabel={(n) => `Delete ${howMany(n, 'judge')}`}
      onClose={onClose}
      onApplied={(res) => onApplied(res, `Deleted ${howMany(res.changes.length, 'judge')}.`)}>
      <p className="jb-p">
        Deletes <Names names={picked.map((j) => j.name).sort()} />. {picked.length === 1 ? 'Its' : 'Their'} scores and calibrations stay. A judge a suite still names
        cannot be deleted: change the suite first.
      </p>
    </BulkDrawer>
  );
}

// judgeActions is the judges list's bar, in this order. Rename is the shared rename drawer: one judge or many,
// with every suite that names them.
export function judgeActions(): ListAction<JudgeObject>[] {
  return [
    { key: 'edit', label: 'Edit settings', Drawer: (p) => <EditJudgesDrawer {...p} /> },
    renameAction<JudgeObject>({ target: (j) => ({ kind: 'judge', name: j.name }) }),
    { key: 'delete', label: 'Delete', icon: 'trash', danger: true, Drawer: (p) => <DeleteJudgesDrawer {...p} /> },
  ];
}
