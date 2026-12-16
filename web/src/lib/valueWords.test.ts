// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { valueLine } from './valueWords';

describe('valueLine', () => {
  it('words values on one line', () => {
    expect(valueLine('as is')).toBe('as is');
    expect(valueLine(1200)).toBe('1,200');
    expect(valueLine(0.25)).toBe('0.25');
    expect(valueLine(true)).toBe('yes');
    expect(valueLine(false)).toBe('no');
    expect(valueLine(null)).toBe('none');
    expect(valueLine(undefined)).toBe('none');
    expect(valueLine(['a', 'b'])).toBe('a, b');
    expect(valueLine({ input_tokens: 12, cache: { read: 3 } })).toBe('input_tokens: 12; cache: (read: 3)');
    expect(valueLine({ rows: [{ lane: 'batch' }, 2], none: null })).toBe('rows: ((lane: batch), 2); none: none');
  });

  it('says none for an empty list or object', () => {
    expect(valueLine([])).toBe('none');
    expect(valueLine({})).toBe('none');
    expect(valueLine({ tags: [] })).toBe('tags: none');
  });

  it('cuts at max characters, the last three of them "..."', () => {
    expect(valueLine({ text: 'x'.repeat(300) }, 20)).toBe('text: xxxxxxxxxxx...');
    expect(valueLine('x'.repeat(300))).toHaveLength(200);
    expect(valueLine('x'.repeat(300), Infinity)).toHaveLength(300);
    expect(valueLine('short', 5)).toBe('short');
    // A cut never leaves half of an emoji.
    expect(valueLine(`${'a'.repeat(6)}\u{1F600}bbbb`, 10)).toBe('aaaaaa...');
  });

  it('never writes JSON', () => {
    const line = valueLine({ a: { b: ['c', { d: true }] }, e: 'f' });
    expect(line).toBe('a: (b: (c, (d: yes))); e: f');
    expect(line).not.toMatch(/[{}"[\]]/);
  });
});
