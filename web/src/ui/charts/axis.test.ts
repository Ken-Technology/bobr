// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { axisText, onAxis } from './axis';

describe('axisText', () => {
  it('writes money short: whole dollars, cents under a dollar, thousands as k', () => {
    expect([0, 400, 0.5, 1200].map((v) => axisText(v, 'usd'))).toEqual(['$0', '$400', '$0.50', '$1.2k']);
  });

  it('writes a ratio as a percent and milliseconds as a duration', () => {
    expect(axisText(0.2, 'ratio')).toBe('20%');
    expect([400, 1200].map((v) => axisText(v, 'ms'))).toEqual(['400\u00a0ms', '1.2\u00a0s']);
  });

  it("says a gridline's own value: a round step the short form would round away keeps its digits, so no two labels are alike", () => {
    // An error rate up to 0.12%: one decimal would word the gridlines "0.0%", "0.1%" and "0.1%".
    expect([0, 0.0004, 0.0008, 0.0012].map((v) => axisText(v, 'ratio'))).toEqual(['0%', '0.04%', '0.08%', '0.12%']);
    expect([0.0025, 0.005, 0.0075, 0.125, 0.25].map((v) => axisText(v, 'ratio'))).toEqual(['0.25%', '0.5%', '0.75%', '12.5%', '25%']);
    // What one decimal says whole is written as before.
    expect([0.01, 0.02, 0.03, 0.002].map((v) => axisText(v, 'ratio'))).toEqual(['1.0%', '2.0%', '3.0%', '0.2%']);
    // A count and a time in steps under one, and steps of two and a half.
    expect([0.2, 0.4, 2.5, 5, 7.5].map((v) => axisText(v, 'count'))).toEqual(['0.2', '0.4', '2.5', '5', '7.5']);
    expect([0.2, 0.4, 250, 1250, 2500, 12500, 25000].map((v) => axisText(v, 'ms'))).toEqual(['0.2\u00a0ms', '0.4\u00a0ms', '250\u00a0ms', '1.25\u00a0s', '2.5\u00a0s', '12.5\u00a0s', '25\u00a0s']);
    // Money under a dollar: whole cents as money writes them, a half cent with its digit.
    expect([0.025, 0.05, 0.075, 0.004].map((v) => axisText(v, 'usd'))).toEqual(['$0.025', '$0.05', '$0.075', '$0.0040']);
  });

  it('words every gridline of one axis in one unit and one precision, and zero as a bare 0 in that unit', () => {
    const axis = (ticks: number[], unit: string) => ticks.map((v) => axisText(v, unit, ticks));
    // Seconds down to zero: not "0 ms" under "2.0 s".
    expect(axis([0, 2000, 4000, 6000], 'ms')).toEqual(['0\u00a0s', '2.0\u00a0s', '4.0\u00a0s', '6.0\u00a0s']);
    expect(axis([0, 400, 800, 1200], 'ms')).toEqual(['0\u00a0s', '0.4\u00a0s', '0.8\u00a0s', '1.2\u00a0s']);
    expect(axis([0, 10000, 20000, 30000], 'ms')).toEqual(['0\u00a0s', '10\u00a0s', '20\u00a0s', '30\u00a0s']);
    expect(axis([0, 2500, 5000, 7500], 'ms')).toEqual(['0\u00a0s', '2.5\u00a0s', '5.0\u00a0s', '7.5\u00a0s']);
    expect(axis([0, 300, 600, 900], 'ms')).toEqual(['0\u00a0ms', '300\u00a0ms', '600\u00a0ms', '900\u00a0ms']);
    // A percent: not "5.0%" between "10%" and "0%".
    expect(axis([0, 0.05, 0.1, 0.15], 'ratio')).toEqual(['0%', '5%', '10%', '15%']);
    expect(axis([0, 0.04, 0.08, 0.12], 'ratio')).toEqual(['0%', '4%', '8%', '12%']);
    expect(axis([0, 0.02, 0.04, 0.06], 'ratio')).toEqual(['0%', '2.0%', '4.0%', '6.0%']);
    expect(axis([0, 0.025, 0.05, 0.075], 'ratio')).toEqual(['0%', '2.5%', '5.0%', '7.5%']);
    expect(axis([0, 0.0004, 0.0008, 0.0012], 'ratio')).toEqual(['0%', '0.04%', '0.08%', '0.12%']);
    // A count and money: thousands down to zero, and cents on every line or on none.
    // A gridline under a thousand keeps the axis whole: "1,000" over "500", not "1k" over "500" or "0.5k".
    expect(axis([0, 500, 1000, 1500], 'count')).toEqual(['0', '500', '1,000', '1,500']);
    expect(axis([0, 2500, 5000, 7500], 'count')).toEqual(['0', '2.5k', '5.0k', '7.5k']);
    expect(axis([0, 500_000, 1_000_000, 1_500_000], 'tokens')).toEqual(['0', '0.5M', '1.0M', '1.5M']);
    expect(axis([0, 1000, 2000, 3000], 'count')).toEqual(['0', '1k', '2k', '3k']);
    expect(axis([0, 5e6, 10e6, 15e6], 'tokens')).toEqual(['0', '5M', '10M', '15M']);
    expect(axis([0, 2.5, 5, 7.5], 'count')).toEqual(['0', '2.5', '5.0', '7.5']);
    expect(axis([0, 50, 100, 150], 'usd')).toEqual(['$0', '$50', '$100', '$150']);
    expect(axis([0, 0.2, 0.4, 0.6], 'usd')).toEqual(['$0', '$0.20', '$0.40', '$0.60']);
    expect(axis([0, 0.025, 0.05, 0.075], 'usd')).toEqual(['$0', '$0.025', '$0.050', '$0.075']);
    expect(axis([0, 400, 800, 1200], 'usd')).toEqual(['$0', '$400', '$800', '$1,200']);
    expect(axis([0, 2000, 4000, 6000], 'usd')).toEqual(['$0', '$2k', '$4k', '$6k']);
    // An axis that goes under zero keeps the unit and the precision of its longest reach.
    expect(axis([-2000, 0, 2000, 4000], 'ms')).toEqual(['-2.0\u00a0s', '0\u00a0s', '2.0\u00a0s', '4.0\u00a0s']);
  });

  it('knows the axis a chart is wording: inside onAxis a label needs no third argument', () => {
    const ticks = [0, 2000, 4000, 6000];
    expect(onAxis(ticks, () => ticks.map((v) => axisText(v, 'ms')))).toEqual(['0\u00a0s', '2.0\u00a0s', '4.0\u00a0s', '6.0\u00a0s']);
    // Outside it a value is worded alone, as before.
    expect(axisText(0, 'ms')).toBe('0\u00a0ms');
    // An axis inside another gives the outer one back, also when the wording throws.
    expect(onAxis(ticks, () => {
      expect(() => onAxis([0, 300], () => { throw new Error('x'); })).toThrow('x');
      return axisText(0, 'ms');
    })).toBe('0\u00a0s');
  });

  it('writes anything else as a count', () => {
    expect([0, 400, 1200].map((v) => axisText(v, 'count'))).toEqual(['0', '400', '1.2k']);
    expect(axisText(1200, 'tokens')).toBe('1.2k');
  });
});
