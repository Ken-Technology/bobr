// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { useState } from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { DateField } from './DateField';
import { Field } from './kit';

function Hold({ start = null, seen, min, max }: { start?: string | null; seen: (string | null)[]; min?: string; max?: string }) {
  const [v, setV] = useState<string | null>(start);
  return (
    <Field label="Counts from" hint="Calls before this day never count.">
      <DateField value={v} min={min} max={max} onChange={(x) => {
        seen.push(x);
        setV(x);
      }} />
    </Field>
  );
}

describe('DateField', () => {
  it('is a date input named by its Field, empty as null', () => {
    const seen: (string | null)[] = [];
    render(<Hold seen={seen} />);
    const input = screen.getByLabelText('Counts from') as HTMLInputElement;
    expect(input.type).toBe('date');
    expect(input.className).toBe('input');
    expect(input.value).toBe('');
    expect(input.getAttribute('aria-describedby')).toBeTruthy();
    expect(document.getElementById(input.getAttribute('aria-describedby')!)!.textContent).toBe('Calls before this day never count.');
  });

  it('reports a typed day as YYYY-MM-DD, and a cleared one as null', () => {
    const seen: (string | null)[] = [];
    render(<Hold seen={seen} start="2026-11-01" />);
    const input = screen.getByLabelText('Counts from') as HTMLInputElement;
    expect(input.value).toBe('2026-11-01');
    fireEvent.change(input, { target: { value: '2026-12-24' } });
    expect(input.value).toBe('2026-12-24');
    fireEvent.change(input, { target: { value: '' } });
    expect(seen).toEqual(['2026-12-24', null]);
    expect(input.value).toBe('');
  });

  it('passes min and max to the input', () => {
    render(<Hold seen={[]} min="2026-01-01" max="2026-12-31" />);
    const input = screen.getByLabelText('Counts from') as HTMLInputElement;
    expect(input.min).toBe('2026-01-01');
    expect(input.max).toBe('2026-12-31');
  });
});
