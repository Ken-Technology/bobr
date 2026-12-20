// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { blankCandidate, candidateString, variantsOf } from './candidates';

describe('candidateString', () => {
  it('writes each candidate as the server reads it', () => {
    expect(candidateString({ kind: 'variant', variant: 'concise' })).toBe('variant:concise');
    expect(candidateString({ kind: 'stable' })).toBe('stable');
    expect(candidateString({ kind: 'model', model: 'large-1' })).toBe('model:large-1');
    expect(candidateString({ kind: 'model', model: 'large-1', thinking: 'high' })).toBe('model:large-1,thinking=high');
  });

  it('writes a model with its thinking level, longest reply and temperature, in that order', () => {
    expect(candidateString({ kind: 'model', model: 'large-1', maxTokens: 512 })).toBe('model:large-1,max_tokens=512');
    expect(candidateString({ kind: 'model', model: 'large-1', temperature: 0 })).toBe('model:large-1,temperature=0');
    expect(candidateString({ kind: 'model', model: 'large-1', thinking: 'low', maxTokens: 512, temperature: 0.7 }))
      .toBe('model:large-1,thinking=low,max_tokens=512,temperature=0.7');
  });
});

describe('blankCandidate', () => {
  it('starts a row of each kind with nothing picked', () => {
    expect(blankCandidate('variant')).toEqual({ kind: 'variant', variant: '' });
    expect(blankCandidate('model')).toEqual({ kind: 'model', model: '' });
    expect(blankCandidate('stable')).toEqual({ kind: 'stable' });
  });
});

describe('variantsOf', () => {
  it('lists an operation variants, each with its model when its settings set one', () => {
    const op = { spec: { variants: [{ name: 'default' }, { name: 'concise', settings: { model: 'large-1' } }] } };
    expect(variantsOf(op as never)).toEqual([{ name: 'default' }, { name: 'concise', model: 'large-1' }]);
  });

  it('gives an operation with no variants its one variant, default', () => {
    expect(variantsOf({ spec: { group: 'support', type: 'chat' } } as never)).toEqual([{ name: 'default' }]);
    expect(variantsOf(undefined)).toEqual([{ name: 'default' }]);
  });
});
