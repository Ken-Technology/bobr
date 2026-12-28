// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { costDecimals, money } from '../../lib/format';
import { CostChip } from '../../ui/Chip';
import { CallCost, CostCell, costDigits, costFact, costText, CostValue, hasCost } from './CallCost';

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
    expect(said(0, 'ok').textContent).toBe('$0.0000');
  });

  it('has four decimals under a dollar and two from a dollar, with no column around it', () => {
    expect([0.0114, 0.03, 0.6804, 1.25].map((usd) => said(usd, 'ok').textContent)).toEqual(['$0.0114', '$0.0300', '$0.6804', '$1.25']);
    expect(said(0.0114, 'ok').hasAttribute('title')).toBe(false);
    const cut = said(0.0000032, 'ok');
    expect([cut.textContent, cut.getAttribute('title')]).toEqual(['<$0.0001', '$0.0000032']);
  });

  it('reads the same as plain text: the words of the chip, with the whole amount in the tooltip of one that is cut', () => {
    const text = (usd: number, digits?: number) => render(<CostValue usd={usd} digits={digits} />).container;
    expect([0.0114, 1.25, 0].map((usd) => text(usd).textContent)).toEqual(['$0.0114', '$1.25', '$0.0000']);
    expect(text(1.25, 4).textContent).toBe('$1.2500');
    expect(text(0.0114).querySelector('[title]')).toBeNull();
    expect([text(0.0000032).textContent, text(0.0000032).querySelector('[title]')!.getAttribute('title')]).toEqual(['<$0.0001', '$0.0000032']);
  });
});

describe('a column of costs', () => {
  it("has the decimals the kit's costDecimals gives its amounts: four with an amount under a dollar, else two", () => {
    expect(costDigits([0.01, 0.68, 0.42])).toBe(4);
    expect(costDigits([0.000059, 12])).toBe(4);
    expect(costDigits([1.25, 12])).toBe(2);
    expect(costDigits([0, 1.5])).toBe(4);                // a free call is "$0.0000"
    expect(costDigits([undefined, 1.5])).toBe(2);        // a call with no cost recorded is a dash, not an amount
    expect(costDigits([])).toBe(2);
    expect(costDigits([0.01, undefined, 3])).toBe(costDecimals([0.01, 3]));
  });

  it("writes every cost with the same decimals, as the kit's money does", () => {
    const column = [0.01, 0.68, 0.003, 0.00096, 0.0051, 0.0123, 1204.5, 0];
    expect(column.map((usd) => costText(usd, 4))).toEqual(['$0.0100', '$0.6800', '$0.0030', '$0.0010', '$0.0051', '$0.0123', '$1,204.5000', '$0.0000']);
    expect(column.map((usd) => costText(usd, 4))).toEqual(column.map((usd) => money(usd, 4)));
    expect([0.01, 0.68, 12, 0].map((usd) => costText(usd, 2))).toEqual(['$0.01', '$0.68', '$12.00', '$0.00']);
    // An amount under the least the decimals say reads as under it: a cost never reads as zero, and never gets
    // more decimals than its column has.
    expect(costText(0.00002, 4)).toBe('<$0.0001');
    // Without digits it is one cost with no column around it.
    expect([0.000059, 0.03, 1.25].map((usd) => costText(usd))).toEqual(['<$0.0001', '$0.0300', '$1.25']);
  });

  it("is the kit's cost chip, with the column's decimals and digits of one width", () => {
    const one = render(<CallCost usd={0.01} status="ok" digits={4} />).container.querySelector('.chip')!;
    expect(one.textContent).toBe('$0.0100');
    expect(one.classList.contains('nums')).toBe(true);
    expect(one.querySelector('svg')).not.toBeNull();     // the cost icon, as on every cost chip
    const cell = render(<CostCell usd={0.0042} digits={4} />).container.querySelector('.chip')!;
    expect(cell.textContent).toBe('$0.0042');
    expect(cell.className).toBe(render(<CostChip usd={0.0042} digits={4} />).container.querySelector('.chip')!.className);
    // The dash of a call with no cost stays the dash.
    expect(render(<CallCost usd={0} status="error" digits={4} />).container.querySelector('.chip')!.textContent).toBe('–');
  });

  it('a cost said with no tooltip never rounds an amount away: money\'s own text where the digits would', () => {
    // The column's digits where they hold the amount, as the row beside the open call says it.
    expect(costFact(0.0114, 4)).toBe('$0.0114');
    expect(costFact(0.0114, 2)).toBe('$0.01');
    expect(costFact(0.25, 4)).toBe('$0.2500');
    expect(costFact(0.01234, 4)).toBe('$0.0123'); // money has no more to say of it: "$0.01"
    expect(costFact(0, 4)).toBe('$0.0000');
    // An amount under a cent that the digits would write as "<$0.01", round up to "$0.01" or cut short.
    expect(costFact(0.0034, 2)).toBe('$0.0034');
    expect(costFact(0.0074, 2)).toBe('$0.0074');
    expect(costFact(0.00002, 4)).toBe('$0.000020');
    expect(costFact(0.000059, 4)).toBe('$0.000059');
    // Without digits it is costText's, and the whole amount where that is cut.
    expect([0.0034, 0.03, 12, 0.00002].map((usd) => costFact(usd))).toEqual(['$0.0034', '$0.0300', '$12.00', '$0.000020']);
  });

  it('keeps the whole amount in the chip\'s tooltip when the digits cut it', () => {
    const cut = render(<CallCost usd={0.000059} status="ok" digits={4} />).container.querySelector('.chip')!;
    expect(cut.textContent).toBe('<$0.0001');
    // The kit's cost chip holds it: no wrapper stands between the chip and its cell.
    expect(cut.getAttribute('title')).toBe('$0.000059');
    expect(cut.parentElement!.tagName).toBe('DIV');
    expect(cut.parentElement!.querySelector('span:not(.chip)')).toBeNull();
    const whole = render(<CallCost usd={0.01} status="ok" digits={4} />).container.querySelector('.chip')!;
    expect(whole.textContent).toBe('$0.0100');
    expect(whole.closest('[title]')).toBeNull();
    // The dash of a call with no cost stays the dash.
    expect(render(<CallCost usd={0} status="error" digits={4} />).container.querySelector('.chip')!.textContent).toBe('–');
  });
});
