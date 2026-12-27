// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Change model and Set thinking for many operations. Each writes the operations' own setting; every own thinking
// level the model has stays, and each one it lacks gets a row that names it and proposes the nearest. On a model
// with no thinking control, an operation that would take a level from its group or the project gets none. The
// review is the server's dry run, where a level an operation only inherits shows as a warning.
import { type ReactElement, useCallback, useState } from 'react';
import type { ApiObject, ModelSpec, ThinkingLevels, Variant } from '../../api/types';
import { howMany, sendWrites } from '../../lib/changeSets';
import { andList, code } from '../../lib/describeChange';
import { lookup } from '../../lib/lookup';
import { levelLabels, nearestLevel, useModelThinking } from '../../lib/thinking';
import { useApi } from '../../lib/useApi';
import type { ActionProps } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { ChangeLine } from '../../ui/ChangeLine';
import { entityHref } from '../../ui/EntityLink';
import { Field, Icon, Segmented } from '../../ui/kit';
import { ModelPicker } from '../../ui/pickers';
import { LEVEL_WORDS, ThinkingSelect } from '../../ui/ThinkingSelect';
import { namesText } from './OpsBulk';
import { asked, blankLevel, type Lack, lacking, lackText, levelWrite, modelWrite, noLevelToSend, runModel, runsText } from './opsThinking';
import { listPrices, priceText } from './price';
import { byName, effectiveRoute, type OpView, type Registry, routeText, served, specOf } from './registry';
import './ops-model.css';

// KEEP is the Thinking choice that leaves each operation its own level.
const KEEP = '';

type Choice = { value: string; label: string };

const optionsOf = (levels: readonly string[], labels: Record<string, string>): Choice[] =>
  levels.map((l) => ({ value: l, label: labels[l] ?? LEVEL_WORDS[l] ?? l }));

// Remap is one row: a level the model lacks in a sentence, and, when the model has levels, a picker set to the
// nearest. A model with no level gets the sentence alone: the level is set to none or cleared.
function Remap({ text, label, value, options, onChange }: {
  text: string; label: string; value: string; options: Choice[]; onChange(v: string): void;
}) {
  return (
    <div className="om-remap">
      <Icon name="info" size={14} />
      <span className="om-t"><ChangeLine text={text} /></span>
      {options.length > 0 && <span className="om-use">Use <Segmented label={label} value={value} options={options} onChange={onChange} /></span>}
    </div>
  );
}

// ChangeModelDrawer writes one model on every ticked operation. A level an operation sets itself that the model
// lacks gets a row; on a model with no thinking control, an operation that would take a level from above gets none;
// a vendor order the model's route lacks is removed; an operation that followed its group's or the project's model
// keeps its own from now on, and a variant with a model of its own keeps it, and the level it ran.
export function ChangeModelDrawer({ picked, onClose, onApplied, r }: ActionProps<OpView> & { r: Registry }): ReactElement {
  const [model, setModel] = useState<string | null>(null);
  const [level, setLevel] = useState(KEEP);
  const [picks, setPicks] = useState<Record<string, string>>({});
  const think = useModelThinking(model ?? undefined);
  const spec = model ? served(r, model).spec : undefined;
  const levels = model ? think.data?.levels : undefined; // undefined: not known, and no level changes
  const labels = think.data ? levelLabels(think.data) : {};
  const options = optionsOf(levels ?? [], labels);
  const noun = howMany(picked.length, 'operation');
  // With one level for all, only variants still need a row.
  const lacks: Lack[] = levels ? picked.flatMap((v) => lacking(asked(v), levels)).filter((l) => !level || l.variant) : [];
  const blankOf = new Map(picked.map((v) => [v.name, blankLevel(v)]));
  const dropped = model ? picked.filter((v) => v.spec.settings?.vendors?.length && effectiveRoute(spec, v.spec.settings.vendors).missing) : [];
  const follow = picked.filter((v) => !v.spec.settings?.model && runModel(v) !== undefined);
  const groups = [...new Set(follow.map((v) => v.spec.group))].filter((g) => byName(r.groups, g)).sort();
  const own = picked.flatMap((v) => (v.spec.variants ?? []).filter((x) => x.settings?.model).map((x) => ({ v, x, model: x.settings!.model! })));
  // On a model that is sent no level but none (no thinking control, or only none), the operations that set no level
  // and would take one other than none from their group or the project: each gets none.
  const toNone = levels !== undefined && noLevelToSend(levels) ? picked.filter((v) => !v.spec.settings?.thinking && blankLevel(v) === 'none') : [];
  const problem = !model ? 'Pick a model.' : think.loading ? "Reading the model's thinking levels." : undefined;
  const writes = model ? picked.map((v) => modelWrite(v, { model, spec, level: level || undefined, levels, picks })) : [];
  // keptLevel is the level the write gives a variant with a model of its own that set none: the one it ran.
  const writeOf = new Map(writes.map((w, i) => [picked[i].name, w]));
  const keptLevel = (v: OpView, x: Variant) => {
    if (x.settings?.thinking) return undefined;
    const after = ((writeOf.get(v.name)?.patch as { variants?: Variant[] } | undefined)?.variants ?? []).find((y) => y.name === x.name);
    return after?.settings?.thinking || undefined;
  };
  const facts = spec && [`Served by ${routeText(effectiveRoute(spec).tiers) || 'no vendor'}`, priceText(listPrices(spec).prices)].join(' · ');
  const choose = (m: string | null) => {
    setModel(m);
    setLevel(KEEP);
    setPicks({});
  };
  // A model serves an operation when its types hold the operation's type, as the server checks it ("operation x:
  // model y does not serve z calls"); an operation with no type takes any model.
  const needs: string[] = [...new Set(picked.flatMap((v) => (v.spec.type ? [v.spec.type] : [])))].sort();
  const key = needs.join(',');
  const serves = useCallback((o: ApiObject) => {
    const types: readonly string[] = specOf<ModelSpec>(o).types ?? [];
    return key.split(',').filter(Boolean).every((t) => types.includes(t));
  }, [key]);
  // What the empty list says: which types no model serves together, so a person knows to tick fewer kinds.
  const noneText = needs.length > 1 ? `No model serves ${andList(needs)} calls together: tick operations of one call type.`
    : needs.length ? `No model serves ${needs[0]} calls.` : undefined;
  const one = follow.length === 1;
  return (
    <BulkDrawer title="Change model" noun={noun} problem={problem} onClose={onClose}
      send={sendWrites(writes, (n) => `Change the model of ${howMany(n, 'operation')} to ${model}`)}
      onApplied={(res) => onApplied(res, `Changed the model of ${howMany(res.changes.length, 'operation')} to ${code(model ?? '')}.`)}>
      <Field label="Model" hint={needs.length ? `Lists the models that serve ${andList(needs)} calls.` : undefined}>
        <ModelPicker value={model} onChange={choose} placeholder="Pick a model" filter={serves} noneText={noneText} />
      </Field>
      {facts && <p className="om-facts muted">{facts}</p>}
      {model && levels && (levels.length > 0 ? (
        <Field label="Thinking" hint="Each operation keeps its own level where this model has it. A level it lacks is asked for below.">
          <Segmented className="om-seg" label="Thinking" value={level} options={[{ value: KEEP, label: "Keep each one's level" }, ...options]} onChange={setLevel} />
        </Field>
      ) : (
        <p className="om-say muted"><ChangeLine text={`${code(model)} has no thinking control.`} /></p>
      ))}
      {model && toNone.length > 0 && (
        <p className="om-say">
          <ChangeLine text={`${namesText(toNone.map((v) => v.name))} ${toNone.length === 1 ? 'takes a thinking level from its' : 'take a thinking level from their'} group or the project, which ${code(model)} cannot take: ${toNone.length === 1 ? 'its level is' : 'their levels are'} set to None${levels?.length ? '.' : `, which is what ${toNone.length === 1 ? 'its' : 'their'} calls get.`}`} />
        </p>
      )}
      {model && levels && lacks.map((l) => (
        <Remap key={l.key} text={lackText(l, model, labels, levels, blankOf.get(l.op))} options={options}
          label={l.variant ? `Level for ${l.op} variant ${l.variant}` : `Level for ${l.op}`}
          value={lookup(picks, l.key) ?? l.nearest ?? ''} onChange={(x) => setPicks({ ...picks, [l.key]: x })} />
      ))}
      {model && dropped.length > 0 && (
        <p className="om-say muted">
          <ChangeLine text={`${namesText(dropped.map((v) => v.name))} ${dropped.length === 1 ? 'sets its' : 'set their'} own vendor order, which the route of ${code(model)} lacks: the order is removed.`} />
        </p>
      )}
      {model && own.map(({ v, x, model: m }) => {
        const kept = keptLevel(v, x);
        const tail = kept ? `, and its thinking level, ${LEVEL_WORDS[kept] ?? kept}.` : '.';
        return (
          <p key={`${v.name}/${x.name}`} className="om-say muted">
            <ChangeLine text={`Variant ${code(x.name)} of ${code(v.name)} runs its own model, ${code(m)}, and keeps it${tail}`} />
          </p>
        );
      })}
      {model && follow.length > 0 && (
        <p className="om-say">
          <ChangeLine text={`${namesText(follow.map((v) => v.name))} ${one ? 'takes its' : 'take their'} model from ${one ? 'its' : 'their'} group or the project today. After this ${one ? 'it keeps its' : 'they keep their'} own, so a later change there skips ${one ? 'it' : 'them'}.`} />
          {groups.length > 0 && (
            <> To move a whole group, change the group instead: {groups.map((g, i) => (
              <span key={g}>{i > 0 && ', '}<a className="ent mono" href={entityHref('group', g)} onClick={onClose}>{g}</a></span>
            ))}.</>
          )}
        </p>
      )}
    </BulkDrawer>
  );
}

type Mode = 'set' | 'clear';

// SetThinkingDrawer sets or clears the ticked operations' own level. Over one model the picker offers that model's
// levels; over several, the six, and each operation whose model lacks the level gets a row set to the nearest.
// A variant's own level stays.
export function SetThinkingDrawer({ picked, onClose, onApplied }: ActionProps<OpView>): ReactElement {
  const [mode, setMode] = useState<Mode>('set');
  const [level, setLevel] = useState<string | undefined>();
  const [picks, setPicks] = useState<Record<string, string>>({});
  const all = useApi<ThinkingLevels>('/admin/v1/thinking/levels');
  const of = (v: OpView) => {
    const m = runModel(v);
    return m ? all.data?.models.find((x) => x.name === m) : undefined;
  };
  const runs = [...new Set(picked.map(runModel))];
  const one = runs.length === 1 ? runs[0] : undefined;
  const oneThinking = one ? all.data?.models.find((x) => x.name === one) : undefined;
  const noun = howMany(picked.length, 'operation');
  const rows = mode === 'set' && level
    ? picked.flatMap((v) => {
      const m = of(v);
      // None on a model with no thinking control is what its calls get: no row.
      return m && !(m.levels as readonly string[]).includes(level) && !(m.levels.length === 0 && level === 'none') ? [{ v, m }] : [];
    })
    : [];
  const writes = mode === 'clear'
    ? picked.map((v) => levelWrite(v, null, undefined))
    : level ? picked.map((v) => levelWrite(v, level, of(v)?.levels, lookup(picks, v.name))) : [];
  let problem: string | undefined;
  if (mode === 'set') {
    // The level picker already says the model has no thinking control.
    if (oneThinking && oneThinking.levels.length === 0) problem = 'Clear the level instead.';
    else if (!level) problem = 'Pick a level.';
    else if (all.loading) problem = "Reading each model's thinking levels.";
  }
  const word = level ? (LEVEL_WORDS[level] ?? level) : '';
  // The history title counts the changes the apply makes, not the rows ticked.
  const title = (n: number) => mode === 'clear' ? `Clear the thinking level of ${howMany(n, 'operation')}` : `Set thinking to ${word} on ${howMany(n, 'operation')}`;
  const done = (n: number) => {
    const ops = howMany(n, 'operation');
    if (mode === 'clear') return `Cleared the thinking level of ${ops}.`;
    return rows.length ? `Set the thinking level of ${ops}.` : `Set thinking to ${word} on ${ops}.`;
  };
  return (
    <BulkDrawer title="Set thinking" noun={noun} problem={problem} onClose={onClose} send={sendWrites(writes, title)}
      onApplied={(res) => onApplied(res, done(res.changes.length))}>
      <Segmented<Mode> className="om-seg" label="Thinking" value={mode} onChange={setMode}
        options={[{ value: 'set', label: 'Set a level' }, { value: 'clear', label: 'Clear the level' }]} />
      {mode === 'set' ? (
        <>
          <Field label="Level" hint={runs.length > 1 ? 'These run different models: where one lacks the level, a row below asks for it.' : undefined}>
            <ThinkingSelect model={one} value={level} onChange={(l) => {
              setLevel(l);
              setPicks({});
            }} />
          </Field>
          {rows.map(({ v, m }) => {
            const labels = levelLabels(m);
            return (
              <Remap key={v.name} text={runsText(v.name, m.name, labels, m.levels, blankLevel(v))} options={optionsOf(m.levels, labels)}
                label={`Level for ${v.name}`} value={lookup(picks, v.name) ?? nearestLevel(m.levels, level!) ?? ''}
                onChange={(x) => setPicks({ ...picks, [v.name]: x })} />
            );
          })}
        </>
      ) : (
        <p className="om-say muted">Each one then takes its group's or the project's level. A variant's own level stays.</p>
      )}
    </BulkDrawer>
  );
}
