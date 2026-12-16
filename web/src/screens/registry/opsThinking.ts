// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a change of model or of thinking level does to each ticked operation's own levels: which level the model
// lacks, the nearest one it has, and the write that keeps the operation one the server takes. The server refuses
// an own level the model lacks; a level the operation only inherits is a warning on the write, not handled here.
import type { ChangeSetWriteItem, ModelSpec } from '../../api/types';
import { patchWrite } from '../../lib/changeSets';
import { andList, code } from '../../lib/describeChange';
import { nearestLevel } from '../../lib/thinking';
import { LEVEL_WORDS } from '../../ui/ThinkingSelect';
import { effectiveRoute, effectiveSettings, type OpView } from './registry';

// UNSORTED is the group the gateway puts an operation in on its first call: there a call names its own model.
const UNSORTED = 'unsorted';

// Asked is one level an operation sets itself: on the operation, or on a variant that runs the operation's model
// (a variant with a model of its own keeps it, and its level with it). key is "op" or "op/variant".
export interface Asked { key: string; op: string; variant?: string; level: string }
export interface Lack extends Asked { nearest?: string }

export function asked(v: OpView): Asked[] {
  const out: Asked[] = [];
  const own = v.spec.settings?.thinking;
  if (own) out.push({ key: v.name, op: v.name, level: own });
  for (const x of v.spec.variants ?? []) {
    const level = x.settings?.thinking;
    if (level && !x.settings?.model) out.push({ key: `${v.name}/${x.name}`, op: v.name, variant: x.name, level });
  }
  return out;
}

// lacking is each asked level the model does not declare, with the level a call would be sent instead.
export function lacking(list: Asked[], levels: readonly string[]): Lack[] {
  return list.filter((a) => !levels.includes(a.level)).map((a) => ({ ...a, nearest: nearestLevel(levels, a.level) }));
}

// ModelEdit is the Change model drawer's choice: the model and its spec, one level for every operation (level) or
// each keeps its own, the model's levels (undefined while not known: then no level changes), and the level picked
// in each row, by Asked key.
export interface ModelEdit { model: string; spec?: ModelSpec; level?: string; levels?: readonly string[]; picks: Record<string, string> }

// modelWrite is one operation's write: its own model, no vendor order the new route lacks, and each own level the
// model lacks moved to the level picked for it, else the nearest, else cleared (null deletes it in a merge patch).
// A variant's changed level rewrites the variants whole, as a merge patch replaces a list.
export function modelWrite(v: OpView, e: ModelEdit): ChangeSetWriteItem {
  const lacks = new Map((e.levels ? lacking(asked(v), e.levels) : []).map((l) => [l.key, l]));
  const fixed = (key: string) => e.picks[key] ?? lacks.get(key)?.nearest ?? null;
  const settings: Record<string, unknown> = { model: e.model };
  const order = v.spec.settings?.vendors;
  if (order?.length && effectiveRoute(e.spec, order).missing) settings.vendors = null;
  if (e.level) settings.thinking = e.level;
  else if (lacks.has(v.name)) settings.thinking = fixed(v.name);
  const patch: Record<string, unknown> = { settings };
  const variants = v.spec.variants ?? [];
  if (variants.some((x) => lacks.has(`${v.name}/${x.name}`))) {
    patch.variants = variants.map((x) => {
      const key = `${v.name}/${x.name}`;
      if (!lacks.has(key)) return x;
      const s: Record<string, unknown> = { ...x.settings };
      const level = fixed(key);
      if (level) s.thinking = level;
      else delete s.thinking;
      return { ...x, settings: s };
    });
  }
  return patchWrite(v.object, patch);
}

// levelWrite sets one operation's own level: as asked when its model has it or its levels are not known, else the
// pick, else the nearest, else cleared. null clears it.
export function levelWrite(v: OpView, level: string | null, levels: readonly string[] | undefined, pick?: string): ChangeSetWriteItem {
  const sent = level === null || !levels || levels.includes(level) ? level : (pick ?? nearestLevel(levels, level) ?? null);
  return patchWrite(v.object, { settings: { thinking: sent } });
}

// runModel is the model an operation's own level is checked against: its own, else the one it inherits from its
// group or the project, except in group unsorted, where a call names its own model and an inherited one is not
// what calls run.
export function runModel(v: OpView): string | undefined {
  if (v.spec.settings?.model) return v.spec.settings.model;
  if (v.spec.group === UNSORTED) return undefined;
  const m = effectiveSettings(v.spec, v.group, v.project).model?.value;
  return typeof m === 'string' && m ? m : undefined;
}

const words = (labels: Record<string, string>, levels: readonly string[]) => andList(levels.map((l) => labels[l] ?? LEVEL_WORDS[l] ?? l));

// lackText is a row of the Change model drawer: "`support.reply` asks for Medium: `small-2` has only None and Low."
export function lackText(a: Lack, model: string, labels: Record<string, string>, levels: readonly string[]): string {
  const who = a.variant ? `Variant ${code(a.variant)} of ${code(a.op)}` : code(a.op);
  const has = levels.length ? `${code(model)} has only ${words(labels, levels)}.` : `${code(model)} has no thinking control, so the level is cleared.`;
  return `${who} asks for ${LEVEL_WORDS[a.level] ?? a.level}: ${has}`;
}

// runsText is a row of the Set thinking drawer: "`agents.plan` runs `large-1`, which has only Low, Medium and High."
export function runsText(op: string, model: string, labels: Record<string, string>, levels: readonly string[]): string {
  return levels.length
    ? `${code(op)} runs ${code(model)}, which has only ${words(labels, levels)}.`
    : `${code(op)} runs ${code(model)}, which has no thinking control: its level is cleared.`;
}
