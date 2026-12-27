// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { axisText } from './axis';

describe('axisText', () => {
  it('writes money short: whole dollars, cents under a dollar, thousands as k', () => {
    expect([0, 400, 0.5, 1200].map((v) => axisText(v, 'usd'))).toEqual(['$0', '$400', '$0.50', '$1.2k']);
  });

  it('writes a ratio as a percent and milliseconds as a duration', () => {
    expect(axisText(0.2, 'ratio')).toBe('20%');
    expect([400, 1200].map((v) => axisText(v, 'ms'))).toEqual(['400 ms', '1.2 s']);
  });

  it("says a gridline's own value: a round step the short form would round away keeps its digits, so no two labels are alike", () => {
    // An error rate up to 0.12%: one decimal would word the gridlines "0.0%", "0.1%" and "0.1%".
    expect([0, 0.0004, 0.0008, 0.0012].map((v) => axisText(v, 'ratio'))).toEqual(['0%', '0.04%', '0.08%', '0.12%']);
    expect([0.0025, 0.005, 0.0075, 0.125, 0.25].map((v) => axisText(v, 'ratio'))).toEqual(['0.25%', '0.5%', '0.75%', '12.5%', '25%']);
    // What one decimal says whole is written as before.
    expect([0.01, 0.02, 0.03, 0.002].map((v) => axisText(v, 'ratio'))).toEqual(['1.0%', '2.0%', '3.0%', '0.2%']);
    // A count and a time in steps under one, and steps of two and a half.
    expect([0.2, 0.4, 2.5, 5, 7.5].map((v) => axisText(v, 'count'))).toEqual(['0.2', '0.4', '2.5', '5', '7.5']);
    expect([0.2, 0.4, 250, 1250, 2500, 12500, 25000].map((v) => axisText(v, 'ms'))).toEqual(['0.2 ms', '0.4 ms', '250 ms', '1.25 s', '2.5 s', '12.5 s', '25 s']);
    // Money under a dollar: whole cents as money writes them, a half cent with its digit.
    expect([0.025, 0.05, 0.075, 0.004].map((v) => axisText(v, 'usd'))).toEqual(['$0.025', '$0.05', '$0.075', '$0.0040']);
  });

  it('writes anything else as a count', () => {
    expect([0, 400, 1200].map((v) => axisText(v, 'count'))).toEqual(['0', '400', '1.2k']);
    expect(axisText(1200, 'tokens')).toBe('1.2k');
  });
});
