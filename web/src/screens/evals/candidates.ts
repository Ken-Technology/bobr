// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's candidates as the Start a run dialog builds them: a variant of the suite's operation, a model
// with its settings, or the stable setup. candidateString writes one as the server reads it
// (internal/core/eval_candidate.go). A model candidate takes a thinking level, a longest reply (max_tokens)
// and a temperature; runner:, file: and settings: candidates stay in the CLI, as they run on a person's
// machine or need a file.
import type { ApiObject, ThinkingLevel } from '../../api/types';

export type CandidateDraft =
  | { kind: 'variant'; variant: string }
  | { kind: 'model'; model: string; thinking?: ThinkingLevel; maxTokens?: number; temperature?: number }
  | { kind: 'stable' };

export type CandidateKind = CandidateDraft['kind'];

// CANDIDATE_KINDS are the kinds a row offers, in words.
export const CANDIDATE_KINDS: { value: CandidateKind; label: string }[] = [
  { value: 'variant', label: 'A variant' },
  { value: 'model', label: 'A model' },
  { value: 'stable', label: 'The stable setup' },
];

// candidateString is a candidate as the server reads it: variant:<name>, stable, or model:<name> with
// ,thinking=<level>, ,max_tokens=<n> and ,temperature=<t> for each one set, in that order.
export function candidateString(c: CandidateDraft): string {
  switch (c.kind) {
    case 'variant':
      return `variant:${c.variant}`;
    case 'stable':
      return 'stable';
    case 'model': {
      let s = `model:${c.model}`;
      if (c.thinking) s += `,thinking=${c.thinking}`;
      if (c.maxTokens !== undefined) s += `,max_tokens=${c.maxTokens}`;
      if (c.temperature !== undefined) s += `,temperature=${c.temperature}`;
      return s;
    }
  }
}

// blankCandidate is a new row of kind: a variant or a model not picked yet, or the stable setup.
export function blankCandidate(kind: CandidateKind): CandidateDraft {
  if (kind === 'variant') return { kind, variant: '' };
  if (kind === 'model') return { kind, model: '' };
  return { kind };
}

export interface VariantChoice { name: string; model?: string }

// variantsOf is an operation's variants, each with its model when its settings set one. An operation
// with no variants has one, default.
export function variantsOf(op: ApiObject | undefined): VariantChoice[] {
  const spec = op?.spec as { variants?: { name: string; settings?: { model?: string } }[] } | undefined;
  const list = spec?.variants ?? [];
  if (!list.length) return [{ name: 'default' }];
  return list.map((v) => ({ name: v.name, model: v.settings?.model || undefined }));
}
