// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { ChangedFields, fieldLines } from './ChangedFields';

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

describe('ChangedFields', () => {
  // text is each line of a field's box as the page writes it, the words for a screen reader among them.
  const boxes = () => [...document.querySelectorAll('.hs-diff-f')].map((f) => [
    f.querySelector('dt')!.textContent,
    ...[...f.querySelectorAll('.hs-diff-l')].map((l) => l.textContent),
  ]);

  it('draws old then new on one line, the old value quiet, with the sides named for a screen reader', () => {
    render(<ChangedFields before={{ price: { input: 0.4, output: 1.6 }, enabled: true }} after={{ price: { input: 0.5, output: 1.6 }, enabled: true }} />);
    expect(screen.getByRole('heading', { name: 'Changed fields' })).toBeTruthy();
    expect(boxes()).toEqual([['price › input', 'Before: 0.4 → After: 0.5']]);
    const line = document.querySelector('.hs-diff-l') as HTMLElement;
    expect([...line.querySelectorAll('del,ins')].map((e) => [e.tagName, e.textContent])).toEqual([['DEL', 'Before: 0.4'], ['INS', 'After: 0.5']]);
    // The arrow is drawn for the eye: the two words say the sides to a screen reader.
    expect(line.querySelector('.hs-diff-to')!.getAttribute('aria-hidden')).toBe('true');
    // What the change left alone is one closed fold.
    expect(screen.getByRole('button', { name: /Unchanged/ }).getAttribute('aria-expanded')).toBe('false');
    expect(screen.getByText('2 fields')).toBeTruthy();
  });

  it('marks every added line + and every removed line −, and never one mark for a box of lines', () => {
    render(<ChangedFields before={{ note: 'old' }} after={{ price: { input: 0.4, output: 1.2, source: 'catalog' } }} />);
    expect(boxes()).toEqual([
      ['note', '−Removed: old'],
      ['price', '+Added: input0.4', '+Added: output1.2', '+Added: sourcecatalog'],
    ]);
    expect([...document.querySelectorAll('.hs-diff-m')].map((m) => [m.textContent, m.getAttribute('aria-hidden')])).toEqual([
      ['−', 'true'], ['+', 'true'], ['+', 'true'], ['+', 'true'],
    ]);
    expect([...document.querySelectorAll('.hs-diff-l')].map((l) => l.tagName)).toEqual(['DEL', 'INS', 'INS', 'INS']);
    // Nothing stayed: no fold of unchanged fields.
    expect(screen.queryByRole('button', { name: /Unchanged/ })).toBeNull();
  });

  it('says so when a save changed no field', () => {
    render(<ChangedFields before={{ a: 1 }} after={{ a: 1 }} />);
    expect(screen.getByText('No field changed.')).toBeTruthy();
    expect(document.querySelector('.hs-diff')).toBeNull();
  });
});
