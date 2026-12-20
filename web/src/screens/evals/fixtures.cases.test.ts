// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { casePage } from './fixtures.cases';
import { explains } from './fixtures';

describe('the demo cases', () => {
  it('pass or fail on the measure the run reads, as the server: the code score while no judge counts', () => {
    const page = casePage('run-q2');
    expect(page.measure).toBe('code_score');
    const row = page.cases[0];
    const rs = explains['run-q2'][row.case].results
      .filter((x) => x.candidate === row.answers[0].candidate && x.status !== 'error' && x.status !== 'skipped' && typeof x.code_score === 'number');
    expect(row.answers[0].score).toBeCloseTo(rs.reduce((n, x) => n + (x.code_score as number), 0) / rs.length);
    expect(casePage('run-pair-1').measure).toBe('score');
  });

  it('name a judge check in neither list while the code score counts, as the server, and in them on the full score', () => {
    const named = (p: ReturnType<typeof casePage>) => p.cases.flatMap((c) => c.answers.flatMap((a) => [...(a.failed ?? []), ...(a.grader_errors ?? [])]));
    expect(named(casePage('run-q2'))).not.toContain('helpful/helpful');
    const full = named(casePage('run-q2', {}, 0, 'score'));
    expect(full).toContain('helpful/helpful');
    expect(casePage('run-q2', {}, 0, 'score').cases.find((c) => c.case === 'c05')?.answers[0].grader_errors).toEqual(['helpful/helpful']);
  });
});
