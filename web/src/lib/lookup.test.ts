// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { lookup } from './lookup';

describe('lookup', () => {
  const WORDS: Record<string, string> = { codex: 'Codex', '': 'None' };

  it('reads what the table holds, an empty key too', () => {
    expect(lookup(WORDS, 'codex')).toBe('Codex');
    expect(lookup(WORDS, '')).toBe('None');
  });

  it('reads nothing for a name every object answers, where a plain lookup reads a function', () => {
    for (const name of ['constructor', 'toString', 'valueOf', 'hasOwnProperty', '__proto__']) {
      expect(WORDS[name]).not.toBeUndefined();
      expect(lookup(WORDS, name)).toBeUndefined();
    }
  });

  it("reads the table's own entry of such a name", () => {
    const shares: Record<string, number> = { constructor: 40 };
    expect(lookup(shares, 'constructor')).toBe(40);
    expect(lookup(JSON.parse('{"__proto__": 7}') as Record<string, number>, '__proto__')).toBe(7);
  });

  it('reads nothing with no table or no key', () => {
    expect(lookup(undefined, 'codex')).toBeUndefined();
    expect(lookup(null, 'codex')).toBeUndefined();
    expect(lookup(WORDS, undefined)).toBeUndefined();
    expect(lookup(WORDS, null)).toBeUndefined();
  });
});
