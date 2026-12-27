// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { parseTerm } from '../../ui/filter';
import { CALL_FIELDS, isSearchTerm, isTerm, SEARCH_FIELDS, searchFieldOf, searchOf, searchPlace, withSearch } from './filterKeys';

describe('the call filter keys', () => {
  it('offers the common keys first, each once, named in sentence case', () => {
    const keys = CALL_FIELDS.map((f) => f.key);
    expect(keys.slice(0, 5)).toEqual(['status', 'operation', 'model', 'vendor', 'caller']);
    expect(new Set(keys).size).toBe(keys.length);
    for (const f of CALL_FIELDS) expect(f.label, f.key).toMatch(/^[A-Z]/);
    const status = CALL_FIELDS.find((f) => f.key === 'status')!;
    expect(status.values).toEqual(['ok', 'error', 'refused']);
    expect(status.first).toBe('error');   // the panel starts on the failed ones
    expect(status.values!.map((v) => status.format!(v))).toEqual(['Success', 'Error', 'Refused']);
    expect(CALL_FIELDS.find((f) => f.key === 'job_id')!.label).toBe('Batch job');
    expect(CALL_FIELDS.filter((f) => f.number).map((f) => f.key)).toEqual(['tier', 'attempt', 'cost', 'latency', 'ttft', 'tokens']);
    expect(SEARCH_FIELDS.map((f) => f.value)).toEqual(['operation', 'model', 'caller']);
  });

  it('writes a number as its column does, and leaves text that is no number as typed', () => {
    const by = (key: string) => CALL_FIELDS.find((f) => f.key === key)!.format!;
    expect(by('latency')('3000')).toBe('3.0 s');
    expect(by('cost')('0.01')).toMatch(/0\.01$/);
    expect(by('tokens')('1200')).toBe('1,200');
    expect(by('latency')('soon')).toBe('soon');
  });

  it('writes the search as one prefix term on its field', () => {
    expect(withSearch('', 'operation', 'supp')).toBe('operation:supp*');
    expect(withSearch('status:error', 'model', 'large')).toBe('status:error model:large*');
    expect(withSearch('status:error operation:supp*', 'operation', 'agents')).toBe('status:error operation:agents*');
    expect(withSearch('status:error operation:supp*', 'operation', '  ')).toBe('status:error');
  });

  it('reads the search back from the filter, and leaves other terms on the key alone', () => {
    expect(searchOf('status:error operation:supp*', 'operation')).toBe('supp');
    expect(searchOf('operation:support.reply', 'operation')).toBe(''); // an exact term is a filter, not the search
    expect(searchOf('-operation:supp*', 'operation')).toBe('');
    expect(searchOf('operation:supp*', 'model')).toBe('');
    expect(isSearchTerm(parseTerm('operation:supp*'), 'operation')).toBe(true);
    expect(isSearchTerm(parseTerm('operation:support.reply'), 'operation')).toBe(false);
  });

  it('knows the place of the one term the search field shows: the first of its shape', () => {
    expect(searchPlace('status:error operation:supp* operation:zzz*', 'operation')).toBe(1);
    expect(searchPlace('operation:support.reply operation:zzz*', 'operation')).toBe(1); // an exact term is a filter
    expect(searchPlace('operation:supp*', 'model')).toBe(-1);
    expect(searchPlace('', 'operation')).toBe(-1);
  });

  it('opens the field on the key the filter searches', () => {
    expect(searchFieldOf('model:lar*', 'operation')).toBe('model');
    expect(searchFieldOf('status:error', 'caller')).toBe('caller');                    // no search term: the pick stays
    expect(searchFieldOf('operation:supp* model:lar*', 'model')).toBe('model');        // the pick's own term wins
  });

  it('adds the words that are terms as the terms they are, and searches for the rest', () => {
    expect(withSearch('status:error', 'operation', 'vendor:fake-a -tier:0')).toBe('status:error vendor:fake-a -tier:0');
    expect(withSearch('', 'operation', 'since:2026-11-20 cost:>0.01')).toBe('since:2026-11-20 cost:>0.01');
    expect(withSearch('', 'operation', 'reply vendor:fake-a')).toBe('vendor:fake-a operation:reply*');
    expect(isTerm('vendor:fake-a')).toBe(true);
    expect(isTerm('job_id:j1')).toBe(true);
    expect(isTerm('reply')).toBe(false);
    expect(isTerm('http://shop.example')).toBe(false);   // an address is not a term
  });
});
