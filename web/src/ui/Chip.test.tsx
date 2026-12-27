// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { Chip, CostChip, DurationChip, TokensChip } from './Chip';

describe('Chip', () => {
  it('is a neutral box by default, with an icon before its text when one is named', () => {
    const { container } = render(<Chip icon="clock">820 ms</Chip>);
    const chip = container.firstElementChild!;
    expect([chip.tagName, chip.className, chip.textContent]).toEqual(['SPAN', 'chip', '820 ms']);
    expect(chip.firstElementChild!.getAttribute('class')).toBe('i s12');
  });

  it('takes a tone, the code font, and the caller\'s class and attributes', () => {
    render(<Chip tone="warn" mono className="mine" title="why">stale</Chip>);
    const chip = screen.getByText('stale');
    expect([chip.className, chip.title]).toEqual(['chip warn mono mine', 'why']);
    expect(chip.querySelector('svg')).toBeNull();
  });
});

describe('the measure chips', () => {
  it('writes a duration with the clock, red only from the slow mark up', () => {
    const { rerender } = render(<DurationChip ms={820} />);
    expect(screen.getByText('820 ms').className).toBe('chip');
    expect(screen.getByText('820 ms').querySelector('svg')).not.toBeNull();
    rerender(<DurationChip ms={820} slowMs={5000} />);
    expect(screen.getByText('820 ms').className).toBe('chip');
    rerender(<DurationChip ms={5500} slowMs={5000} />);
    expect(screen.getByText('5.5 s').className).toBe('chip fail');
  });

  it('writes tokens short, and says the whole count and the unit to a pointer and a screen reader', () => {
    render(<TokensChip n={1204} />);
    const chip = screen.getByText('1.2k');
    expect([chip.className, chip.title, chip.textContent]).toEqual(['chip', '1,204 tokens', '1.2k tokens']);
    expect(chip.querySelector('.chip-sr')!.textContent).toBe(' tokens');
    expect(chip.querySelector('svg')).not.toBeNull();
  });

  it('says one token, not one tokens', () => {
    render(<TokensChip n={1} />);
    const chip = screen.getByText('1');
    expect([chip.title, chip.textContent]).toEqual(['1 token', '1 token']);
  });

  it('writes a cost as money with no icon, red when it is the row\'s problem', () => {
    const { rerender } = render(<CostChip usd={0.0042} />);
    expect(screen.getByText('$0.0042').className).toBe('chip');
    expect(screen.getByText('$0.0042').querySelector('svg')).toBeNull();
    rerender(<CostChip usd={18.5} fail />);
    expect(screen.getByText('$18.50').className).toBe('chip fail');
  });
});
