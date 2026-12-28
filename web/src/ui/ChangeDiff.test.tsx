// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { ChangeDiff, diffOf, fieldLines } from './ChangeDiff';

// said is each changed field as it reads: its place, then its lines with their marks, the words for a screen
// reader among them.
const said = () => [...document.querySelectorAll<HTMLElement>('.cdiff > .cdiff-f')].map((f) => [
  f.querySelector(':scope > dt')!.textContent,
  ...[...f.querySelectorAll<HTMLElement>(':scope > dd > .cdiff-l')].map((l) => l.textContent),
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

// lines are a field's lines as a person reads them: the mark, the key under the field's place, then the value, or
// the old value and the new one of a line that says both.
const lines = (before: unknown, after: unknown, path = ['f']) =>
  fieldLines({ path, ...(before === undefined ? {} : { before }), ...(after === undefined ? {} : { after }) })
    .map((l) => [l.mark, l.key.join(' › '), ...('before' in l ? [l.before] : []), ...('after' in l ? [l.after] : [])]);

describe('fieldLines', () => {
  it('says a value that changed as one line, old then new', () => {
    expect(lines(0.64, 0.8)).toEqual([['', '', 0.64, 0.8]]);
    expect(lines('low', 'medium')).toEqual([['', '', 'low', 'medium']]);
    expect(lines(true, false)).toEqual([['', '', true, false]]);
    // A list whose order changed is read whole, old then new.
    expect(lines(['ana', 'bo'], ['bo', 'ana'])).toEqual([['', '', ['ana', 'bo'], ['bo', 'ana']]]);
  });

  it('marks an added field + and a removed one −, each on a line of its own', () => {
    expect(lines(undefined, 60)).toEqual([['+', '', 60]]);
    expect(lines('old', undefined)).toEqual([['−', '', 'old']]);
    // A field that holds fields is a line for each of them, every one with its mark.
    expect(lines(undefined, { input: 0.4, output: 1.2, source: 'catalog' })).toEqual([['+', 'input', 0.4], ['+', 'output', 1.2], ['+', 'source', 'catalog']]);
    expect(lines({ rpm: 60, burst: { size: 5 } }, undefined)).toEqual([['−', 'rpm', 60], ['−', 'burst › size', 5]]);
    // A list of parts is a line for each field of each part, under the part's place in the list.
    expect(lines(undefined, [{ vendor: 'fake-a', weight: 1 }, { vendor: 'fake-b', weight: 3 }])).toEqual([
      ['+', '1 › vendor', 'fake-a'], ['+', '1 › weight', 1], ['+', '2 › vendor', 'fake-b'], ['+', '2 › weight', 3],
    ]);
    // A list of plain words, and a part that holds nothing, is one line.
    expect(lines(undefined, ['ana', 'bo'])).toEqual([['+', '', ['ana', 'bo']]]);
    expect(lines(undefined, {})).toEqual([['+', '', {}]]);
  });

  it('says the words a list lost and the ones it gained apart, and a text of several lines too', () => {
    expect(lines(['ana'], ['cy'])).toEqual([['−', '', ['ana']], ['+', '', ['cy']]]);
    expect(lines('Be short.', 'Be kind.\nBe short and clear.')).toEqual([['−', '', 'Be short.'], ['+', '', 'Be kind.\nBe short and clear.']]);
    // A field whose shape changed: what it held, then what it holds.
    expect(lines('auto', { mode: 'fixed', level: 2 })).toEqual([['−', '', 'auto'], ['+', 'mode', 'fixed'], ['+', 'level', 2]]);
  });
});

describe('ChangeDiff', () => {
  it('draws old then new on one line, the old value quiet, with the sides named for a screen reader, and folds what did not change', async () => {
    const user = userEvent.setup();
    render(<ChangeDiff before={{ price: { input: 0.4, output: 1.6 }, enabled: true }} after={{ price: { input: 0.5, output: 1.6 }, enabled: true }} />);
    expect(screen.getByRole('heading', { name: 'Changed fields' })).toBeTruthy();
    expect(said()).toEqual([['price › input', 'Before: 0.4 → After: 0.5']]);
    const line = document.querySelector('.cdiff-l') as HTMLElement;
    expect([...line.querySelectorAll('del,ins')].map((e) => [e.tagName, e.textContent])).toEqual([['DEL', 'Before: 0.4'], ['INS', 'After: 0.5']]);
    // The arrow is drawn for the eye: the two words say the sides to a screen reader.
    expect(line.querySelector('.cdiff-to')!.getAttribute('aria-hidden')).toBe('true');
    // What the change left alone is one closed fold.
    const fold = screen.getByRole('button', { name: 'Unchanged' });
    expect(fold.getAttribute('aria-expanded')).toBe('false');
    expect(fold.closest('.fsec')!.querySelector('.fsec-h .chip')!.textContent).toBe('2 fields');
    expect(screen.queryByText('1.6')).not.toBeNull();
    expect(screen.getByText('1.6').closest('[hidden]')).toBeTruthy();
    await user.click(fold);
    expect(screen.getByText('1.6').closest('[hidden]')).toBeNull();
  });

  it('marks every added line + and every removed line −, a field that holds fields a line for each, never one mark for a box of lines and never JSON', () => {
    render(<ChangeDiff before={{ note: 'old' }} after={{ price: { input: 0.4, output: 1.2, source: 'catalog' } }} />);
    expect(said()).toEqual([
      ['note', '−Removed: old'],
      ['price', '+Added: input0.4', '+Added: output1.2', '+Added: sourcecatalog'],
    ]);
    expect([...document.querySelectorAll('.cdiff-m')].map((m) => [m.textContent, m.getAttribute('aria-hidden')])).toEqual([
      ['−', 'true'], ['+', 'true'], ['+', 'true'], ['+', 'true'],
    ]);
    expect([...document.querySelectorAll('.cdiff-l')].map((l) => l.tagName)).toEqual(['DEL', 'INS', 'INS', 'INS']);
    expect(document.querySelector('.cdiff')!.textContent).not.toMatch(/[{}"]/);
    // Nothing stayed: no fold of unchanged fields.
    expect(screen.queryByRole('button', { name: 'Unchanged' })).toBeNull();
  });

  it('says so when no field changed', () => {
    render(<ChangeDiff before={{ a: 1 }} after={{ a: 1 }} />);
    expect(screen.getByText('No field changed.')).toBeTruthy();
    expect(document.querySelector('.cdiff')).toBeNull();
  });

  it('draws the old value quiet and the new one in the text color: never struck, never tinted, never red or green', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/changediff.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).toContain('.cdiff del{color:var(--muted);text-decoration:none}');
    expect(css).toContain('.cdiff ins{text-decoration:none}');
    // A field's box is one grid: the marks, the keys under the field, the values, so the values start at one x.
    expect(css).toContain('.cdiff-f > dd{display:grid;grid-template-columns:auto fit-content(55%) minmax(0,1fr);align-items:baseline;gap:4px 8px;margin:0;padding:7px 10px;border:1px solid var(--line);border-radius:6px;font-size:13px;line-height:1.5}');
    expect(css).toContain('.cdiff-l{display:contents}');
    expect(css).toContain('.cdiff-both{grid-column:1 / -1}');
    // No red and no green: those say failing and passing, and a change is neither. No tint behind a line either.
    expect(css).not.toMatch(/red|green|violet|background/);
    expect([...new Set([...css.matchAll(/var\((--[a-z-]+)\)/g)].map((m) => m[1]))].sort()).toEqual(['--line', '--mono', '--muted']);
  });
});
