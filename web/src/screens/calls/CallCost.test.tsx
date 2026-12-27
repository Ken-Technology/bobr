// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { CallCost, hasCost } from './CallCost';

const said = (usd: number | undefined, status: string) => render(<CallCost usd={usd} status={status} />).container.querySelector('.chip')!;

describe('one call\'s cost', () => {
  it('is a dash for a call that did not answer and has no cost recorded', () => {
    expect(said(0, 'error').textContent).toBe('–');
    expect(said(undefined, 'refused').textContent).toBe('–');
    expect(said(0, 'error').getAttribute('title')).toBe('No cost recorded');
    expect(hasCost(0, 'error')).toBe(false);
  });

  it('is the amount for a failed call the vendor billed, and the zero of one that answered for free', () => {
    expect(said(0.0042, 'error').textContent).toBe('$0.0042');
    expect(said(0, 'ok').textContent).toBe('$0.00');
  });
});
