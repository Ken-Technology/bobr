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
});
