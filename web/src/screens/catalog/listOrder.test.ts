// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { orderHref, orderOf, sortOf } from './listOrder';

const FIRST = { key: 'name', dir: 'asc' } as const;
const KEYS = ['name', 'models'];

describe('a list order in the address', () => {
  it('reads a column ascending, and descending after a minus', () => {
    expect(sortOf('models', KEYS, FIRST)).toEqual({ key: 'models', dir: 'asc' });
    expect(sortOf('-models', KEYS, FIRST)).toEqual({ key: 'models', dir: 'desc' });
  });

  it('reads no order, and one that names no column, as the list starts', () => {
    expect(sortOf(null, KEYS, FIRST)).toEqual(FIRST);
    expect(sortOf('', KEYS, FIRST)).toEqual(FIRST);
    expect(sortOf('-nope', KEYS, FIRST)).toEqual(FIRST);
  });

  it('writes the first order as nothing, and every other as its column', () => {
    expect(orderOf(FIRST, FIRST)).toBeUndefined();
    expect(orderOf({ key: 'name', dir: 'desc' }, FIRST)).toBe('-name');
    expect(orderOf({ key: 'models', dir: 'asc' }, FIRST)).toBe('models');
  });

  it('sets the order in an address and keeps its other parameters', () => {
    expect(orderHref('#/vendors', '-models')).toBe('#/vendors?order=-models');
    expect(orderHref('#/vendors?adapter=mapped&q=fake', 'models')).toBe('#/vendors?adapter=mapped&q=fake&order=models');
    expect(orderHref('#/vendors?order=-models&q=fake', undefined)).toBe('#/vendors?q=fake');
    expect(orderHref('#/vendors?order=-models', undefined)).toBe('#/vendors');
  });
});
