// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The words the experiment form and Start share, so both say one thing the same way.
import type { components } from '../../api/schema';

type Spec = components['schemas']['ExperimentSpec'];
type Unit = components['schemas']['UnitKind'];

// SPLIT_BY is what an experiment splits on, as the form's Split by says it: "by unit", "per call".
export const SPLIT_BY: Record<Unit, string> = { unit: 'by unit', tenant: 'by tenant', entity: 'by entity', call: 'per call' };

// lower writes a label inside a sentence: "Cost per call" is "cost per call", "TTFT p95" stays.
export const lower = (s: string) => (/^[A-Z][a-z]/.test(s) ? s[0].toLowerCase() + s.slice(1) : s);

// stopWords says what stops the experiment by itself, as internal/ab/alerts/autostop.go does it: with a guardrail
// and auto_stop on, a variant that breaks one goes to a share of 0 and the test stops. Both reviews, the new
// experiment's and Start's, end on it.
export function stopWords(spec: Pick<Spec, 'guardrails' | 'auto_stop'>): string {
  if (!spec.guardrails?.length) return 'It has no guardrails, so nothing stops it by itself.';
  if (spec.auto_stop === false) return 'If a guardrail breaks, the report says so, and the test goes on: stopping by itself is off.';
  return "If a guardrail breaks, bobr sets that variant's share to 0 and stops the test.";
}
