// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { SearchField } from './SearchField';

// jsdom lays nothing out, so the look is read from the sheet as text, without its comments.
async function look(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/toolbar.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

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
    expect(pick.parentElement?.className).toBe('srch-field pk-hide');
    await user.selectOptions(pick, 'name');
    expect(onField).toHaveBeenCalledWith('name');
    expect(screen.getByRole('textbox', { name: 'Search traces' })).toBeTruthy();
  });

  it('turns red and reads the error under it', () => {
    render(<Bound error="status takes ok, error or running." />);
    const input = screen.getByRole('textbox', { name: 'Search traces' });
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toBe('status takes ok, error or running.');
    expect(alert.className).toBe('field-err srch-err');
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(input.getAttribute('aria-describedby')).toBe(alert.id);
    expect(input.closest('label')?.className).toBe('srch err');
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

  it("keeps a caller's id, and reads the caller's description before the error", () => {
    const { rerender } = render(<><SearchField id="q" aria-describedby="hint" value="" onChange={() => {}} placeholder="Search calls" /><p id="hint">Hint</p></>);
    const input = screen.getByRole('textbox', { name: 'Search calls' });
    expect(input.id).toBe('q');
    expect(input.closest('label')?.htmlFor).toBe('q'); // a press on the magnifier still lands in the field
    expect(input.getAttribute('aria-describedby')).toBe('hint');
    rerender(<><SearchField id="q" aria-describedby="hint" value="" onChange={() => {}} placeholder="Search calls" error="No such key." /><p id="hint">Hint</p></>);
    const alert = screen.getByRole('alert');
    expect(alert.id).toBe('q-err');
    expect(input.getAttribute('aria-describedby')).toBe('hint q-err');
  });

  it('gives two fields on a page ids of their own', () => {
    render(<><SearchField value="" onChange={() => {}} placeholder="Search calls" error="a" /><SearchField value="" onChange={() => {}} placeholder="Search traces" error="b" /></>);
    const [a, b] = screen.getAllByRole('textbox');
    expect(a.id).not.toBe('');
    expect(a.id).not.toBe(b.id);
    expect(a.getAttribute('aria-describedby')).toBe(`${a.id}-err`);
  });

  it('draws the violet focus ring outside the red one while it has an error', async () => {
    const sheet = await look();
    expect(sheet).toContain('.srch:focus-within{box-shadow:inset 0 0 0 1px var(--violet),0 0 0 3px color-mix(in srgb,var(--violet) 22%,transparent)}');
    expect(sheet).toContain('.srch.err{box-shadow:inset 0 0 0 1.5px var(--red)}');
    const both = '.srch.err:focus-within{box-shadow:inset 0 0 0 1.5px var(--red),0 0 0 3px color-mix(in srgb,var(--violet) 22%,transparent)}';
    expect(sheet).toContain(both);
    // The rule for both comes last: the three have one weight, so the last one wins.
    expect(sheet.indexOf(both)).toBeGreaterThan(sheet.indexOf('.srch.err{'));
    expect(sheet.indexOf(both)).toBeGreaterThan(sheet.indexOf('.srch:focus-within{'));
  });

  it('has classes of its own: the settings form owns sf', async () => {
    const sheet = await look();
    expect(sheet).not.toMatch(/\.sf\b/);
    expect(sheet).not.toContain('.sf-');
  });
});
