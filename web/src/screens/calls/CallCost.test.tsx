// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { CallCost, costDigits, costText, hasCost } from './CallCost';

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

describe('a column of costs', () => {
  it('has four digits after the point when a cost of it is under a cent, else two', () => {
    expect(costDigits([0.01, 0.68, 0.42])).toBe(2);
    expect(costDigits([0.01, 0.000059, 0.68])).toBe(4);
    expect(costDigits([0, undefined, 1.5])).toBe(2);     // a free call and a call with no cost need no more
    expect(costDigits([0.00996])).toBe(2);               // what two decimals write as a cent is one
    expect(costDigits([])).toBe(2);
  });

  it('writes every cost with the same digits, so the cheapest call has no longer a chip than the dearest', () => {
    const column = [0.01, 0.68, 0.000059, 0.003, 0.00096, 0.0051, 0.0123, 1204.5, 0];
    expect(column.map((usd) => costText(usd, 4))).toEqual(['$0.0100', '$0.6800', '$0.0001', '$0.0030', '$0.0010', '$0.0051', '$0.0123', '$1,204.5000', '$0.0000']);
    expect([0.01, 0.68, 12, 0].map((usd) => costText(usd, 2))).toEqual(['$0.01', '$0.68', '$12.00', '$0.00']);
    // An amount the digits would write as nothing is said to be under the smallest one they write.
    expect(costText(0.00002, 4)).toBe('<$0.0001');
    // Without digits it is money's own.
    expect(costText(0.000059)).toBe('$0.000059');
  });

  it('keeps the whole amount in the chip\'s tooltip when the digits cut it', () => {
    const cut = render(<CallCost usd={0.000059} status="ok" digits={4} />).container.querySelector('.chip')!;
    expect(cut.textContent).toBe('$0.0001');
    expect(cut.getAttribute('title')).toBe('$0.000059');
    const whole = render(<CallCost usd={0.01} status="ok" digits={4} />).container.querySelector('.chip')!;
    expect(whole.textContent).toBe('$0.0100');
    expect(whole.getAttribute('title')).toBeNull();
    // The dash of a call with no cost stays the dash.
    expect(render(<CallCost usd={0} status="error" digits={4} />).container.querySelector('.chip')!.textContent).toBe('–');
  });
});
