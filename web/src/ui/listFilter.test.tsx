// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import type { Facet } from './filter';
import { matchesText, useListFilter } from './listFilter';

const FACETS: Facet[] = [{ key: 'kind', label: 'kind', values: ['cases', 'labels'] }];

describe('matchesText', () => {
  it('matches any field that holds the text, case aside, and everything with no text', () => {
    expect(matchesText('', 'a')).toBe(true);
    expect(matchesText('  ', undefined)).toBe(true);
    expect(matchesText('Gold', 'support-gold', undefined)).toBe(true);
    expect(matchesText('reply', 'support-gold', 'support.reply')).toBe(true);
    expect(matchesText('rerank', 'support-gold', undefined, 'support.reply')).toBe(false);
  });
});

describe('useListFilter', () => {
  afterEach(() => {
    window.location.hash = '';
  });

  it('reads the facets and the text from the address, and scopes the ticks by them', () => {
    window.location.hash = '#/datasets?kind=labels&q=help&other=x';
    const { result } = renderHook(() => useListFilter('datasets', FACETS));
    expect(result.current.filters).toEqual({ kind: 'labels' });
    expect(result.current.q).toBe('help');
    expect(result.current.filtering).toBe(true);
    expect(result.current.scope).toBe('kind:labels help');
    expect(result.current.clear).toBe('#/datasets');
  });

  it('is not filtering with nothing set', () => {
    window.location.hash = '#/datasets';
    const { result } = renderHook(() => useListFilter('datasets', FACETS));
    expect(result.current.filtering).toBe(false);
    expect(result.current.scope).toBe('');
  });

  it('writes a change into the address', async () => {
    window.location.hash = '#/datasets';
    const { result } = renderHook(() => useListFilter('datasets', FACETS));
    act(() => result.current.onChange({ kind: 'cases' }, 'gold'));
    expect(window.location.hash).toBe('#/datasets?kind=cases&q=gold');
    act(() => result.current.onChange({}, ''));
    expect(window.location.hash).toBe('#/datasets');
  });
});
