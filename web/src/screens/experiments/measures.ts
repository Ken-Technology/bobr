// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The measures an experiment can decide on, guard or show, as the form's pickers offer them: every call metric with
// its label, unit and direction (internal/core/ab.go CallMetricNames and DescriptiveMetricNames, the directions of
// internal/ab/metrics/ledger.go), the families an app or a judge brings, and outcome:<name> for the outcomes apps
// reported lately (GET /admin/v1/outcomes). A metric the server adds is added to METRICS too; until then the
// pickers take it typed.
import { useMemo } from 'react';
import type { components } from '../../api/schema';
import { NAME, useSharedGet } from '../../lib/objects';
import type { Option } from '../../ui/Combobox';

type S = components['schemas'];

// family is set on a family's prefix ("outcome:"), which is no measure by itself: a name follows it.
export interface Measure { name: string; label: string; description: string; unit: string; better: 'lower' | 'higher'; decides: boolean; family?: boolean }

const metric = (name: string, label: string, unit: string, better: Measure['better'], description: string, more: Partial<Measure> = {}): Measure =>
  ({ name, label, unit, better, description, decides: true, ...more });
const shown = { decides: false };
const family = { family: true };

// METRICS are the call metrics in the order a report lists them, then the families. The descriptive four are shown
// and never decide; calls_per_unit has no direction of its own.
export const METRICS: Measure[] = [
  metric('cost_per_call', 'Cost per call', 'usd', 'lower', 'What an arm spends per call, every attempt included and a response cache hit at 0.'),
  metric('cost_per_ok_call', 'Cost per ok call', 'usd', 'lower', "Every attempt's cost over the calls that got an answer, so an arm that fails often costs more."),
  metric('error_rate', 'Error rate', 'ratio', 'lower', 'The share of calls with no ok attempt after every fallback.'),
  metric('fallback_rate', 'Fallback rate', 'ratio', 'lower', 'The share of calls that took more than one attempt.'),
  metric('latency_ms', 'Latency', 'ms', 'lower', "The average time a call took, from its first attempt's start to its last attempt's end."),
  metric('ttft_ms', 'Time to first token', 'ms', 'lower', 'The average time to the first token of streamed ok calls.'),
  metric('input_tokens', 'Input tokens per call', 'tokens', 'lower', 'Input tokens per call, summed over its attempts.'),
  metric('output_tokens', 'Output tokens per call', 'tokens', 'lower', 'Output tokens per call, summed over its attempts.'),
  metric('reasoning_tokens', 'Reasoning tokens per call', 'tokens', 'lower', 'Reasoning tokens per call, summed over its attempts.'),
  metric('cache_read_share', 'Prompt cache share', 'ratio', 'higher', "The share of the prompt's tokens the vendor's prompt cache served."),
  metric('response_cache_hit_rate', 'Response cache hit rate', 'ratio', 'higher', "The share of calls bobr's response cache answered."),
  metric('calls_per_unit', 'Calls per unit', 'count', 'lower', 'How many calls each unit made, shown to explain the other metrics.', shown),
  metric('latency_p50', 'Latency p50', 'ms', 'lower', "The median time a call took, from a sample of the arm's units.", shown),
  metric('latency_p95', 'Latency p95', 'ms', 'lower', "The time within which 95% of calls finished, from a sample of the arm's units.", shown),
  metric('ttft_p95', 'TTFT p95', 'ms', 'lower', "The time within which 95% of streamed calls sent their first token, from a sample of the arm's units.", shown),
  metric('outcome:', 'Outcome rate', 'ratio', 'higher', 'The share of units that had the outcome named after the colon inside their outcome window.', family),
  metric('outcome_value:', 'Outcome value', 'count', 'higher', 'The sum of the values per unit of the outcome named after the colon, inside its outcome window.', family),
  metric('score:', 'Score', 'ratio', 'higher', 'The score named after the colon, averaged per unit, from people first, else from one judge version.', family),
];

const OUTCOMES = 'Outcomes your app reports';
const SHOWN = 'Shown, never decide';
const GROUP: Record<string, string> = { usd: 'Cost', ratio: 'Rates', ms: 'Speed', tokens: 'Tokens and counts', count: 'Tokens and counts' };
const ORDER = ['Cost', 'Rates', 'Speed', 'Tokens and counts', OUTCOMES, SHOWN];
// UNKNOWN are the families whose unit and direction depend on what the app or the judge reports.
const UNKNOWN = new Set(['outcome_value:', 'score:']);

// withOutcomes is METRICS, then outcome:<name> once for each valid name in outcomes, in their order.
export function withOutcomes(outcomes: string[]): Measure[] {
  const rate = METRICS.find((m) => m.name === 'outcome:')!;
  const out = [...METRICS];
  for (const name of new Set(outcomes)) {
    if (NAME.test(name)) out.push({ ...rate, name: `outcome:${name}`, label: `${rate.label} of ${name}`, family: undefined });
  }
  return out;
}

// findMeasure is the measure called name: a name of METRICS, an outcome the list names, or a family's prefix and a
// name. outcome_value: and score: say nothing of their unit (""), and higher is better unless the spec says not.
export function findMeasure(name: string, measures: Measure[]): Measure | undefined {
  const own = measures.find((m) => !m.family && m.name === name);
  if (own) return own;
  const f = measures.find((m) => m.family && name.startsWith(m.name) && NAME.test(name.slice(m.name.length)));
  if (!f) return undefined;
  const rest = name.slice(f.name.length);
  return { ...f, name, label: `${f.label} of ${rest}`, family: undefined, ...(UNKNOWN.has(f.name) ? { unit: '', better: 'higher' as const } : {}) };
}

// measureLabel is how the form names a measure: its label, else the name as typed.
export function measureLabel(name: string, measures: Measure[]): string {
  return findMeasure(name, measures)?.label ?? name;
}

// isCallMeasure says name is one bobr reads from its own calls, which the planner can plan on: the families all
// hold a colon, the call metrics none.
export const isCallMeasure = (name: string) => name !== '' && !name.includes(':');
// countsOutcomes says name reads outcomes, which count only inside the outcome window and never per call.
export const countsOutcomes = (name: string) => name.startsWith('outcome:') || name.startsWith('outcome_value:');

// measureOptions is the picker's options. deciding lists what can be a primary metric or a guardrail; else every
// measure, the ones that never decide last. Each has its label, its description as the hint, and its group.
export function measureOptions(measures: Measure[], deciding: boolean): Option[] {
  const out: (Option & { at: number })[] = [];
  for (const m of measures) {
    if (m.family || (deciding && !m.decides)) continue;
    const group = !m.decides ? SHOWN : m.name.startsWith('outcome:') ? OUTCOMES : (GROUP[m.unit] ?? 'Tokens and counts');
    out.push({ value: m.name, label: m.label, hint: m.description, group, at: ORDER.indexOf(group) });
  }
  // A stable sort keeps the catalog's order inside each group.
  return out.sort((a, b) => a.at - b.at).map(({ at: _, ...o }) => o);
}

const SCALE: Record<string, number> = { ratio: 100 };
const LABEL: Record<string, string> = { ratio: 'points', usd: 'USD', ms: 'ms', tokens: 'tokens' };
// round drops the float noise a scale adds: 0.07 * 100 is 7, not 7.000000000000001.
const round = (n: number) => Number(n.toPrecision(12));
const factor = (m: Measure | undefined, relative: boolean) => (relative ? 100 : (SCALE[m?.unit ?? ''] ?? 1));

// toShown is a guardrail's max_worse as the form shows it: a relative one in percent of the control, an absolute
// ratio in points; usd, ms, tokens and counts as stored. fromShown turns it back.
export function toShown(m: Measure | undefined, g: { max_worse: number; relative?: boolean }): number {
  return round(g.max_worse * factor(m, !!g.relative));
}

export function fromShown(m: Measure | undefined, shown: number, relative: boolean): number {
  return round(shown / factor(m, relative));
}

// unitLabel is the unit the shown number is in: "%", "points", "USD", "ms", "tokens", or "" for a plain number.
export function unitLabel(m: Measure | undefined, relative: boolean): string {
  return relative ? '%' : (LABEL[m?.unit ?? ''] ?? '');
}

// useMeasures is METRICS and the outcomes of the newest 500, read once for every picker on the page. The outcomes
// only add options: until they come, or when they cannot be read, the pickers offer METRICS.
export function useMeasures(): { measures: Measure[]; options(deciding: boolean): Option[]; find(name: string): Measure | undefined; loading: boolean } {
  const outcomes = useSharedGet<S['OutcomeList']>('/admin/v1/outcomes', { limit: 500 });
  const measures = useMemo(() => withOutcomes((outcomes.data?.outcomes ?? []).map((o) => o.name)), [outcomes.data]);
  const lists = useMemo(() => ({ deciding: measureOptions(measures, true), all: measureOptions(measures, false) }), [measures]);
  return {
    measures,
    options: (deciding) => (deciding ? lists.deciding : lists.all),
    find: (name) => findMeasure(name, measures),
    loading: outcomes.loading && !outcomes.data,
  };
}
