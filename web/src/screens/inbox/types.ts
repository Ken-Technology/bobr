// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The inbox's types (generated from api/openapi.yaml) and the words its sentences use.
import type { components } from '../../api/schema';

type S = components['schemas'];
export type InboxItem = S['InboxItem'];
export type InboxList = S['InboxList'];
export type InboxRef = S['InboxRef'];
export type InboxActManyResult = S['InboxActManyResult'];

// InboxState is a state a person sees as a sub-tab; the API has applied and undone too.
export type InboxState = 'open' | 'auto_applied' | 'dismissed';
export const STATES: { value: InboxState; label: string }[] = [
  { value: 'open', label: 'Needs you' },
  { value: 'auto_applied', label: 'Applied automatically' },
  { value: 'dismissed', label: 'Dismissed' },
];

export type InboxGroup = 'models' | 'vendors' | 'spend' | 'quality' | 'config';
export const GROUPS: InboxGroup[] = ['models', 'vendors', 'spend', 'quality', 'config'];
export const GROUP_LABEL: Record<InboxGroup, string> = {
  models: 'Models', vendors: 'Vendors', spend: 'Spend', quality: 'Quality', config: 'Config',
};

// KIND_WORDS names each kind in the plural, inside a sentence.
export const KIND_WORDS: Record<string, string> = {
  price_change: 'price changes', new_version: 'newer versions', new_model: 'new models at a vendor',
  limits_change: 'limit and feature changes', retiring: 'retirements', gone: 'models no longer listed',
  catalog_review: 'catalog review items', family_move: 'family moves', source_failing: 'failing sources',
  vendor_key: 'refused vendor keys', price_drift: 'price drift', budget: 'budgets', alert: 'alerts',
  eval_gate: 'undecided eval gates', judge_labels: 'judges short of labels', thinking_level: 'thinking levels',
};

// KIND_GROUP is each kind's group, as internal/core/inbox.go's inboxGroups.
export const KIND_GROUP: Record<string, InboxGroup> = {
  price_change: 'models', new_version: 'models', limits_change: 'models', retiring: 'models', gone: 'models',
  catalog_review: 'models', family_move: 'models', new_model: 'vendors', source_failing: 'vendors', vendor_key: 'vendors',
  price_drift: 'spend', budget: 'spend', alert: 'quality', eval_gate: 'quality', judge_labels: 'quality', thinking_level: 'config',
};
// KINDS is every kind, in the API's order.
export const KINDS: string[] = Object.keys(KIND_WORDS);

// andList joins words as a sentence does: "a", "a and b", "a, b and c".
export function andList(words: string[]): string {
  return words.length < 2 ? (words[0] ?? '') : `${words.slice(0, -1).join(', ')} and ${words[words.length - 1]}`;
}
