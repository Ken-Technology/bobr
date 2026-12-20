// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { createRef, useState } from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { NoteField } from './NoteField';

describe('NoteField', () => {
  it('is an optional note: labelled, one line, with its placeholder, never required and with no hint', async () => {
    const user = userEvent.setup();
    const seen: string[] = [];
    function Harness() {
      const [v, setV] = useState('');
      return <NoteField value={v} onChange={(x) => { seen.push(x); setV(x); }} />;
    }
    render(<Harness />);
    const note = screen.getByLabelText('Note (optional)') as HTMLInputElement;
    expect(note.tagName).toBe('INPUT');
    expect(note.placeholder).toBe('Why, for whoever reads the history');
    expect(note.required).toBe(false);
    expect(note.getAttribute('aria-required')).toBeNull();
    expect(note.getAttribute('aria-describedby')).toBeNull();
    await user.type(note, 'Cheaper');
    expect(note.value).toBe('Cheaper');
    expect(seen.at(-1)).toBe('Cheaper');
  });

  it('shows the problem it is given, marked on the input', () => {
    render(<NoteField value={'a\tb'} onChange={() => undefined} error="A request header cannot carry a tab." />);
    const note = screen.getByLabelText('Note (optional)');
    expect(note.getAttribute('aria-invalid')).toBe('true');
    expect(document.getElementById(note.getAttribute('aria-describedby')!)?.textContent).toBe('A request header cannot carry a tab.');
  });

  it('runs onEnter on Enter, and takes an id and a ref', async () => {
    const user = userEvent.setup();
    const onEnter = vi.fn();
    const ref = createRef<HTMLInputElement>();
    render(<NoteField id="change-note" value="" onChange={() => undefined} onEnter={onEnter} inputRef={ref} />);
    const note = screen.getByLabelText('Note (optional)');
    expect(note.id).toBe('change-note');
    expect(ref.current).toBe(note);
    await user.click(note);
    await user.keyboard('{Enter}');
    expect(onEnter).toHaveBeenCalledTimes(1);
  });

  it('does not check its text itself: a tab with no error given marks nothing', () => {
    render(<NoteField value={'a\tb'} onChange={() => undefined} />);
    const note = screen.getByLabelText('Note (optional)');
    expect(note.getAttribute('aria-invalid')).toBeNull();
    expect(note.getAttribute('aria-describedby')).toBeNull();
  });

  it('takes focus when it shows with autoFocus, and not without', () => {
    const { unmount } = render(<NoteField value="" onChange={() => undefined} autoFocus />);
    expect(document.activeElement).toBe(screen.getByLabelText('Note (optional)'));
    unmount();
    render(<NoteField value="" onChange={() => undefined} />);
    expect(document.activeElement).not.toBe(screen.getByLabelText('Note (optional)'));
  });

  it('types Enter as nothing without onEnter', async () => {
    const user = userEvent.setup();
    const seen: string[] = [];
    render(<NoteField value="" onChange={(x) => seen.push(x)} />);
    await user.type(screen.getByLabelText('Note (optional)'), '{Enter}');
    expect(seen).toEqual([]);
  });
});
