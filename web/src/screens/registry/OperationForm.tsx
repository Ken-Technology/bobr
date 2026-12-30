// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The drawer that creates, edits and deletes an operation. The form opens on its group, its type and the model
// its calls run on; the rest folds, each fold open where the operation sets a value or the review finds a
// problem: the other settings of the shared settings form, its variants as a table of weights, each with
// settings of its own, and whether it is sensitive, refuses batch jobs, and the model its calls run on when a
// budget runs out. The editor checks the change with a dry run, says it in sentences, and saves the whole
// operation, with an optional note, at the version it opened. Styled by operation-form.css.
import './operation-form.css';
import { Fragment, type ReactElement, useEffect, useId, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import type { components } from '../../api/schema';
import type { ApiObject, GroupSpec, ModelSpec, OperationSpec, Settings, Variant } from '../../api/types';
import { percent } from '../../lib/format';
import { NAME, patch, specKey, unlessDefault } from '../../lib/objects';
import { operationRefusals, type Refused } from '../../lib/thinking';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { NOT_SET, NumberField, Section, Select, Switch } from '../../ui/form';
import { Button, Field, Icon, IconButton } from '../../ui/kit';
import { type FormContext, type Problem } from '../../ui/formContext';
import { ObjectEditor } from '../../ui/ObjectEditor';
import { ModelPicker, ObjectPicker } from '../../ui/pickers';
import { offeredTemplates, OPERATION_TEMPLATES, type OperationTemplate } from './operationTemplates';
import {
  byName, levelSource, ownSettings, refusalProblem, refusalProblems, type Registry, SETTING_KEYS, type SettingKey, specOf,
} from './registry';
import { SETTING_LABEL, settingText } from './Settings';
import { FoldSection, inheritedFor, settingsFields, SettingsForm } from './SettingsForm';
import { TemplateStart } from './TemplateStart';

type OperationType = OperationSpec['type'];

const NAME_HINT = 'The name your app sends with each call, like support.reply.';
const INITIAL: OperationSpec = { group: '', type: 'chat' };
const MAX_WEIGHT = 1_000_000;
const UNSORTED = 'unsorted'; // the group the gateway puts an operation in that it adds on a first call

const HINT = {
  group: 'Operations in a group share its settings.',
  type: 'Only a model that lists this type can serve it.',
  sensitive: "Never store this operation's text. Turning it on deletes the text already stored for it; turning it off later does not bring "
    + 'it back. Needs the admin role.',
  no_batch: 'Batch jobs, files and plans for this operation are refused.',
  budget_model: 'Calls run on this model when a budget is spent and no budget names its own. Needs the admin role.',
  weight: 'A weight is a share of the calls, against the sum of the weights. At 0 a variant gets no calls unless a caller names it.',
};

// TYPE_LABEL names each type in words, in the order of the Type list.
export const TYPE_LABEL: Record<OperationType, string> = {
  chat: 'Chat',
  embedding: 'Embedding',
  rerank: 'Rerank',
  transcription: 'Transcription (speech to text)',
  speech: 'Speech (text to speech)',
  image: 'Image',
  video: 'Video',
  ocr: 'OCR (text from images)',
  evaluation: 'Evaluation',
  external: 'External',
  realtime: 'Realtime',
};
const TYPE_OPTIONS = (Object.keys(TYPE_LABEL) as OperationType[]).map((value) => ({ value, label: TYPE_LABEL[value] }));

// The settings the variants table names only, as set: whole blocks with no one-line value.
const BLOCK_LABEL: Record<string, string> = {
  cache: 'Cache', privacy: 'Privacy', picks: 'Picks', tenant_keys: 'Tenant keys', flex: 'Flex lane', eval_gate: 'Eval gate',
};

const weightOf = (v: Variant) => (typeof v.weight === 'number' ? v.weight : 0);
const sumOf = (vs: Variant[]) => vs.reduce((n, v) => n + weightOf(v), 0);
const shareText = (v: Variant, sum: number) => (sum > 0 ? percent(weightOf(v) / sum) : '0%');
const onOff = (b: boolean | undefined) => (b ? 'on' : 'off');
const groupHint = (o: ApiObject) => {
  const m = specOf<GroupSpec>(o).settings?.model;
  return m ? `model ${m}` : undefined;
};

// ownParts is what a variant sets, a part each: a setting's name and its value in words ("Thinking", "high"), with
// the setting itself (own) for the operation page's A/B card, which links the model, the vendors and the prompt it
// names. A block with no one-line value, and what the form does not draw, are said as set and have no own.
export function ownParts(s: Settings | undefined): { label: string; words: string; own?: readonly [SettingKey, unknown] }[] {
  const own = ownSettings(s)
    .filter(([k]) => !(k in BLOCK_LABEL))
    .map(([k, v]) => ({ label: k === 'capture' ? 'Capture' : SETTING_LABEL[k], words: k === 'capture' ? onOff(v as boolean) : settingText(k, v), own: [k, v] as const }));
  const rest = Object.entries(s ?? {})
    .filter(([k, v]) => ((k in BLOCK_LABEL) || !(SETTING_KEYS as string[]).includes(k)) && v !== undefined && v !== null && v !== '')
    .map(([k]) => BLOCK_LABEL[k] ?? 'other settings');
  return [...own, ...[...new Set(rest)].map((label) => ({ label, words: 'set' }))];
}

// ownText is ownParts as one text, "Thinking high, Model small-1", or "" when the variant sets nothing.
export function ownText(s: Settings | undefined): string {
  return ownParts(s).map((p) => `${p.label} ${p.words}`).join(', ');
}

// operationProblems is what the server would refuse in the draft, said before any request and all at once: an
// empty group, and variants with no name, a repeated name, a name that is no name (one already stored is kept
// as it is), a weight out of range, or weights adding up to 0. stored is the saved spec the draft is based on.
export function operationProblems(d: OperationSpec, stored: OperationSpec | undefined): Problem[] {
  const out: Problem[] = [];
  if (!d.group) out.push({ field: 'group', message: 'Pick the group this operation belongs to.' });
  else if (!NAME.test(d.group)) {
    out.push({ field: 'group', message: 'A group name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.' });
  }
  const kept = new Set((stored?.variants ?? []).map((v) => v.name));
  const vs = d.variants ?? [];
  const seen = new Set<string>();
  for (const [i, v] of vs.entries()) {
    const at = `variants.${i}`;
    if (!v.name) out.push({ field: `${at}.name`, message: `Name variant ${i + 1}, or remove it.` });
    else if (seen.has(v.name)) out.push({ field: `${at}.name`, message: `Two variants are named ${v.name}. Give each its own name.` });
    else if (!NAME.test(v.name) && !kept.has(v.name)) {
      out.push({ field: `${at}.name`, message: 'A variant name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.' });
    }
    if (v.name) seen.add(v.name);
    const w = weightOf(v);
    if (!Number.isInteger(w) || w < 0 || w > MAX_WEIGHT) out.push({ field: `${at}.weight`, message: 'A weight is a whole number from 0 to 1,000,000.' });
  }
  if (vs.length && sumOf(vs) <= 0) {
    out.push({ field: 'variants.0.weight', message: 'The weights must add up to more than 0: give at least one variant a weight.' });
  }
  return out;
}

let seq = 0;

// VariantTable is the variants, one row each: its name, weight, share of the calls and what it sets, with a
// Settings button that opens the variant's own settings form under its row, and Remove. An empty table writes
// no variants key; Add variant on it adds default and a new row, so half the calls keep the operation's settings.
// refused is the draft's thinking levels the server would refuse: a variant's own shows in its Own settings
// cell, live, as the review will hold it.
function VariantTable({ r, draft, set, ctx, admin, refused }: {
  r: Registry;
  draft: OperationSpec;
  set(next: OperationSpec): void;
  ctx: FormContext<OperationSpec>;
  admin: boolean;
  refused: Refused[];
}) {
  const uid = useId();
  const root = useRef<HTMLDivElement>(null);
  const rows = draft.variants ?? [];
  // Each row keeps its key when a row above it goes, so an open settings form and the focus stay with it.
  const [keys, setKeys] = useState(() => rows.map(() => ++seq));
  let ks = keys;
  if (ks.length !== rows.length) {
    ks = rows.map((_, i) => keys[i] ?? ++seq);
    setKeys(ks);
  }
  const [open, setOpen] = useState<number | null>(null);
  const sum = sumOf(rows);
  const inherited = inheritedFor(r, { level: 'variant', operation: draft });

  const write = (next: Variant[]) => set(patch(draft, { variants: next.length ? next : undefined }));
  const setRow = (i: number, v: Variant) => write(rows.map((x, j) => (j === i ? v : x)));
  const add = () => {
    const added: Variant[] = rows.length ? [{ name: '', weight: 1 }] : [{ name: 'default', weight: 1 }, { name: '', weight: 1 }];
    const nextKeys = [...ks, ...added.map(() => ++seq)];
    flushSync(() => {
      setKeys(nextKeys);
      write([...rows, ...added]);
    });
    root.current?.querySelector<HTMLInputElement>(`[data-row="${nextKeys.at(-1)}"] input`)?.focus();
  };
  const remove = (i: number) => {
    if (open === ks[i]) setOpen(null);
    flushSync(() => {
      setKeys(ks.filter((_, j) => j !== i));
      write(rows.filter((_, j) => j !== i));
    });
    // Focus goes to the next row's Remove, else the last one's, else Add variant.
    const left = [...(root.current?.querySelectorAll<HTMLButtonElement>('.of-rm') ?? [])];
    (left[i] ?? left[i - 1] ?? root.current?.querySelector<HTMLElement>('.of-add'))?.focus();
  };

  // Every problem the editor holds about a row shows under the table, once each, and each field it names
  // is marked and points at it.
  const errors = [...new Set(rows.flatMap((_, i) => [`variants.${i}.name`, `variants.${i}.weight`]).concat('variants')
    .map((f) => ctx.errorFor(f)).filter((m): m is string => !!m))];
  const hintId = `${uid}-hint`;
  const errId = `${uid}-err`;
  return (
    <div ref={root} className="of-vars" data-field="variants">
      {rows.length ? (
        <table className="of-vt" aria-label="Variants">
          <colgroup>
            <col />
            <col className="of-c-weight" />
            <col className="of-c-share" />
            <col />
            <col className="of-c-acts" />
          </colgroup>
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Weight</th>
              <th scope="col" className="of-num">Share</th>
              <th scope="col">Own settings</th>
              <th scope="col"><span className="of-sr">Actions</span></th>
            </tr>
          </thead>
          <tbody>
            {rows.map((v, i) => {
              const k = ks[i];
              const nameError = ctx.errorFor(`variants.${i}.name`);
              const weightError = ctx.errorFor(`variants.${i}.weight`);
              const own = ownText(v.settings);
              const isOpen = open === k;
              const ownId = `${uid}-own-${k}`;
              const levelField = `variants.${i}.settings.thinking`;
              const lacks = refused.find((x) => x.field === levelField);
              return (
                <Fragment key={k}>
                  <tr data-row={k} className={isOpen ? 'of-row on' : 'of-row'}>
                    <td className="of-name" data-k="Name" data-field={`variants.${i}.name`}>
                      <input className="input mono" value={v.name} autoComplete="off" spellCheck={false} aria-label={`Name of variant ${i + 1}`}
                        aria-invalid={nameError ? true : undefined} aria-describedby={nameError ? errId : undefined} placeholder="Name it"
                        onChange={(e) => setRow(i, { ...v, name: e.target.value })} />
                    </td>
                    <td className="of-weight" data-k="Weight" data-field={`variants.${i}.weight`}>
                      <NumberField aria-label={`Weight of variant ${i + 1}`} aria-describedby={weightError ? `${hintId} ${errId}` : hintId}
                        aria-invalid={weightError ? true : undefined}
                        value={typeof v.weight === 'number' ? v.weight : null} integer min={0} max={MAX_WEIGHT}
                        onChange={(w) => setRow(i, w === null ? patch(v, { weight: undefined }) : { ...v, weight: w })} />
                    </td>
                    <td className="of-share of-num" data-k="Share">{shareText(v, sum)}</td>
                    {/* The cell carries the level's field while the variant's form is closed, so the review scrolls to it. */}
                    <td className={own ? 'of-set' : 'of-set muted'} data-k="Own settings" data-field={isOpen ? undefined : levelField}>
                      {own || "Runs the operation's settings"}
                      {lacks && <div className="field-err">{refusalProblem(lacks).message}</div>}
                    </td>
                    <td className="of-acts">
                      <Button size="xs" className={isOpen ? 'of-tog on' : 'of-tog'} aria-label={`Settings of variant ${i + 1}`} aria-expanded={isOpen}
                        aria-controls={isOpen ? ownId : undefined} onClick={() => setOpen(isOpen ? null : k)}>
                        Settings
                      </Button>
                      <IconButton icon="trash" className="of-rm" label={`Remove variant ${i + 1}`} onClick={() => remove(i)} />
                    </td>
                  </tr>
                  {isOpen && (
                    <tr className="of-ownrow">
                      <td colSpan={5}>
                        <div id={ownId} className="of-own" role="group" aria-label={`Settings of variant ${v.name || i + 1}`}>
                          <SettingsForm value={v.settings} level="variant" inherited={inherited} admin={admin} disabled={ctx.readOnly}
                            path={`variants.${i}.settings`} errorFor={ctx.errorFor} group={draft.group} levelRefused={!!lacks}
                            stored={ctx.stored?.variants?.find((x) => x.name === v.name)?.settings ?? {}}
                            onChange={(s) => setRow(i, patch(v, { settings: s }))} />
                        </div>
                      </td>
                    </tr>
                  )}
                </Fragment>
              );
            })}
          </tbody>
        </table>
      ) : (
        <p className="of-empty">No variants: one variant named default gets every call.</p>
      )}
      {errors.length > 0 && <div className="field-err" id={errId}>{errors.map((m) => <div key={m}>{m}</div>)}</div>}
      {rows.length > 0 && <div id={hintId} className="field-hint">{HINT.weight}</div>}
      <Button size="sm" variant="ghost" icon="plus" className="of-add" onClick={add}>Add variant</Button>
    </div>
  );
}

// OperationEditor edits object, or creates an operation named in the form, in group when it is set (an empty
// group's New operation in this group). With onDeleted, a stored operation shows Delete; a refusal (an experiment
// or an override still names it) shows as the server says it. focus puts the focus on the thinking select, the
// variants or the model when the drawer opens, for the page's Change and Edit buttons on the Thinking, Model, A/B and
// Settings cards.
// A new operation with no fixed name starts on the template step: a card picks the template the form opens filled
// from (in group, else in unsorted, where an operation needs no group object), and Empty operation opens it empty.
// A template's form says beside its title which one it came from, and its note under its first fields. Review and create waits for a group and a type,
// which every template brings.
export function OperationEditor(p: {
  r: Registry;
  object?: ApiObject;
  name?: string;
  group?: string;
  focus?: 'model' | 'thinking' | 'variants';
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  const admin = can(useSession(), 'admin');
  const { r, object } = p;
  const root = useRef<HTMLDivElement>(null);
  // start is what a new operation starts from: undefined while the template step is open, then the template picked,
  // or 'scratch'. A stored operation, and one whose name is fixed (Register, from Ingest), has no step.
  const [start, setStart] = useState<OperationTemplate | 'scratch' | undefined>(object || p.name !== undefined ? 'scratch' : undefined);
  const running = useApi<components['schemas']['ExperimentList']>(
    object ? '/admin/v1/experiments' : null,
    object ? { operation: object.name, state: 'running' } : undefined,
  );
  const experiments = (running.data?.experiments ?? []).map((e) => e.name);

  useEffect(() => {
    if (!p.focus) return;
    const at = root.current?.querySelector<HTMLElement>(p.focus === 'thinking'
      ? '[data-field="settings.thinking"] select'
      : p.focus === 'model' ? '[data-field="settings.model"] :is(input, button)' : '.of-vars input, .of-vars button');
    at?.scrollIntoView?.({ block: 'center' });
    at?.focus({ preventScroll: true });
    // Once, when the drawer opens.
  }, []);

  const notice = (before: OperationSpec | undefined, after: OperationSpec) => {
    const lines: string[] = [];
    // A running experiment's arms are the variants: a change of any of them, its settings too, changes what it compares.
    if (specKey(before?.variants ?? []) !== specKey(after.variants ?? [])) {
      lines.push(...experiments.map((n) => `Experiment ${n} is running on this operation: changing variants or weights changes its split.`));
    }
    if (!before?.sensitive && after.sensitive) lines.push('Turning on sensitive deletes the text already stored for this operation.');
    return lines.length ? <div className="of-notes">{lines.map((l) => <p key={l}>{l}</p>)}</div> : undefined;
  };

  if (start === undefined) {
    // A template that needs a type of model is off, with the reason, until a model of the project lists it. While
    // the models are still being read none is off: the reason would not be known to be true.
    const offered = r.loading ? OPERATION_TEMPLATES
      : offeredTemplates(new Set<string>(r.models.flatMap((m) => specOf<ModelSpec>(m).types ?? [])));
    return (
      <TemplateStart title="New operation" icon="ops" question="What should it do?"
        lede="A template fills the form: the type, the thinking level, the token limit and the cache. Everything stays editable before you create it."
        templates={offered} onPick={(key) => setStart(offered.find((t) => t.key === key))}
        scratch="Empty operation" onScratch={() => setStart('scratch')} onClose={p.onClose} />
    );
  }
  const template = start === 'scratch' ? undefined : start;
  const initial: OperationSpec = template ? { ...template.initial, group: p.group || UNSORTED }
    : p.group ? { ...INITIAL, group: p.group } : INITIAL;

  return (
    <ObjectEditor<OperationSpec> kind="operation" noun="operation" object={object} wide initial={initial} suggestedName={template?.name}
      sub={template && `From the template ${template.title}`} ready={(d) => !!d.group && !!d.type}
      nameHint={NAME_HINT}
      name={p.name} notice={notice} onClose={p.onClose}
      problem={(d, name, base) => [...operationProblems(d, base), ...refusalProblems(operationRefusals(levelSource(r), name, d, base))]}
      onSaved={(saved) => {
        p.onSaved(saved);
        p.onClose();
      }}
      onDeleted={p.onDeleted && (() => {
        p.onDeleted!();
        p.onClose();
      })}>
      {(draft, set, ctx) => {
        // An operation may not move into a group that has no object: the server refuses it.
        const missing = !!draft.group && draft.group !== ctx.stored?.group && draft.group !== UNSORTED && !r.loading
          && !byName(r.groups, draft.group) && NAME.test(draft.group);
        // The thinking levels the server would refuse in the draft, live, for the fields that set them.
        const refused = operationRefusals(levelSource(r), ctx.name, draft, ctx.stored);
        return (
          <div ref={root} className="of">
            {/* One line of help, in the sheet's left column under the title: no line under each field. */}
            <Section title="Operation" hint={`${HINT.group} ${HINT.type}`}>
              <div className="of-g2">
                <div className="of-cell">
                  <Field label="Group" data-field="group" error={ctx.errorFor('group')}>
                    {/* A group's name is a name, read in the text face as the page's header and the list write it. */}
                    <ObjectPicker kind="group" allowCustom value={draft.group || null} hint={groupHint} placeholder="Pick or type a group"
                      onChange={(g) => set(patch(draft, { group: g ?? '' }))} />
                  </Field>
                  {missing && (
                    <div className="of-note">
                      There is no group {draft.group} yet, and bobr refuses an operation in a group that does not exist. Add the group
                      first, with New group on the Operations screen.
                    </div>
                  )}
                </div>
                <Field label="Type" data-field="type" error={ctx.errorFor('type')}>
                  <Select<OperationType> value={draft.type ?? ''} options={TYPE_OPTIONS} placeholder="Pick a type"
                    onChange={(t) => set(patch(draft, { type: t }))} />
                </Field>
              </div>
              {/* What the template's card had no room to say. */}
              {template?.note && <p className="note"><Icon name="info" size={14} />{template.note}</p>}
            </Section>
            {/* The settings: what the calls run on stays open, the blocks most operations leave alone fold. */}
            <SettingsForm fold about="Each field set here wins over the group and the project defaults."
              value={draft.settings} level="operation" inherited={inheritedFor(r, { level: 'operation', group: draft.group })}
              group={draft.group} admin={admin} disabled={ctx.readOnly} path="settings" errorFor={ctx.errorFor} stored={ctx.stored?.settings ?? {}}
              levelRefused={refused.some((x) => x.field === 'settings.thinking')} onChange={(s) => set(patch(draft, { settings: s }))} />
            {/* Open when the operation has variants, when the page's Edit variants opened the editor, and on a problem
                with a row or with a variant's own settings. */}
            <FoldSection title="Variants"
              hint="Split the calls between configs, for an A/B test."
              held={draft.variants?.length ?? 0} noun={['variant', 'variants']} errorFor={ctx.errorFor} startOpen={p.focus === 'variants'}
              fields={['variants', ...(draft.variants ?? []).flatMap((_, i) => [
                `variants.${i}.name`, `variants.${i}.weight`, ...settingsFields(`variants.${i}.settings`),
              ])]}>
              <VariantTable r={r} draft={draft} set={set} ctx={ctx} admin={admin} refused={refused} />
            </FoldSection>
            <FoldSection title="Storage, batch and budget"
              hint="Sensitive text, batch jobs and the model when a budget runs out."
              held={[draft.sensitive, draft.no_batch, draft.budget_model].filter(Boolean).length}
              fields={['sensitive', 'no_batch', 'budget_model']} errorFor={ctx.errorFor}>
              <div className="field" data-field="sensitive">
                <Switch label="Sensitive" hint={HINT.sensitive} checked={!!draft.sensitive} disabled={!admin}
                  onChange={(v) => set(patch(draft, { sensitive: unlessDefault(ctx.stored, 'sensitive', v, false) }))} />
              </div>
              <div className="field" data-field="no_batch">
                <Switch label="Refuse batch jobs" hint={HINT.no_batch} checked={!!draft.no_batch}
                  onChange={(v) => set(patch(draft, { no_batch: unlessDefault(ctx.stored, 'no_batch', v, false) }))} />
              </div>
              <Field label="Model when a budget runs out" hint={HINT.budget_model} data-field="budget_model" className="of-bm"
                error={ctx.errorFor('budget_model')}>
                <ModelPicker className="sf-name" value={draft.budget_model || null} clearable disabled={!admin} placeholder={NOT_SET}
                  onChange={(m) => set(patch(draft, { budget_model: m ?? undefined }))} />
              </Field>
            </FoldSection>
          </div>
        );
      }}
    </ObjectEditor>
  );
}

// PrivacyEditor is the drawer the operation page's "Privacy and picks" card opens: the settings form's privacy
// block on the operation, as a section of the sheet (its title and hint beside the fields, as the operation's own
// sheet draws its sections). Every other field of the operation is written back as it is stored. It has no
// preview beside the form: which vendors qualify is the server's check of the stored operation, and the review
// step is where a draft is checked.
export function PrivacyEditor({ r, object, onClose, onSaved }: {
  r: Registry; object: ApiObject; onClose(): void; onSaved(saved: ApiObject): void;
}): ReactElement {
  const admin = can(useSession(), 'admin');
  const spec = specOf<OperationSpec>(object);
  const inherited = inheritedFor(r, { level: 'operation', group: spec.group });
  return (
    <ObjectEditor<OperationSpec> kind="operation" noun="operation" object={object} initial={spec} onClose={onClose} savedNoun="privacy and picks of"
      onSaved={(saved) => {
        onSaved(saved);
        onClose();
      }}>
      {(draft, set, ctx) => (
        <SettingsForm value={draft.settings} level="operation" sections={['privacy']} fold inherited={inherited} admin={admin} disabled={ctx.readOnly}
          path="settings" errorFor={ctx.errorFor} stored={ctx.stored?.settings ?? {}} onChange={(s) => set(patch(draft, { settings: s }))} />
      )}
    </ObjectEditor>
  );
}
