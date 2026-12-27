// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { evenShares, smallStart, TrafficShares } from './TrafficShares';

// Shares holds the shares the way a form does, and tells onChange each new value.
function Shares({ variants, control, initial, onChange }: {
  variants: string[]; control: string; initial: Record<string, number>; onChange?(v: Record<string, number>): void;
}) {
  const [value, setValue] = useState(initial);
  return (
    <TrafficShares variants={variants} control={control} value={value}
      onChange={(v) => {
        onChange?.(v);
        setValue(v);
      }} />
  );
}

const field = (name: string) => screen.getByRole('spinbutton', { name: `${name} share` }) as HTMLInputElement;
const slider = (name: string) => screen.getByRole('slider', { name: `${name} share` }) as HTMLInputElement;

describe('traffic shares', () => {
  it('evenShares gives 34/33/33 for three, the extra to the control', () => {
    expect(evenShares(['default', 'b', 'c'])).toEqual({ default: 34, b: 33, c: 33 });
    expect(evenShares(['b', 'default', 'c'], 'default')).toEqual({ b: 33, default: 34, c: 33 });
    expect(evenShares(['default', 'b'])).toEqual({ default: 50, b: 50 });
    expect(evenShares(['default'])).toEqual({ default: 100 });
  });

  it('reads a variant named constructor with no share as 0, not as what every object answers for that name', () => {
    const onChange = vi.fn();
    render(<Shares variants={['default', 'constructor']} control="default" initial={{ default: 100 }} onChange={onChange} />);
    expect(field('constructor').value).toBe('0');
    expect(slider('constructor').value).toBe('0');
    fireEvent.change(field('default'), { target: { value: '60' } });
    expect(onChange).toHaveBeenLastCalledWith({ default: 60, constructor: 0 });
  });

  it('smallStart gives 10% to each other variant', () => {
    expect(smallStart(['default', 'b'], 'default')).toEqual({ default: 90, b: 10 });
    expect(smallStart(['b', 'default', 'c'], 'default')).toEqual({ b: 10, default: 80, c: 10 });
    // With more than nine others, 10% each would leave the control nothing: each other gets what still leaves it as much.
    const many = ['default', ...Array.from({ length: 11 }, (_, i) => `v${i}`)];
    const s = smallStart(many, 'default');
    expect(Object.values(s).reduce((a, b) => a + b, 0)).toBe(100);
    expect(s.default).toBeGreaterThanOrEqual(s.v0);
  });

  it('lists the control first, marked, with a slider and a number in percent', () => {
    render(<Shares variants={['b', 'default', 'c']} control="default" initial={{ default: 90, b: 10, c: 0 }} />);
    const rows = [...document.querySelectorAll('.ts-row')];
    expect(rows.map((r) => r.querySelector('.ts-name')!.textContent)).toEqual(['default', 'b', 'c']);
    expect(rows[0].textContent).toContain('Control');
    // The mark is the kit's outlined chip: violet is for selection.
    expect(within(rows[0] as HTMLElement).getByText('Control').className).toBe('chip ol');
    expect(rows[1].textContent).not.toContain('Control');
    expect(slider('default').min).toBe('0');
    expect(slider('default').max).toBe('100');
    expect(slider('default').step).toBe('1');
    expect(slider('b').value).toBe('10');
    expect(field('b').value).toBe('10');
    // A share of 0 says so; the others do not.
    expect(rows[2].textContent).toContain('no traffic');
    expect(rows[1].textContent).not.toContain('no traffic');
    // The bar has one segment per variant, with its name where it fits.
    const segs = [...document.querySelectorAll('.ts-seg')];
    expect(segs.map((s) => (s as HTMLElement).style.width)).toEqual(['90%', '10%', '0%']);
    expect(segs[0].textContent).toBe('default');
  });

  it('typing a share keeps the others', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Shares variants={['default', 'b', 'c']} control="default" initial={{ default: 50, b: 50, c: 0 }} onChange={onChange} />);
    await user.clear(field('b'));
    // An empty field holds no share, and keeps the others where they were.
    expect(onChange).toHaveBeenLastCalledWith({ default: 50, b: 0, c: 0 });
    expect(field('b').value).toBe('');
    await user.type(field('b'), '30');
    expect(onChange).toHaveBeenLastCalledWith({ default: 50, b: 30, c: 0 });
    expect(field('b').value).toBe('30');
    expect(field('default').value).toBe('50');
    expect(field('c').value).toBe('0');
    fireEvent.change(slider('c'), { target: { value: '20' } });
    expect(onChange).toHaveBeenLastCalledWith({ default: 50, b: 30, c: 20 });
    expect(field('c').value).toBe('20');
    expect(slider('default').value).toBe('50');
  });

  it('a total other than 100 is shown in red', async () => {
    const user = userEvent.setup();
    render(<Shares variants={['default', 'b']} control="default" initial={{ default: 50, b: 50 }} />);
    const total = () => document.querySelector('.ts-total') as HTMLElement;
    expect(total().textContent).toBe('Total 100%');
    expect(total().classList.contains('bad')).toBe(false);
    await user.clear(field('b'));
    await user.type(field('b'), '40');
    expect(total().textContent).toBe('Total 90%. Make the shares add up to 100%.');
    expect(total().classList.contains('bad')).toBe(true);
  });

  it('Split evenly and Start small set every share', async () => {
    const user = userEvent.setup();
    render(<Shares variants={['default', 'b', 'c']} control="default" initial={{ default: 100, b: 0, c: 0 }} />);
    await user.click(screen.getByRole('button', { name: 'Split evenly' }));
    expect([field('default').value, field('b').value, field('c').value]).toEqual(['34', '33', '33']);
    const small = screen.getByRole('button', { name: 'Start small' });
    expect(small.getAttribute('aria-describedby')).toBeTruthy();
    expect(document.getElementById(small.getAttribute('aria-describedby')!)!.textContent)
      .toBe('10% to each new variant, so a mistake reaches few users');
    await user.click(small);
    expect([field('default').value, field('b').value, field('c').value]).toEqual(['80', '10', '10']);
  });

  it('disabled draws every control disabled', () => {
    render(<TrafficShares variants={['default', 'b']} control="default" value={{ default: 50, b: 50 }} onChange={() => undefined} disabled />);
    expect(slider('b').disabled).toBe(true);
    expect(field('b').disabled).toBe(true);
    expect((screen.getByRole('button', { name: 'Split evenly' }) as HTMLButtonElement).disabled).toBe(true);
  });
});
