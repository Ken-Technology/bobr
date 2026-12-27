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

  it('writes anything else as a count', () => {
    expect([0, 400, 1200].map((v) => axisText(v, 'count'))).toEqual(['0', '400', '1.2k']);
    expect(axisText(1200, 'tokens')).toBe('1.2k');
  });
});
