// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { findMeasure, fromShown, measureLabel, measureOptions, METRICS, toShown, unitLabel, withOutcomes } from './measures';

const measures = withOutcomes(['reply', 'resolved', 'reply']);
const find = (name: string) => findMeasure(name, measures);

describe('measures', () => {
  it('options group the metrics by unit and leave shown-only measures out of deciding lists', () => {
    const deciding = measureOptions(measures, true);
    const groups = [...new Set(deciding.map((o) => o.group))];
    expect(groups).toEqual(['Cost', 'Rates', 'Speed', 'Tokens and counts', 'Outcomes your app reports']);
    const byGroup = (g: string) => deciding.filter((o) => o.group === g).map((o) => o.value);
    expect(byGroup('Cost')).toEqual(['cost_per_call', 'cost_per_ok_call']);
    expect(byGroup('Rates')).toEqual(['error_rate', 'fallback_rate', 'cache_read_share', 'response_cache_hit_rate']);
    expect(byGroup('Speed')).toEqual(['latency_ms', 'ttft_ms']);
    for (const name of ['calls_per_unit', 'latency_p50', 'latency_p95', 'ttft_p95', 'outcome:', 'score:']) {
      expect(deciding.some((o) => o.value === name), name).toBe(false);
    }
    const cost = deciding.find((o) => o.value === 'cost_per_call')!;
    expect(cost.label).toBe('Cost per call');
    expect(cost.hint).toMatch(/^What an arm spends per call/);

    // Also show lists every measure: the ones that never decide last, under their own group.
    const all = measureOptions(measures, false);
    expect(all.filter((o) => o.group === 'Shown, never decide').map((o) => o.value)).toEqual(['calls_per_unit', 'latency_p50', 'latency_p95', 'ttft_p95']);
    expect(all.at(-1)!.group).toBe('Shown, never decide');
    expect(all.some((o) => o.value === 'outcome:')).toBe(false);
  });

  it('outcome names become outcome: options', () => {
    const outcomes = measureOptions(measures, true).filter((o) => o.group === 'Outcomes your app reports');
    // Each name once, in the order the newest outcomes give them.
    expect(outcomes.map((o) => o.value)).toEqual(['outcome:reply', 'outcome:resolved']);
    expect(outcomes[0].label).toBe('Outcome rate of reply');
    expect(find('outcome:reply')).toMatchObject({ unit: 'ratio', better: 'higher', decides: true });
    // A name the server would refuse is no option.
    expect(withOutcomes(['Bad Name']).some((m) => m.name.startsWith('outcome:B'))).toBe(false);
  });

  it('findMeasure takes the metric names and the three families with a valid name', () => {
    for (const name of ['cost_per_call', 'latency_p95', 'outcome:reply', 'outcome:booked', 'outcome_value:refund', 'score:helpful', 'score:a.b-c_1']) {
      expect(findMeasure(name, measures) !== undefined, name).toBe(true);
    }
    for (const name of ['', 'cost', 'outcome:', 'score:', 'outcome:Reply', 'score:-x', 'outcomes:reply', 'outcome_value', 'latency']) {
      expect(findMeasure(name, measures) !== undefined, name).toBe(false);
    }
  });

  it('toShown and fromShown round-trip relative, ratio points and usd', () => {
    const errors = find('error_rate');
    const cost = find('cost_per_call');
    const latency = find('latency_ms');
    // relative: a percent of the control
    expect(toShown(latency, { max_worse: 0.1, relative: true })).toBe(10);
    expect(fromShown(latency, 10, true)).toBe(0.1);
    expect(unitLabel(latency, true)).toBe('%');
    // an absolute ratio: points
    expect(toShown(errors, { max_worse: 0.005 })).toBe(0.5);
    expect(fromShown(errors, 0.5, false)).toBe(0.005);
    expect(toShown(errors, { max_worse: 0.07 })).toBe(7);
    expect(fromShown(errors, 7, false)).toBe(0.07);
    expect(unitLabel(errors, false)).toBe('points');
    // usd, ms and tokens as stored
    expect(toShown(cost, { max_worse: 0.0004 })).toBe(0.0004);
    expect(fromShown(cost, 0.0004, false)).toBe(0.0004);
    expect(unitLabel(cost, false)).toBe('USD');
    expect(unitLabel(latency, false)).toBe('ms');
    expect(unitLabel(find('output_tokens'), false)).toBe('tokens');
    // a typed outcome_value: or score: has no known unit: the number as stored, better higher
    for (const name of ['score:helpful', 'outcome_value:refund']) {
      const typed = find(name);
      expect(typed, name).toMatchObject({ unit: '', better: 'higher', decides: true });
      expect(toShown(typed, { max_worse: 0.3 })).toBe(0.3);
      expect(fromShown(typed, 0.3, false)).toBe(0.3);
      expect(unitLabel(typed, false)).toBe('');
    }
    expect(measureLabel('score:helpful', measures)).toBe('Score of helpful');
    expect(measureLabel('error_rate', measures)).toBe('Error rate');
    expect(measureLabel('made_up', measures)).toBe('made_up');
  });

  it('lists the call metrics of internal/core/ab.go, in its order, then the three families', () => {
    expect(METRICS.map((m) => m.name)).toEqual([
      'cost_per_call', 'cost_per_ok_call', 'error_rate', 'fallback_rate', 'latency_ms', 'ttft_ms', 'input_tokens', 'output_tokens',
      'reasoning_tokens', 'cache_read_share', 'response_cache_hit_rate', 'calls_per_unit', 'latency_p50', 'latency_p95', 'ttft_p95',
      'outcome:', 'outcome_value:', 'score:',
    ]);
    expect(METRICS.filter((m) => !m.decides).map((m) => m.name)).toEqual(['calls_per_unit', 'latency_p50', 'latency_p95', 'ttft_p95']);
    expect(METRICS.filter((m) => m.better === 'higher' && !m.family).map((m) => m.name)).toEqual(['cache_read_share', 'response_cache_hit_rate']);
  });
});
