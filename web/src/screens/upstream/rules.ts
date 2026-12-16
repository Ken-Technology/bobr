// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The upstream rules in words, and the two writes that change them. A project sets one rule per kind of change
// at settings.catalog.upstream; a vendor may set its own in its upstream block, which wins. Unset is ask.
import type { components } from '../../api/schema';
import type { SettingsSpec, VendorSpec } from '../../api/types';

export type Rules = components['schemas']['UpstreamRules'];
export type RuleKind = 'price_change' | 'new_version' | 'new_model' | 'limits_change';
export type Rule = 'ask' | 'auto' | 'ignore';

// RULES is the order of the three-way control.
export const RULES: Rule[] = ['auto', 'ask', 'ignore'];
export const RULE_WORDS: Record<Rule, string> = { auto: 'Apply automatically', ask: 'Ask me in the inbox', ignore: 'Ignore' };
export const RULE_SHORT: Record<Rule, string> = { auto: 'Apply automatically', ask: 'Ask me', ignore: 'Ignore' };

// RULE_KINDS is each kind with its name in a list (label), the change in words (when) and what to know (note).
export const RULE_KINDS: { kind: RuleKind; label: string; when: string; note: string }[] = [
  { kind: 'price_change', label: 'Price changes', when: 'A vendor changes a price',
    note: 'A price you set by hand is never changed without asking.' },
  { kind: 'new_version', label: 'New versions', when: 'A vendor lists a newer version of a model you use',
    note: 'Applied automatically, the new version joins your models. Moving what uses the old one is always your click, through Replace.' },
  { kind: 'new_model', label: 'New models', when: 'A vendor lists a model it did not list before',
    note: 'Applied automatically, it joins your models and nothing uses it yet.' },
  { kind: 'limits_change', label: 'Limit changes', when: "A model's context window or max output changes",
    note: 'A change of a feature, such as tool use, always asks.' },
];

// ruleOf is the rule rules give kind; unset is ask.
export function ruleOf(rules: Rules | undefined, kind: RuleKind): Rule {
  return rules?.[kind] ?? 'ask';
}

const DOES: Record<Rule, string> = {
  auto: 'bobr applies it by itself and lists it in the inbox under Applied automatically, with an undo.',
  ask: 'bobr lists it in the inbox and changes nothing until someone applies it.',
  ignore: 'bobr does nothing and lists nothing.',
};

const ADDS = 'bobr adds it to your models by itself and lists it in the inbox under Applied automatically, with an undo.';

// ruleSentence is what happens from now on: "When a vendor changes a price, bobr applies it by itself ...".
// A new version or a new model applied automatically is only added: say so, since nothing moves to it.
export function ruleSentence(kind: RuleKind, rule: Rule): string {
  const k = RULE_KINDS.find((x) => x.kind === kind)!;
  const when = `When ${k.when.charAt(0).toLowerCase()}${k.when.slice(1)}, `;
  if (rule !== 'auto') return when + DOES[rule];
  if (kind === 'new_version') return `${when}${ADDS} Nothing moves to it until someone picks it in Replace.`;
  if (kind === 'new_model') return `${when}${ADDS} Nothing uses it yet.`;
  return when + DOES.auto;
}

// withProjectRule is a copy of the settings with catalog.upstream[kind] = rule; every other field is kept.
export function withProjectRule(spec: SettingsSpec, kind: RuleKind, rule: Rule): SettingsSpec {
  const catalog = spec.catalog ?? {};
  return { ...spec, catalog: { ...catalog, upstream: { ...(catalog.upstream ?? {}), [kind]: rule } } };
}

// withVendorRules is a copy of the vendor with its own rules set to the ones rules sets; a kind left unset
// follows the project, and a vendor that sets none has no upstream block.
export function withVendorRules(spec: VendorSpec, rules: Rules): VendorSpec {
  const rest = { ...spec };
  delete rest.upstream;
  const kept = Object.fromEntries(Object.entries(rules).filter(([, v]) => v)) as Rules;
  return Object.keys(kept).length ? { ...rest, upstream: kept } : rest;
}
