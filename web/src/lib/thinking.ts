// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A model's thinking levels as the server words them (GET /admin/v1/thinking/levels), the call-time rounding a
// form shows before it saves, and the server's rules for a model's levels and for a thinking level it refuses.
import type { ModelSpec, ModelThinking, OperationSpec, OverrideSpec, Settings, ThinkingLevels, Variant } from '../api/types';
import { useApi } from './useApi';

// LADDER is bobr's six levels, lowest first.
export const LADDER: string[] = ['none', 'minimal', 'low', 'medium', 'high', 'max'];

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// nearestLevel is the level a call sends in place of asked on a model with these levels: the server's MapThinking
// (internal/core/registry.go). A level it has is kept; another rounds up to the nearest it has, else down to its
// highest; none only when asked and had, so rounding never turns thinking off. undefined when it has no level to
// send, or asked is not a level.
export function nearestLevel(levels: readonly string[], asked: string): string | undefined {
  const want = LADDER.indexOf(asked);
  if (want < 0) return undefined;
  let up = -1;
  let top = -1;
  for (const l of levels) {
    const r = LADDER.indexOf(l);
    if (r < 0 || (l === 'none' && asked !== 'none')) continue;
    if (r >= want && (up < 0 || r < up)) up = r;
    top = Math.max(top, r);
  }
  if (up >= 0) return LADDER[up];
  return top >= 0 ? LADDER[top] : undefined;
}

// levelLabels names each of m's levels for a select: by the word its first vendor uses for it when that vendor sends
// the level as itself (max reads Xhigh on an OpenAI-compatible vendor, none Off on an Anthropic-format one), else by
// bobr's word. A vendor word that another level of the list also reads, or that is another level's own word, gives way
// to bobr's, so no two options read the same. sentLine says what each vendor gets.
export function levelLabels(m: ModelThinking): Record<string, string> {
  const sends = m.vendors[0]?.sends ?? [];
  const own = (l: string) => {
    const s = sends.find((x) => x.level === l);
    return s && s.sent === l && s.word ? s.word : undefined;
  };
  const words = m.levels.map(own);
  return Object.fromEntries(m.levels.map((l, i) => {
    const w = words[i];
    const clash = !w || words.some((x, j) => j !== i && x === w) || m.levels.some((o) => o !== l && cap(o) === w);
    return [l, clash ? cap(l) : w];
  }));
}

// sentLine says what each vendor gets for level: "Sent as High" when one word for all, else "fake-a gets Xhigh,
// fake-b gets Max", each vendor once, at its first entry, in route order, "nothing" where nothing is sent. '' for
// no level.
export function sentLine(m: ModelThinking, level: string): string {
  if (!level) return '';
  const seen = new Set<string>();
  const parts: [string, string][] = [];
  for (const v of m.vendors) {
    if (seen.has(v.vendor)) continue;
    seen.add(v.vendor);
    parts.push([v.vendor, v.sends.find((s) => s.level === level)?.word || 'nothing']);
  }
  if (parts.length === 0) return '';
  if (parts.every(([, w]) => w === parts[0][1])) return parts[0][1] === 'nothing' ? 'Nothing is sent' : `Sent as ${parts[0][1]}`;
  return parts.map(([v, w]) => `${v} gets ${w}`).join(', ');
}

// levelShown is a level as a list shows it: its word, and when calls do not send it as it is, a short note and the
// sentence the operation page says (Operation.tsx's Thinking card). model is the model in force and levels its levels
// (undefined while they are not known: nothing is said then). Asking none of a model with no thinking control is what
// its calls get, so it has no note.
export function levelShown(level: string, inherited: boolean, model: string | undefined, levels: readonly string[] | undefined): {
  word: string; note?: string; title?: string;
} {
  const word = cap(level);
  if (!model || !levels || levels.includes(level)) return { word };
  if (levels.length === 0) {
    if (level === 'none') return { word };
    return { word, note: 'not sent', title: `${model} has no thinking control. ${inherited ? 'The level it inherits is not sent.' : 'The level set here is not sent.'}` };
  }
  const sent = nearestLevel(levels, level);
  return sent
    ? { word, note: `sent as ${cap(sent)}`, title: `${model} does not have ${word}. Calls send ${cap(sent)}.` }
    : { word, note: 'not sent', title: `${model} does not have ${word}. No level is sent.` };
}

// levelsOf is the levels model m has, lowest first, as the server's LevelsOf (internal/thinking/runs.go) counts them:
// each level at least one route entry takes, by the entry's own capabilities when it has them, else the model's. A
// model with no route entry has the levels its own capabilities list. Empty means no thinking control.
export function levelsOf(m: ModelSpec): string[] {
  const entries = (m.route ?? []).flatMap((t) => t.vendors ?? []);
  const lists = entries.length ? entries.map((rv) => (rv.capabilities ?? m.capabilities)?.thinking_levels) : [m.capabilities?.thinking_levels];
  const has = new Set<string>(lists.flatMap((l) => l ?? []));
  return LADDER.filter((l) => has.has(l));
}

// forVendors is m with only the entries a vendor order sends to, in its order: each named vendor's first sync entry,
// as the server builds an operation's route when it sets vendors (EffectiveRoute). m itself with no order, or when
// the route lacks a vendor the order names (the server refuses such an order).
export function forVendors(m: ModelThinking, vendors?: string[]): ModelThinking {
  if (!vendors?.length) return m;
  const sync = m.vendors.filter((v) => !v.lane || v.lane === 'sync');
  const picked = vendors.map((name) => sync.find((v) => v.vendor === name));
  return picked.every((v) => v !== undefined) ? { ...m, vendors: picked as ModelThinking['vendors'] } : m;
}

// What the server refuses about a thinking level (internal/store/thinking_check.go), worked out before any request,
// for an operation or an override as a form writes it. LevelSource is what the rule reads besides the object: a
// group's and the project defaults' settings, and the levels of a model or of a family's current model (undefined
// when the registry does not hold it: the server then decides). operation is an operation's spec, for the run a
// stored override had through its operation; without it only the override's own settings count for that run.
export interface LevelSource {
  group(name: string): Settings | undefined;
  defaults(): Settings | undefined;
  levels(model: string): { model: string; family?: string; levels: string[] } | undefined;
  operation?(name: string): OperationSpec | undefined;
}

// Refused is one setting a write would make ask for a level its model lacks: the form's path of the field that sets
// it, the run as the server names it, the level, the model it runs (with the family the setting names) and its levels.
export interface Refused { field: string; subject: string; variant?: string; level: string; model: string; family?: string; levels: string[] }

const UNSORTED = 'unsorted'; // the group whose calls name their own model

// lacking is the model a run asks level of, when it lacks that level, else undefined. None asked of a model with
// no thinking control is what it gets anyway.
function lacking(src: LevelSource, model: string | undefined, level: string | undefined) {
  const m = model && level ? src.levels(model) : undefined;
  if (!m || m.levels.includes(level!) || (m.levels.length === 0 && level === 'none')) return undefined;
  return m;
}

// keyOf is a mismatch's key within one object, as the server's Mismatch.Key reads it: the model it runs and the
// level it asks for (the variant is not in it).
const keyOf = (x: Refused) => `${x.model}\0${x.level}`;

// operationRefusals is each run of operation name (the operation, or each of its variants) whose level its model
// lacks and the server refuses, as Runs and refusable read it: the model is the nearest the variant, the operation,
// the group or the project defaults set (in group unsorted only the first two), the level the nearest of the same
// four. A level is refused only where the variant or the operation sets it, and not for a variant that names its
// own model and takes the operation's level. A mismatch stored already (the same model and level) is not refused.
export function operationRefusals(src: LevelSource, name: string, d: OperationSpec, stored?: OperationSpec): Refused[] {
  const runs = (spec: OperationSpec) => {
    const group = src.group(spec.group);
    const above = spec.group === UNSORTED ? [] : [group?.model, src.defaults()?.model];
    const variants: (Variant | undefined)[] = spec.variants?.length ? spec.variants : [undefined];
    return variants.flatMap((v, i) => {
      const own = [v?.settings, spec.settings];
      const model = [...own.map((s) => s?.model), ...above].find((x) => !!x);
      const at = own.findIndex((s) => !!s?.thinking);
      const level = at >= 0 ? own[at]!.thinking : group?.thinking || src.defaults()?.thinking;
      const m = lacking(src, model, level);
      if (!m) return [];
      const refusable = at >= 0 && !(v?.settings?.model && at === 1);
      const x: Refused = {
        field: at === 0 ? `variants.${i}.settings.thinking` : 'settings.thinking', subject: `operation ${name}${v ? ` variant ${v.name}` : ''}`,
        variant: v?.name, level: level!, model: m.model, family: m.family, levels: m.levels,
      };
      return [{ x, refusable }];
    });
  };
  // Every stored mismatch counts as known, refusable or not, as the server's known set does.
  const known = new Set((stored ? runs(stored) : []).map((r) => keyOf(r.x)));
  return runs(d).filter((r) => r.refusable && !known.has(keyOf(r.x))).map((r) => r.x);
}

// overrideRun is the model an override's calls run (resolved, as levels names it) and the level they ask for, as the
// server's Runs reads them: the nearest of the override, its operation, its group (its own, else its operation's)
// and the project defaults that sets each, where in group unsorted the last two set no model. An override with no
// model of its own that names no operation, or one with variants, reaches several models: no run.
function overrideRun(src: LevelSource, o: OverrideSpec): { model: string; level: string } | undefined {
  const op = o.operation ? src.operation?.(o.operation) : undefined;
  if (!o.settings?.model && (!op || op.variants?.length)) return undefined;
  const g = o.group || op?.group;
  const chain = [o.settings, op?.settings, g ? src.group(g) : undefined, src.defaults()];
  const model = chain.slice(0, g === UNSORTED ? 2 : 4).map((s) => s?.model).find((x) => !!x);
  const level = chain.map((s) => s?.thinking).find((x) => !!x);
  const m = model && level ? src.levels(model) : undefined;
  return m && level ? { model: m.model, level } : undefined;
}

// overrideRefusals is override name's own level when it names its own model too and that model lacks the level,
// unless the stored override's calls already ran that model at that level (overrideRun), however it set them: the
// server then knows the mismatch.
export function overrideRefusals(src: LevelSource, name: string, d: OverrideSpec, stored?: OverrideSpec): Refused[] {
  const s = d.settings;
  const m = s?.model && s.thinking ? lacking(src, s.model, s.thinking) : undefined;
  if (!m) return [];
  const x: Refused = { field: 'settings.thinking', subject: `override ${name}`, level: s!.thinking!, model: m.model, family: m.family, levels: m.levels };
  const before = stored && overrideRun(src, stored);
  return before && before.model === x.model && before.level === x.level ? [] : [x];
}

const andWords = (ws: string[]) => (ws.length < 2 ? ws.join('') : `${ws.slice(0, -1).join(', ')} and ${ws[ws.length - 1]}`);

// refusalText is the server's sentence for x (Mismatch.Refusal): "operation support.reply asks for thinking medium,
// but model small-2 has only none and low", or "... has no thinking control: leave the level unset".
export function refusalText(x: Refused): string {
  const model = x.family ? `family ${x.family} (now model ${x.model})` : `model ${x.model}`;
  const asks = `${x.subject} asks for thinking ${x.level}, but ${model}`;
  return x.levels.length ? `${asks} has only ${andWords(x.levels)}` : `${asks} has no thinking control: leave the level unset`;
}

// useModelThinking reads one model's or family's levels; an undefined model reads nothing. data is undefined while
// it loads and when the server does not know the name (a model not saved yet).
export function useModelThinking(model: string | undefined): { data?: ModelThinking; loading: boolean } {
  const a = useApi<ThinkingLevels>(model ? '/admin/v1/thinking/levels' : null, model ? { model } : undefined);
  return { data: a.data?.models.find((m) => m.name === model), loading: a.loading };
}
