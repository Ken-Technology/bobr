// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { headTotal, shortCount } from './total';

const drawn = (v: number, unit: 'count' | 'usd' | 'ratio' | 'ms') => render(<p>{headTotal(v, unit)}</p>).container.querySelector('p')!;

describe('the total in a card\'s header', () => {
  it('writes a count of a million or more short, with four digits', () => {
    expect(shortCount(724_900_000)).toBe('724.9M');
    expect(shortCount(70_468_950)).toBe('70.47M');
    expect(shortCount(308_326_400)).toBe('308.3M');
    expect(shortCount(1_000_000)).toBe('1M');
    expect(shortCount(1_234_567_890)).toBe('1.235B');
    expect(shortCount(-2_500_000)).toBe('-2.5M');
  });

  it('never writes a thousand millions: that is a billion', () => {
    expect(shortCount(999_940_000)).toBe('999.9M');
    expect(shortCount(999_960_000)).toBe('1B');
  });

  it('leaves a count under a million whole', () => {
    expect(shortCount(999_999)).toBeUndefined();
    expect(shortCount(0)).toBeUndefined();
    expect(drawn(999_999, 'count').textContent).toBe('999,999');
    expect(drawn(999_999, 'count').querySelector('[title]')).toBeNull();
  });

  it('keeps the whole number in the title of a short one', () => {
    const p = drawn(70_468_950, 'count');
    expect(p.textContent).toBe('70.47M');
    expect(p.querySelector('span')!.getAttribute('title')).toBe('70,468,950');
  });

  it('writes an amount of a million or more short too, with the whole amount in its title', () => {
    const p = drawn(1_234_567.5, 'usd');
    expect(p.textContent).toBe('$1.2M');
    expect(p.querySelector('span')!.getAttribute('title')).toBe('$1,234,567.50');
    expect(drawn(-2_500_000, 'usd').textContent).toBe('-$2.5M');
  });

  it('leaves an amount under a million whole, cents and all', () => {
    expect(drawn(999_999.5, 'usd').textContent).toBe('$999,999.50');
    expect(drawn(999_999.5, 'usd').querySelector('[title]')).toBeNull();
    expect(drawn(0.0042, 'usd').textContent).toBe('$0.0042');
  });

  it('writes a ratio and a time as every list does, whatever their size', () => {
    expect(drawn(0.25, 'ratio').textContent).toBe('25%');
    expect(drawn(2_000_000, 'ms').textContent).toBe('2000\u00a0s');
    expect(drawn(2_000_000, 'ms').querySelector('[title]')).toBeNull();
  });
});
