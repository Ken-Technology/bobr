// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { SEARCH_FIELDS, searchOf, TRACE_FIELDS, withSearch } from './filterKeys';

// The keys internal/core/traces.go reads, without type (a step's type is not on a trace's row).
const SERVER = ['name', 'user', 'session', 'tenant', 'environment', 'release', 'tag', 'status', 'operation', 'model', 'tool', 'agent', 'step', 'failed',
  'cost', 'duration', 'steps', 'calls', 'tokens', 'trace_id', 'sensitive'];

describe('trace filter keys', () => {
  it('offers the server\'s keys, each once, status first', () => {
    const keys = TRACE_FIELDS.map((f) => f.key);
    expect(keys[0]).toBe('status');
    expect([...keys].sort()).toEqual([...SERVER].sort());
  });

  it('gives status and sensitive their values and the number keys their comparisons', () => {
    const of = (key: string) => TRACE_FIELDS.find((f) => f.key === key)!;
    expect(of('status').values).toEqual(['ok', 'error']);
    expect(of('sensitive').values).toEqual(['true', 'false']);
    for (const key of ['cost', 'duration', 'steps', 'calls', 'tokens']) {
      expect(of(key).number, key).toBe(true);
      expect(of(key).ops, key).toEqual(['gt', 'gte', 'lt', 'lte', 'eq']);
    }
    expect(of('name').ops).toEqual(['eq', 'prefix']);
    // A second value of a text key joins the first; a number or a yes/no key holds one.
    expect(of('tag').many).toBe(true);
    expect(of('cost').many).toBeUndefined();
  });

  it('searches by name, or in the text when the project keeps it', () => {
    expect(SEARCH_FIELDS.map((f) => [f.value, f.label])).toEqual([['name', 'Name'], ['text', 'Text'], ['input', 'Input'], ['output', 'Output']]);
  });
});

describe('the search term', () => {
  it('writes typed text as one term of the filter', () => {
    expect(withSearch('', 'name', 'support')).toBe('name:support*');
    expect(withSearch('status:error', 'name', 'support bot')).toBe('status:error name:"support bot"*');
    expect(withSearch('', 'text', 'refund')).toBe('text:refund');
    expect(withSearch('', 'output', ' refund ')).toBe('output:refund');
  });

  it('replaces the term it wrote before, and removes it when the field is cleared', () => {
    expect(withSearch('name:old* status:error', 'name', 'new')).toBe('status:error name:new*');
    expect(withSearch('name:old* status:error', 'name', '')).toBe('status:error');
    expect(withSearch('status:error', 'name', '  ')).toBe('status:error');
  });

  it('adds typed terms as they are', () => {
    expect(withSearch('', 'name', 'status:error')).toBe('status:error');
    expect(withSearch('tag:beta', 'name', 'status:error -user:user-7 meta.plan:pro')).toBe('tag:beta status:error -user:user-7 meta.plan:pro');
    // One word that is not a term makes the whole text a search.
    expect(withSearch('', 'name', 'status:error refund')).toBe('name:"status:error refund"*');
  });

  it('writes text the grammar has signs for so that it reads back as typed', () => {
    for (const typed of ['a,b', 'ends*', '>5', 'say "hi"', 'back\\slash', 'half:', '"open']) {
      for (const field of ['name', 'text']) expect(searchOf(withSearch('status:error', field, typed), field), `${field} ${typed}`).toBe(typed);
    }
  });

  it('reads back the text it wrote, and only that', () => {
    expect(searchOf('status:error name:"support bot"*', 'name')).toBe('support bot');
    expect(searchOf('text:refund', 'text')).toBe('refund');
    expect(searchOf('name:exact', 'name')).toBe(''); // an exact name is a filter, not the search
    expect(searchOf('-name:skip*', 'name')).toBe('');
    expect(searchOf('name:a*,b*', 'name')).toBe(''); // two values are a filter typed by hand
    expect(searchOf('status:error', 'name')).toBe('');
    expect(searchOf('', 'name')).toBe('');
  });
});
