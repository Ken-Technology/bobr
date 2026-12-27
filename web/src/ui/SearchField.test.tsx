// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { SearchField } from './SearchField';

// Bound is a screen that keeps the text.
function Bound({ onChange, error }: { onChange?: (text: string) => void; error?: string }) {
  const [text, setText] = useState('');
  return <SearchField value={text} placeholder="Search traces" error={error} onChange={(t) => { setText(t); onChange?.(t); }} />;
}

describe('SearchField', () => {
  it('is named by its placeholder and sends each change', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Bound onChange={onChange} />);
    const input = screen.getByRole('textbox', { name: 'Search traces' }) as HTMLInputElement;
    expect(input.placeholder).toBe('Search traces');
    await user.type(input, 'refund');
    expect(onChange).toHaveBeenLastCalledWith('refund');
    expect(input.value).toBe('refund');
    expect(screen.queryByRole('combobox')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(input.getAttribute('aria-invalid')).toBeNull();
  });

  it('offers what the text searches, in a picker a peek hides, and sends the pick', async () => {
    const onField = vi.fn();
    const user = userEvent.setup();
    render(<SearchField value="" onChange={() => {}} placeholder="Search traces" field="input" onField={onField}
      fields={[{ value: 'name', label: 'Name' }, { value: 'input', label: 'Input' }]} />);
    const pick = screen.getByRole('combobox', { name: 'Search in' }) as HTMLSelectElement;
    expect(pick.value).toBe('input');
    expect(pick.parentElement?.className).toBe('sf-field pk-hide');
    await user.selectOptions(pick, 'name');
    expect(onField).toHaveBeenCalledWith('name');
    expect(screen.getByRole('textbox', { name: 'Search traces' })).toBeTruthy();
  });

  it('turns red and reads the error under it', () => {
    render(<Bound error="status takes ok, error or running." />);
    const input = screen.getByRole('textbox', { name: 'Search traces' });
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toBe('status takes ok, error or running.');
    expect(alert.className).toBe('field-err sf-err');
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(input.getAttribute('aria-describedby')).toBe(alert.id);
    expect(input.closest('.sf')?.className).toBe('sf err');
  });

  it('passes other props to the input', async () => {
    const onKeyDown = vi.fn();
    const user = userEvent.setup();
    render(<SearchField value="" onChange={() => {}} placeholder="Search calls" name="q" onKeyDown={onKeyDown} />);
    const input = screen.getByRole('textbox', { name: 'Search calls' }) as HTMLInputElement;
    expect(input.name).toBe('q');
    await user.type(input, '{Enter}');
    expect(onKeyDown).toHaveBeenCalledTimes(1);
  });
});
