// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { mismatchText } from './mismatchText';

describe('mismatchText', () => {
  it('draws the names of a thinking warning in mono', () => {
    expect(mismatchText('operation agents.plan takes thinking low from group support, but model mid-1 has no thinking control: no level is sent'))
      .toBe('operation `agents.plan` takes thinking low from group `support`, but model `mid-1` has no thinking control: no level is sent');
    expect(mismatchText('operation agents.plan variant b asks for thinking max, but family large (now model large-1) has only low and high: it is sent high'))
      .toBe('operation `agents.plan` variant `b` asks for thinking max, but family `large` (now model `large-1`) has only low and high: it is sent high');
    expect(mismatchText('override t0 asks for thinking low, but model small-2 has no thinking control: no level is sent'))
      .toBe('override `t0` asks for thinking low, but model `small-2` has no thinking control: no level is sent');
  });
});
