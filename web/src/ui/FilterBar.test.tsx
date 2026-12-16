// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { FilterBar } from './FilterBar';
import type { Facet, Filters } from './filter';

const facets: Facet[] = [{ key: 'model', label: 'model' }, { key: 'status', label: 'status', values: ['ok', 'error'] }];

// Bound is a screen that keeps the filters and the free text, as a hash query would.
function Bound({ start, onChange }: { start: Filters; onChange?: (f: Filters, free: string) => void }) {
  const [state, setState] = useState({ value: start, free: '' });
  return (
    <>
      <FilterBar facets={facets} value={state.value} free={state.free}
        onChange={(value, free) => { setState({ value, free }); onChange?.(value, free); }} />
      <button type="button" onClick={() => setState({ value: { status: 'ok' }, free: '' })}>outside</button>
    </>
  );
}

describe('FilterBar', () => {
  it('applies the valid filters on Enter and shows the errors', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<FilterBar facets={[{ key: 'model', label: 'model' }, { key: 'status', label: 'status', values: ['ok', 'error'] }]}
      value={{}} onChange={onChange} />);
    await user.type(screen.getByLabelText('Filter'), 'model:small-1 status:nope{Enter}');
    expect(onChange).toHaveBeenCalledWith({ model: 'small-1' }, '');
    expect(screen.getByRole('alert').textContent).toContain('"nope" is not a status');
  });

  it('keeps what was typed when there are errors, even after the screen applies the rest', async () => {
    const user = userEvent.setup();
    render(<Bound start={{}} />);
    const field = screen.getByLabelText('Filter') as HTMLInputElement;
    await user.type(field, 'model:small-1 status:nope{Enter}');
    expect(field.value).toBe('model:small-1 status:nope');
    expect(screen.getByRole('alert')).toBeTruthy();
  });

  it('shows the applied filters as text and follows a change from outside', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Bound start={{ model: 'small-1' }} onChange={onChange} />);
    const field = screen.getByLabelText('Filter') as HTMLInputElement;
    expect(field.value).toBe('model:small-1');
    await user.clear(field);
    await user.type(field, '  status:error   3f2a {Enter}');
    expect(onChange).toHaveBeenLastCalledWith({ status: 'error' }, '3f2a');
    expect(field.value).toBe('status:error 3f2a');
    expect(screen.queryByRole('alert')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'outside' }));
    expect(field.value).toBe('status:ok');
  });

  it('offers the keys, then the values, and a click puts them in the field', async () => {
    const user = userEvent.setup();
    render(<FilterBar facets={facets} value={{}} onChange={() => undefined} />);
    const field = screen.getByLabelText('Filter') as HTMLInputElement;
    await user.click(field);
    expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['model:', 'status:']);
    await user.click(screen.getByRole('button', { name: 'status:' }));
    expect(field.value).toBe('status:');
    expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['ok', 'error']);
    await user.click(screen.getByRole('button', { name: 'error' }));
    expect(field.value).toBe('status:error ');
    expect(document.activeElement).toBe(field);
  });

  it('offers a value under its word, found by the word or the value, and writes the value', async () => {
    const user = userEvent.setup();
    const kinds: Facet[] = [{ key: 'kind', label: 'kind', values: ['run', 'trace_backfill'], words: { run: 'Eval or Pairwise', trace_backfill: 'Trace backfill' } }];
    render(<FilterBar facets={kinds} value={{}} onChange={() => undefined} />);
    const field = screen.getByLabelText('Filter') as HTMLInputElement;
    await user.click(field);
    await user.type(field, 'kind:');
    expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['Eval or Pairwise', 'Trace backfill']);
    await user.type(field, 'tr');
    expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['Trace backfill']);
    await user.clear(field);
    await user.type(field, 'kind:e');
    await user.click(screen.getByRole('button', { name: 'Eval or Pairwise' }));
    expect(field.value).toBe('kind:run ');
  });

  it('finds a word "A or B" by either part, as the filter accepts either', async () => {
    const user = userEvent.setup();
    const kinds: Facet[] = [{ key: 'kind', label: 'kind', values: ['run', 'trace_backfill'], words: { run: 'Eval or Pairwise', trace_backfill: 'Trace backfill' } }];
    render(<FilterBar facets={kinds} value={{}} onChange={() => undefined} />);
    const field = screen.getByLabelText('Filter') as HTMLInputElement;
    await user.click(field);
    await user.type(field, 'kind:Pair');
    expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['Eval or Pairwise']);
    await user.click(screen.getByRole('button', { name: 'Eval or Pairwise' }));
    expect(field.value).toBe('kind:run ');
  });
});
