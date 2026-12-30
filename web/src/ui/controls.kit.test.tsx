// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { kit } from './controls.kit';

const entry = (start: string) => kit.find((e) => e.title.startsWith(start))!;

describe('the kit page\'s controls', () => {
  it('shows the button in each variant, the danger one beside the others', () => {
    render(<>{entry('Button: its variants').render()}</>);
    const classes = ['Send a call', 'New alert', 'See all', 'Revoke key'].map((name) => screen.getByRole('button', { name }).className);
    expect(classes).toEqual(['btn pri', 'btn out', 'btn gh', 'btn gh dng']);
    // All four stand in one row, so the red one is seen against the others.
    const row = screen.getByRole('button', { name: 'Revoke key' }).parentElement!;
    expect(row.querySelectorAll('button')).toHaveLength(4);
    // Off, it is faint like any button that is off and says why.
    const off = screen.getByRole('button', { name: 'Revoke' });
    expect(off.className).toBe('btn gh dng sm');
    expect((off as HTMLButtonElement).disabled).toBe(true);
    expect(off.title).toBe('This is the key you are signed in with.');
  });

  it('shows the note line in its three tones: plain, a warning and a failure', () => {
    render(<>{entry('Note line').render()}</>);
    // The failing note is an alert with the failing icon, and starts with its word.
    const failed = screen.getByRole('alert');
    expect(failed.className).toBe('note fail');
    expect(failed.querySelector('svg')).toBeTruthy();
    expect(failed.querySelector('b')!.textContent).toBe('Purge failed:');
    expect(failed.textContent).toBe('Purge failed: the store is down');
    expect([...document.querySelectorAll('.note')].map((n) => n.className)).toEqual(['note', 'note warn', 'note warn', 'note fail']);
  });

  it('shows a name in a sentence as one piece with its mark, a switch as a sheet holds it, and an add button beside a picker', () => {
    const names = render(<>{entry('A name in a sentence').render()}</>);
    expect([...names.container.querySelector('.note')!.querySelectorAll('.nm-whole')].map((w) => w.textContent)).toEqual(['large-1', 'fake-a/nimbus-2,', 'small-1.']);
    names.unmount();
    const switches = render(<>{entry('Segmented in a sheet').render()}</>);
    expect([...switches.container.querySelectorAll('.sht > .seg')].map((s) => s.querySelectorAll('button').length)).toEqual([6, 6]);
    switches.unmount();
    const add = render(<>{entry('An add button beside a picker').render()}</>);
    expect([...add.container.querySelectorAll('.secf > .secf-add')].map((b) => b.textContent)).toEqual(['Store a new one', 'Store a new one']);
  });

  it('shows the danger variant as a link too', () => {
    render(<>{entry('Button as a link').render()}</>);
    const link = screen.getByRole('link', { name: 'Revoke key' });
    expect(link.className).toBe('btn gh dng');
    expect(link.getAttribute('href')).toBe('#/kit/controls');
  });
});
