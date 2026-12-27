// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { ChangeDiff, diffOf } from './ChangeDiff';

// said is each changed field as it reads: its place, then its lines with their marks.
const said = () => [...document.querySelectorAll<HTMLElement>('.cdiff > .cdiff-f')].map((f) => [
  f.querySelector(':scope > dt')!.textContent,
  ...[...f.querySelectorAll<HTMLElement>(':scope > dd > *')].map((l) => l.textContent),
]);

describe('diffOf', () => {
  it('finds the fields that differ, at their own place, and keeps the rest as what is unchanged', () => {
    const d = diffOf(
      { types: ['chat'], price: { input: 0.4, output: 1.6 }, limits: { rpm: 60 } },
      { types: ['chat'], price: { input: 0.5, output: 1.6 }, limits: { rpm: 60 } },
    );
    expect(d.fields).toEqual([{ path: ['price', 'input'], before: 0.4, after: 0.5 }]);
    expect(d.same).toEqual({ types: ['chat'], price: { output: 1.6 }, limits: { rpm: 60 } });
    expect(d.unchanged).toBe(3);
  });

  it('gives a field that was added or removed one side only', () => {
    expect(diffOf({ a: 1 }, { b: 2 }).fields).toEqual([{ path: ['a'], before: 1 }, { path: ['b'], after: 2 }]);
  });

  it('pairs the items of a list by what names them, so one that moved up is not a change of every item', () => {
    const v = (vendor: string, weight: number) => ({ vendor, weight });
    const d = diffOf({ vendors: [v('fake-a', 1), v('fake-b', 1), v('fake-c', 2)] }, { vendors: [v('fake-b', 3), v('fake-c', 2)] });
    expect(d.fields).toEqual([
      { path: ['vendors', 'fake-a'], before: v('fake-a', 1) },
      { path: ['vendors', 'fake-b', 'weight'], before: 1, after: 3 },
    ]);
    // What stayed of a named list is a list again: the part's name is a value in it, never a key in the code font.
    expect(d.same).toEqual({ vendors: [{ vendor: 'fake-b' }, v('fake-c', 2)] });
    expect(d.unchanged).toBe(3);
    const moved = diffOf({ vendors: [v('fake-a', 1), v('fake-b', 1)] }, { vendors: [v('fake-b', 1), v('fake-a', 1)] });
    expect(moved.fields).toEqual([{ path: ['vendors', 'order'], before: ['fake-a', 'fake-b'], after: ['fake-b', 'fake-a'] }]);
  });

  it('says only the words a plain list lost and gained, and both lists when their order changed', () => {
    expect(diffOf({ owners: ['ana', 'bo'] }, { owners: ['bo', 'cy'] }).fields).toEqual([{ path: ['owners'], before: ['ana'], after: ['cy'] }]);
    expect(diffOf({ owners: ['ana', 'bo'] }, { owners: ['bo', 'ana'] }).fields).toEqual([{ path: ['owners'], before: ['ana', 'bo'], after: ['bo', 'ana'] }]);
  });

  it('pairs items with no name by their place, past what both lists start and end with', () => {
    const d = diffOf({ route: [{ vendors: ['a'] }, { vendors: ['c'] }] }, { route: [{ vendors: ['a'] }, { vendors: ['b'] }, { vendors: ['c'] }] });
    expect(d.fields).toEqual([{ path: ['route', '2'], after: { vendors: ['b'] } }]);
  });

  it('cuts a text of several lines down to the lines that changed', () => {
    const d = diffOf({ text: 'Hello.\nBe short.\nThanks.' }, { text: 'Hello.\nBe kind.\nBe short and clear.\nThanks.' });
    expect(d.fields).toEqual([{ path: ['text'], before: 'Be short.', after: 'Be kind.\nBe short and clear.' }]);
    expect(d.same).toEqual({ text: 'Hello.\nThanks.' });
  });

  it('finds nothing in two equal objects, whatever the order of their keys', () => {
    expect(diffOf({ a: 1, b: [1] }, { b: [1], a: 1 })).toEqual({ fields: [], same: { a: 1, b: [1] }, unchanged: 2 });
  });
});

describe('ChangeDiff', () => {
  it('marks each changed line as before or after, and folds what did not change', async () => {
    const user = userEvent.setup();
    render(<ChangeDiff before={{ price: { input: 0.4, output: 1.6 }, enabled: true }} after={{ price: { input: 0.5, output: 1.6 }, enabled: true }} />);
    expect(said()).toEqual([['price › input', '−Before: 0.4', '+After: 0.5']]);
    expect(document.querySelector('.cdiff del')!.textContent).toBe('−Before: 0.4');
    expect(document.querySelector('.cdiff ins')!.textContent).toBe('+After: 0.5');
    const fold = screen.getByRole('button', { name: 'Unchanged' });
    expect(fold.getAttribute('aria-expanded')).toBe('false');
    expect(fold.closest('.fsec')!.querySelector('.fsec-h .chip')!.textContent).toBe('2 fields');
    expect(screen.queryByText('1.6')).not.toBeNull();
    expect(screen.getByText('1.6').closest('[hidden]')).toBeTruthy();
    await user.click(fold);
    expect(screen.getByText('1.6').closest('[hidden]')).toBeNull();
  });

  it('draws one line for a field that was added or removed, and an object as rows, never as JSON', () => {
    render(<ChangeDiff before={{ note: 'old' }} after={{ limits: { rpm: 60 } }} />);
    expect(said()).toEqual([['note', '−Before: old'], ['limits', '+After: rpm60']]);
    expect(document.querySelector('.cdiff ins .vrows')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Unchanged' })).toBeNull();
  });

  it('says so when no field changed', () => {
    render(<ChangeDiff before={{ a: 1 }} after={{ a: 1 }} />);
    expect(screen.getByText('No field changed.')).toBeTruthy();
    expect(document.querySelector('.cdiff')).toBeNull();
  });

  it('draws a changed line by its mark and a tint, and never as struck-out text', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/changediff.css`, 'utf8');
    expect(css).toMatch(/\.cdiff del,\.cdiff ins\{[^}]*text-decoration:none/);
    expect(css).toMatch(/\.cdiff del\{background:var\(--well\);color:var\(--muted\)\}/);
    // No red and no green: those say failing and passing, and a change is neither.
    expect(css.replace(/\/\*[\s\S]*?\*\//g, '')).not.toMatch(/red|green|violet/);
    expect([...new Set([...css.matchAll(/var\((--[a-z-]+)\)/g)].map((m) => m[1]))].sort()).toEqual(['--line', '--mono', '--muted', '--text', '--well']);
  });
});
