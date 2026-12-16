// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Make it the default: the one registry write that makes a passed candidate of an eval run what every call of its
// operation runs. A variant gets all the traffic: weight 100, every other variant 0. A settings candidate
// (model:<model>,..., settings:{...} or settings:<file>) has its own settings laid over the operation's, a field at a
// time, as a narrower level replaces a wider one in core.MergeSettings: a field it sets replaces the operation's whole,
// and a model other than the one in force, with no vendors of its own, drops the operation's vendors. Any other kind
// has nothing to write.
// While an experiment runs on the operation nothing is written: its split is the variants' weights, and a settings
// change would move both of its arms. The server's object write does not guard weights, so this refusal is the web's.
import type { components } from '../../api/schema';
import type { ApiObject, ChangeSetWriteItem, GroupSpec, OperationSpec, Settings, SettingsSpec } from '../../api/types';
import { specWrite } from '../../lib/changeSets';
import { specKey } from '../../lib/objects';
import { effectiveSettings } from '../registry/registry';

export type Candidate = components['schemas']['Candidate'];
export type DefaultPlan = { kind: 'write'; write: ChangeSetWriteItem; says: string } | { kind: 'none'; says: string };

const code = (s: string) => `\`${s}\``;

// variantOf is a variant candidate's variant: the parsed name, else the raw string's.
export const variantOf = (c: Candidate): string => c.variant ?? c.raw.slice('variant:'.length);

// overrideOf is a settings candidate's own settings without its unset fields; undefined when it sets none. A
// settings:<file> candidate has them too once the run read its file. Its eval_gate is left out: a call never
// merges the gate (core.MergeSettings), so the run did not test it, and writing it would move the operation's gate.
function overrideOf(c: Candidate): Settings | undefined {
  if (c.kind !== 'settings' || !c.override) return undefined;
  const set = Object.fromEntries(Object.entries(c.override).filter(([k, v]) => k !== 'eval_gate' && v !== undefined && v !== null)) as Settings;
  return Object.keys(set).length > 0 ? set : undefined;
}

// promotable says a candidate's kind has a default to write: a variant, or a settings candidate that sets something.
export const promotable = (c: Candidate): boolean => c.kind === 'variant' || overrideOf(c) !== undefined;

const weight = (v: { weight?: number }) => v.weight ?? 0;

// defaultWrite is the write that makes cand the default of op, or why there is none. running names the operation's
// running experiments; above holds its group's and the project's settings, where the model in force may come from.
export function defaultWrite(op: ApiObject, cand: Candidate, running: string[], above: { group?: GroupSpec; project?: SettingsSpec } = {}): DefaultPlan {
  const spec = op.spec as unknown as OperationSpec;
  const name = code(op.name);
  if (running.length > 0) {
    return { kind: 'none', says: `${name} has a running experiment, ${code(running[0])}, whose split is its variants' weights. Conclude or stop it first.` };
  }
  const variants = spec.variants ?? [];
  if (cand.kind === 'variant') {
    const v = variantOf(cand);
    const target = variants.find((x) => x.name === v);
    if (!target) {
      // No variants means the implicit default at 100: it already has every call.
      return variants.length === 0 && v === 'default'
        ? { kind: 'none', says: `Variant ${code(v)} already serves every call of ${name}.` }
        : { kind: 'none', says: `${name} has no variant ${code(v)} now: it was removed after the run.` };
    }
    if (weight(target) > 0 && variants.every((x) => x === target || weight(x) === 0)) {
      return { kind: 'none', says: `Variant ${code(v)} already serves every call of ${name}.` };
    }
    const next: OperationSpec = { ...spec, variants: variants.map((x) => ({ ...x, weight: x.name === v ? 100 : 0 })) };
    return { kind: 'write', write: specWrite(op, next), says: `Every call of ${name} then runs variant ${code(v)}: its weight becomes 100 and every other variant's 0.` };
  }
  const over = overrideOf(cand);
  if (!over) return { kind: 'none', says: `${code(cand.raw)} sets nothing an operation can keep.` };
  const own = spec.settings ?? {};
  const fields = Object.keys(over) as (keyof Settings)[];
  // privacy only ever narrows (core.Narrow): the run tested the operation's own narrowed by the candidate's, which
  // writing the candidate's in its place would loosen.
  if (over.privacy && own.privacy && specKey(over.privacy) !== specKey(own.privacy)) {
    return {
      kind: 'none',
      says: `${code(cand.raw)} sets ${code('privacy')}, which narrows the operation's own rather than replacing it, so a write cannot keep what the run tested. Change the operation's privacy instead.`,
    };
  }
  // A serving variant's field wins over the operation's, so its calls would not run the candidate's. Another model
  // drops the operation's vendors, never a variant's, so a variant's vendors count too then. Another model drops the
  // vendors a call inherited (core.MergeSettings), so the candidate's model is compared with the model in force, which
  // may come from the group or the project, not only with the operation's own.
  const inForce = effectiveSettings(spec, above.group, above.project).model?.value;
  const remodel = over.model !== undefined && over.model !== inForce && !over.vendors;
  const touched = [...fields.filter((f) => f !== 'privacy'), ...(remodel ? ['vendors' as const] : [])];
  for (const x of variants.filter((y) => weight(y) > 0)) {
    const shadow = touched.filter((f) => x.settings?.[f] !== undefined && x.settings?.[f] !== null);
    if (shadow.length > 0) {
      return {
        kind: 'none',
        says: `Variant ${code(x.name)} of ${name} sets ${shadow.map(code).join(', ')}, which wins over the operation's settings, so its calls would not run ${code(cand.raw)}. Change the variant instead.`,
      };
    }
  }
  const settings: Settings = { ...own, ...over };
  if (remodel) delete settings.vendors;
  if (specKey(settings) === specKey(own)) return { kind: 'none', says: `${name} already runs ${code(cand.raw)}.` };
  return {
    kind: 'write', write: specWrite(op, { ...spec, settings }),
    says: `Every call of ${name} then runs ${code(cand.raw)}: the operation's ${fields.map(code).join(', ')} ${fields.length === 1 ? 'becomes' : 'become'} the candidate's.`,
  };
}
