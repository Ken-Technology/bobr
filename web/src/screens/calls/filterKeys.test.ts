// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { parseTerm } from '../../ui/filter';
import { CALL_FIELDS, CALL_KEY_MENU, isSearchTerm, isTerm, keyNeedsValue, refusedLine, SEARCH_FIELD, SEARCH_FIELDS, searchFieldOf, searchOf, searchPlace, startsTerm, withSearch } from './filterKeys';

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
    expect(CALL_FIELDS.filter((f) => f.number).map((f) => f.key)).toEqual(['tier', 'attempt', 'cost', 'latency', 'ttft', 'tokens', 'model_version']);
    expect(SEARCH_FIELDS.map((f) => f.value)).toEqual(['operation', 'model', 'caller']);
    // The plain words search the operation; the other two the old picker offered are keys of the key menu.
    expect(SEARCH_FIELD).toBe('operation');
    expect(SEARCH_FIELDS.every((f) => CALL_KEY_MENU.some((k) => k.key === f.value))).toBe(true);
  });

  it('writes a number as its column does, and leaves text that is no number as typed', () => {
    const by = (key: string) => CALL_FIELDS.find((f) => f.key === key)!.format!;
    expect(by('latency')('3000')).toBe('3.0\u00a0s');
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

  // Audit finding 1: a model named llama3:8b, an operation named chat:completion and an address are words to
  // search for. Only a key the call filter has makes a word a term.
  it('searches for a word with a colon whose key is no filter key, as the trace list does', () => {
    for (const word of ['llama3:8b', 'chat:completion', 'colour:red', 'env:prod', 'http://shop.example']) expect(isTerm(word), word).toBe(false);
    expect(withSearch('', 'model', 'llama3:8b')).toBe('model:llama3:8b*');
    expect(searchOf('model:llama3:8b*', 'model')).toBe('llama3:8b');
    expect(withSearch('status:error', 'operation', 'chat:completion vendor:fake-a')).toBe('status:error vendor:fake-a operation:chat:completion*');
    // Every key the server's grammar reads is a term, its short keys and the page's own too.
    for (const word of ['op:support.reply', 'error:timeout', 'cache:hit', 'variant:low-thinking', 'finish_reason:length', 'run:r1', 'outcome:failed',
      'since:2026-11-20', '-status:ok', 'cost:>0.01']) expect(isTerm(word), word).toBe(true);
  });

  it('waits on a word that is a term or the start of one, and on no other word with a colon', () => {
    expect(startsTerm('status:')).toBe(true);
    expect(startsTerm('-vendor:fake')).toBe(true);
    expect(startsTerm('since:')).toBe(true);
    expect(startsTerm('llama3:8b')).toBe(false);
    expect(startsTerm('reply')).toBe(false);
  });

  it('says which key of the filter was left with its colon and no value, and nothing of any other word', () => {
    expect(keyNeedsValue('status:')).toBe('Status needs a value.');
    expect(keyNeedsValue('reply -vendor:')).toBe('Vendor needs a value.');
    expect(keyNeedsValue('latency:')).toBe('Duration needs a value.'); // the key in the words its chip has
    expect(keyNeedsValue('op:')).toBe('Operation needs a value.'); // a key that is only typed
    for (const [key, name] of [['since', 'Since'], ['until', 'Until'], ['outcome', 'Outcome']]) expect(keyNeedsValue(`${key}:`)).toBe(`${name} needs a value.`);
    // Every word the search waits on with no value yet is one it then refuses: none is searched for.
    for (const f of CALL_FIELDS) expect(keyNeedsValue(`${f.key}:`), f.key).toBe(`${f.label} needs a value.`);
    for (const text of ['status:error', 'llama3:', 'http:', 'colour:', 'status:""', '"status:"', 'reply', '']) expect(keyNeedsValue(text), text).toBeUndefined();
  });

  it('names every key the grammar reads, so a term typed by hand is a chip in words', () => {
    const typed = CALL_FIELDS.filter((f) => f.typed).map((f) => f.key);
    expect(typed).toEqual(['op', 'error_kind', 'cache_status', 'variant', 'vendor_model', 'thinking_sent', 'prompt', 'finish_reason', 'stream', 'entity',
      'source', 'trusted', 'run', 'experiment', 'lane', 'family', 'call_id', 'model_version', 'tagged']);
    expect(CALL_FIELDS.find((f) => f.key === 'op')!.label).toBe('Operation');
    expect(CALL_FIELDS.find((f) => f.key === 'stream')!.words).toEqual({ true: 'Yes', false: 'No' });
    // One word for one measure: the column is Duration, so the latency key is too.
    expect(CALL_FIELDS.find((f) => f.key === 'latency')!.label).toBe('Duration');
  });

  it("says a refused filter in one line: the server's list of every key is left out", () => {
    expect(refusedLine('unknown key colour; the keys are attempt, cache, cache_status, call_id, caller, cost')).toBe('colour is not a filter key.');
    expect(refusedLine('tier takes a number')).toBe('tier takes a number');
    expect(refusedLine(undefined)).toBeUndefined();
  });
});
