// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a change of model or of thinking level does to each ticked operation's own levels: which level the model
// lacks, the nearest one it has, and the write that keeps the operation one the server takes. The server refuses
// an own level the model lacks. On a model that is sent no level but none (no thinking control, or only none), an
// operation that would take another level from its group or the project gets none instead, so nothing is left asking
// for a level the model lacks.
import type { ChangeSetWriteItem, ModelSpec } from '../../api/types';
import { patchWrite } from '../../lib/changeSets';
import { andList, code } from '../../lib/describeChange';
import { lookup } from '../../lib/lookup';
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

// lacking is each asked level the model does not declare, with the level a call would be sent instead. none on a
// model with no thinking control is what its calls get: not lacked.
export function lacking(list: Asked[], levels: readonly string[]): Lack[] {
  return list.filter((a) => !levels.includes(a.level) && !(levels.length === 0 && a.level === 'none'))
    .map((a) => ({ ...a, nearest: nearestLevel(levels, a.level) }));
}

// noLevelToSend is true for a model that is sent no level but none: one with no thinking control (no levels) or whose
// only level is none. A level other than none never rounds to none (core.MapThinking), so on such a model none is the
// only level that is ever sent.
export const noLevelToSend = (levels: readonly string[]): boolean => levels.every((l) => l === 'none');

// inheritedLevel is the level an operation takes from its group, else the project defaults, when it sets none itself.
export function inheritedLevel(v: OpView): string | undefined {
  return v.group?.settings?.thinking || v.project?.defaults?.thinking || undefined;
}

// blankLevel is what an operation's level becomes on a model that is sent no level but none (noLevelToSend) when it
// has no level to keep: none when it would otherwise take a level from its group or the project (none asks for
// nothing the model lacks, so nothing is left for the inbox to raise), else null, which clears it.
export function blankLevel(v: OpView): 'none' | null {
  const up = inheritedLevel(v);
  return up && up !== 'none' ? 'none' : null;
}

// keptLevels is the level each variant with a model of its own and no level of its own ran, by variant name, when the
// operation's level becomes next (undefined: it stays; null: cleared) and so passes another level down: such a variant
// keeps its model, and the level it ran with it. A variant on model, the operation's new one, is left out, as the
// server's Replace leaves out a variant on To: the level passed down is the one written for that model.
export function keptLevels(v: OpView, next: unknown, model?: string): Record<string, string> {
  if (next === undefined) return {};
  const up = inheritedLevel(v);
  const before = v.spec.settings?.thinking || up;
  const after = (typeof next === 'string' && next) || up;
  if (!before || before === after) return {};
  const own = (v.spec.variants ?? []).filter((x) => x.settings?.model && x.settings.model !== model && !x.settings.thinking);
  return Object.fromEntries(own.map((x) => [x.name, before]));
}

// ModelEdit is the Change model drawer's choice: the model and its spec, one level for every operation (level) or
// each keeps its own, the model's levels (undefined while not known: then no level changes), and the level picked
// in each row, by Asked key.
export interface ModelEdit { model: string; spec?: ModelSpec; level?: string; levels?: readonly string[]; picks: Record<string, string> }

// modelWrite is one operation's write: its own model, no vendor order the new route lacks, and each own level the
// model lacks moved to the level picked for it, else the nearest, else none when it would take a level from above
// on a model that is sent no level but none, else cleared (null deletes it in a merge patch). An operation that sets no
// level but would take one other than none from above on such a model gets none too. A variant's own level the
// model lacks goes the same way, except that it is cleared rather than set to none, so it takes the operation's. A
// variant with a model of its own and no level keeps the level it ran when the model change moves the operation's.
// A variant's changed level rewrites the variants whole, as a merge patch replaces a list.
export function modelWrite(v: OpView, e: ModelEdit): ChangeSetWriteItem {
  const lacks = new Map((e.levels ? lacking(asked(v), e.levels) : []).map((l) => [l.key, l]));
  const off = e.levels !== undefined && noLevelToSend(e.levels); // the model is sent no level but none
  const settings: Record<string, unknown> = { model: e.model };
  const order = v.spec.settings?.vendors;
  if (order?.length && effectiveRoute(e.spec, order).missing) settings.vendors = null;
  if (e.level) settings.thinking = e.level;
  else if (lacks.has(v.name)) settings.thinking = lookup(e.picks, v.name) ?? lacks.get(v.name)!.nearest ?? (off ? blankLevel(v) : null);
  else if (off && !v.spec.settings?.thinking && blankLevel(v)) settings.thinking = 'none';
  const kept = e.level ? {} : keptLevels(v, settings.thinking, e.model);
  const patch: Record<string, unknown> = { settings };
  const variants = v.spec.variants ?? [];
  if (variants.some((x) => lacks.has(`${v.name}/${x.name}`) || lookup(kept, x.name))) {
    patch.variants = variants.map((x) => {
      const key = `${v.name}/${x.name}`;
      if (lookup(kept, x.name)) return { ...x, settings: { ...x.settings, thinking: kept[x.name] } };
      if (!lacks.has(key)) return x;
      const s: Record<string, unknown> = { ...x.settings };
      const level = lookup(e.picks, key) ?? lacks.get(key)!.nearest;
      if (level) s.thinking = level;
      else delete s.thinking;
      return { ...x, settings: s };
    });
  }
  return patchWrite(v.object, patch);
}

// levelWrite sets one operation's own level: as asked when its model has it or its levels are not known, else the
// pick, else the nearest; on a model that is sent no level but none, none when asked or when the operation would
// take a level from above (blankLevel), else cleared. null clears it.
export function levelWrite(v: OpView, level: string | null, levels: readonly string[] | undefined, pick?: string): ChangeSetWriteItem {
  const blank = levels !== undefined && noLevelToSend(levels) && (level === 'none' || blankLevel(v)) ? 'none' : null;
  const sent = level === null || !levels || levels.includes(level) ? level : (pick ?? nearestLevel(levels, level) ?? blank);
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

// SET_NONE ends a row whose operation's level becomes none on a model with no thinking control.
const SET_NONE = 'its level is set to None, which is what its calls get.';

// lackText is a row of the Change model drawer: "`support.reply` asks for Medium: `small-2` has only None and Low."
// blank is the operation's blankLevel: on a model that is sent no level but none, none is set where it is 'none' (a
// variant's level is cleared all the same, so it takes the operation's). Only on a model with no thinking control is
// none what its calls get anyway: on one whose only level is none, its calls are sent none where they were sent nothing.
export function lackText(a: Lack, model: string, labels: Record<string, string>, levels: readonly string[], blank?: 'none' | null): string {
  const who = a.variant ? `Variant ${code(a.variant)} of ${code(a.op)}` : code(a.op);
  const toNone = blank === 'none' && !a.variant;
  let has = `${code(model)} has only ${words(labels, levels)}.`;
  if (!levels.length) has = `${code(model)} has no thinking control, so ${toNone ? SET_NONE : 'the level is cleared.'}`;
  else if (noLevelToSend(levels)) {
    has = `${code(model)} has only ${words(labels, levels)}, so ${toNone ? `its level is set to ${words(labels, ['none'])}.` : 'the level is cleared.'}`;
  }
  return `${who} asks for ${LEVEL_WORDS[a.level] ?? a.level}: ${has}`;
}

// runsText is a row of the Set thinking drawer: "`agents.plan` runs `large-1`, which has only Low, Medium and High."
// blank is as lackText's.
export function runsText(op: string, model: string, labels: Record<string, string>, levels: readonly string[], blank?: 'none' | null): string {
  const runs = `${code(op)} runs ${code(model)}`;
  if (!levels.length) return blank === 'none' ? `${runs}, which has no thinking control: ${SET_NONE}` : `${runs}, which has no thinking control: its level is cleared.`;
  if (noLevelToSend(levels)) return `${runs}, which has only ${words(labels, levels)}, so its level is ${blank === 'none' ? `set to ${words(labels, ['none'])}` : 'cleared'}.`;
  return `${runs}, which has only ${words(labels, levels)}.`;
}
