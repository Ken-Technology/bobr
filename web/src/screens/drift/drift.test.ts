// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { band, type DriftAnswerRow, driftQuery, type DriftSeries, flagDays, groupDrift } from './drift';

function row(question: string, vendor: string, day: string, value: number | null, flags: DriftAnswerRow['flags'] = []): DriftAnswerRow {
  return {
    operation: 'lead.fit', question, kind: 'boolean', vendor, day, n: 100, abstained: 0, value, baseline_n: 1400, baseline: 0.9,
    abstain_rate: 0, baseline_abstain_rate: 0, flags,
  };
}

describe('drift', () => {
  it('groupDrift splits rows by operation, question and vendor', () => {
    const groups = groupDrift([
      row('size', 'fake-w2', '2026-11-25', 0.5),
      row('b2b', 'fake-w2', '2026-11-26', 0.8),
      row('b2b', 'fake-w1', '2026-11-26', 0.4, ['shift']),
      row('size', 'fake-w1', '2026-11-26', 0.6),
      row('b2b', 'fake-w1', '2026-11-25', 0.9),
      row('size', 'fake-w2', '2026-11-24', 0.7),
    ]);
    expect(groups.map((g) => `${g.operation} / ${g.question}`)).toEqual(['lead.fit / b2b', 'lead.fit / size']);
    expect(groups[0].kind).toBe('boolean');
    for (const g of groups) expect(g.series.map((s) => s.vendor)).toEqual(['fake-w1', 'fake-w2']);
    expect(groups[0].series[0].points.map((p) => [p.day, p.value, p.flags])).toEqual([
      ['2026-11-25', 0.9, []],
      ['2026-11-26', 0.4, ['shift']],
    ]);
    expect(groups[1].series[1].points.map((p) => p.day)).toEqual(['2026-11-24', '2026-11-25']);
  });

  it('groupDrift keeps a flag it does not know', () => {
    const odd = { ...row('b2b', 'fake-w1', '2026-11-26', 0.4), flags: ['spike'] } as unknown as DriftAnswerRow;
    expect(groupDrift([odd])[0].series[0].points[0].flags).toEqual(['spike']);
  });

  it('band clips to 0 and 1', () => {
    expect(band(0.9, 0.15)).toEqual([0.75, 1]);
    expect(band(0.05, 0.15)).toEqual([0, 0.2]);
    expect(band(null, 0.15)).toBeNull();
    expect(band(2, 0.25, Infinity)).toEqual([1.75, 2.25]);
  });

  it('flagDays lists the days of each flag', () => {
    const point = (day: string, flags: string[]) => ({ day, value: 0.5, baseline: 0.9, flags, disagreeWith: [] });
    const s: DriftSeries = {
      vendor: 'fake-w1',
      points: [point('2026-11-23', []), point('2026-11-24', ['abstain']), point('2026-11-25', ['shift']), point('2026-11-26', ['shift'])],
    };
    expect(flagDays(s)).toEqual({ shift: ['2026-11-25', '2026-11-26'], abstain: ['2026-11-24'] });
  });

  it('driftQuery reads the defaults', () => {
    expect(driftQuery(new URLSearchParams())).toEqual({ operation: '', question: '', days: 14, min: 50, threshold: 0.15 });
    const q = driftQuery(new URLSearchParams('operation=lead.fit&question=b2b&days=30&threshold=0.2'));
    expect(q).toEqual({ operation: 'lead.fit', question: 'b2b', days: 30, min: 50, threshold: 0.2 });
    // A value the report refuses falls back to the default.
    expect(driftQuery(new URLSearchParams('days=0&min=x&threshold=2'))).toMatchObject({ days: 14, min: 50, threshold: 0.15 });
  });
});
