// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ApiObject } from '../api/types';
import { INVALID_NAME, newName, renameRows } from './renameMany';

const obj = (name: string, more: Partial<ApiObject> = {}): ApiObject =>
  ({ project: 'demo', kind: 'alert', name, version: 1, spec: {}, updated_at: '2026-12-15T10:00:00Z', updated_by: 'ana@example.com', ...more }) as ApiObject;
const NONE = { find: '', replace: '', prefix: '', suffix: '' };

describe('newName', () => {
  it('replaces every occurrence of find, then adds the prefix and the suffix', () => {
    expect(newName('support-errors', { ...NONE, find: 'support', replace: 'help' })).toBe('help-errors');
    expect(newName('a-a', { ...NONE, find: 'a', replace: 'b' })).toBe('b-b');
    expect(newName('errors', { ...NONE, prefix: 'shop-', suffix: '-v2' })).toBe('shop-errors-v2');
    expect(newName('support.reply', { ...NONE, find: 'support.', replace: 'help.', suffix: '-v2' })).toBe('help.reply-v2');
    expect(newName('errors', NONE)).toBe('errors');
  });

  it('reads find as plain text, not a pattern', () => {
    expect(newName('a.b.c', { ...NONE, find: '.', replace: '-' })).toBe('a-b-c');
    expect(newName('abc', { ...NONE, find: '.*', replace: 'x' })).toBe('abc');
  });
});

describe('renameRows', () => {
  const live = [obj('support-errors'), obj('support-latency'), obj('help-latency'), obj('old-one', { former_names: ['help-old'] })];

  it('gives each row its new name, with nothing beside a valid one', () => {
    expect(renameRows('alert', ['support-errors'], { ...NONE, find: 'support', replace: 'help' }, live))
      .toEqual([{ from: 'support-errors', to: 'help-errors' }]);
  });

  it('marks a name in use, two rows given one name, and a name unchanged', () => {
    const rows = renameRows('alert', ['support-errors', 'support-latency'], { ...NONE, find: 'support', replace: 'help' }, live);
    expect(rows.map((r) => r.problem)).toEqual([undefined, 'Already in use']);
    expect(renameRows('alert', ['a-errors', 'b-errors'], { ...NONE, find: 'a-', replace: 'b-' }, []).map((r) => r.problem))
      .toEqual(['Two rows get this name', 'Name unchanged']);
  });

  it('marks a new name that another ticked row has now, and a former name of another object', () => {
    expect(renameRows('alert', ['x', 'x-2'], { ...NONE, suffix: '-2' }, []).map((r) => r.problem))
      .toEqual(['Another ticked row has this name now: rename in two steps', undefined]);
    expect(renameRows('alert', ['old'], { ...NONE, prefix: 'help-' }, live)[0].problem).toBe('A former name of `old-one`');
    // An object may take back a former name of its own.
    expect(renameRows('alert', ['old-one'], { ...NONE, find: 'old-one', replace: 'help-old' }, live)[0].problem).toBeUndefined();
  });

  it('holds names to the rule of their kind, a prompt only to the server', () => {
    expect(renameRows('alert', ['errors'], { ...NONE, prefix: 'Shop ' }, [])[0].problem).toBe(INVALID_NAME);
    expect(renameRows('alert', ['errors'], { ...NONE, find: 'errors', replace: '' }, [])[0].problem).toBe('Name is empty');
    expect(renameRows('prompt', ['support/tone'], { ...NONE, prefix: 'v2/' }, [])[0].problem).toBeUndefined();
    expect(renameRows('budget', ['month'], { ...NONE, prefix: 'quota.' }, [])[0].problem).toBe('Kept for quotas');
  });

  it('marks a name a deleted object had', () => {
    expect(renameRows('alert', ['errors'], { ...NONE, prefix: 'old-' }, [obj('old-errors', { deleted: true })])[0].problem)
      .toBe('A deleted alert had this name');
    expect(renameRows('rate_limit', ['rpm'], { ...NONE, prefix: 'old-' }, [obj('old-rpm', { deleted: true })])[0].problem)
      .toBe('A deleted rate limit had this name');
  });
});
