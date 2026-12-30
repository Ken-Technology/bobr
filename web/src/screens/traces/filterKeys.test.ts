// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { parseTerm } from '../../ui/filter';
import { hasTextSearch, isSearchTerm, isTerm, keyNeedsValue, SEARCH_FIELD, SEARCH_FIELDS, searchFieldOf, searchOf, searchPlace, startsTerm, TEXT_KEY_MENU, TEXT_SEARCH, TRACE_FIELDS, TRACE_KEY_MENU, withSearch } from './filterKeys';

// The keys internal/core/traces.go reads, without type (a step's type is not on a trace's row).
const SERVER = ['name', 'user', 'session', 'tenant', 'environment', 'release', 'tag', 'status', 'operation', 'model', 'tool', 'agent', 'step', 'failed',
  'cost', 'duration', 'steps', 'calls', 'tokens', 'trace_id', 'sensitive'];

describe('trace filter keys', () => {
  it('offers the server\'s keys, each once, status first', () => {
    const keys = TRACE_FIELDS.filter((f) => !f.typed).map((f) => f.key);
    expect(keys[0]).toBe('status');
    expect([...keys].sort()).toEqual([...SERVER].sort());
  });

  it('names every key in sentence case', () => {
    const label = (key: string) => TRACE_FIELDS.find((f) => f.key === key)!.label;
    expect([label('status'), label('duration'), label('cost'), label('failed'), label('trace_id')]).toEqual(['Status', 'Duration', 'Cost', 'Failed step', 'Trace id']);
    for (const f of TRACE_FIELDS) expect(f.label, f.key).toMatch(/^[A-Z][a-z]+( [a-z]+)*$/);
  });

  it('writes a duration, a cost and a count as the list\'s columns do, and leaves what is no number as typed', () => {
    const shown = (key: string, value: string) => TRACE_FIELDS.find((f) => f.key === key)!.format!(value);
    expect(shown('duration', '3000')).toBe('3.0\u00a0s');
    expect(shown('duration', '640')).toBe('640\u00a0ms');
    expect(shown('cost', '0.01')).toBe('$0.01');
    expect(shown('cost', '0.0042')).toBe('$0.0042');
    expect(shown('tokens', '12000')).toBe('12,000');
    for (const key of ['duration', 'cost', 'tokens', 'steps', 'calls']) {
      for (const typed of ['abc', '', ' ', '1e', '0x10']) expect(shown(key, typed), `${key} ${typed}`).toBe(typed);
    }
  });

  it('reads a status as the word the status icon has, and starts the builder on the failed ones', () => {
    const status = TRACE_FIELDS.find((f) => f.key === 'status')!;
    expect(status.first).toBe('error');
    expect(status.values!.map((v) => status.format!(v))).toEqual(['Success', 'Error']);
  });

  it('names the keys that are only typed, and does not offer them in the builder', () => {
    const typed = TRACE_FIELDS.filter((f) => f.typed).map((f) => [f.key, f.label]);
    expect(typed).toEqual([['text', 'Text'], ['input', 'Input'], ['output', 'Output'], ['type', 'Step type']]);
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
    // The plain words search the name; the three text keys are the key menu's, in words, and no key is there twice.
    expect(SEARCH_FIELD).toBe('name');
    expect(TEXT_KEY_MENU).toEqual([{ key: 'text', label: 'Text' }, { key: 'input', label: 'Input' }, { key: 'output', label: 'Output' }]);
    expect(TRACE_KEY_MENU.filter((k) => TEXT_SEARCH.includes(k.key))).toEqual([]);
    expect(TEXT_SEARCH).toEqual(['text', 'input', 'output']);
  });

  it('knows a filter that needs full-text search', () => {
    expect(hasTextSearch('status:error text:refund')).toBe(true);
    expect(hasTextSearch('-output:shipped')).toBe(true);
    expect(hasTextSearch('input:"order 1042"')).toBe(true);
    expect(hasTextSearch('status:error name:text*')).toBe(false);
    expect(hasTextSearch('')).toBe(false);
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
  });

  it('takes the terms out of text that mixes them with words: the words are the search', () => {
    expect(withSearch('', 'name', 'refund status:ok')).toBe('status:ok name:refund*');
    expect(withSearch('tag:beta name:old*', 'name', 'status:error support bot -user:user-7')).toBe('tag:beta status:error -user:user-7 name:"support bot"*');
    expect(searchOf(withSearch('', 'text', 'order 1042 status:error'), 'text')).toBe('order 1042');
  });

  it('takes a word for a term only when its key is one the trace filter has', () => {
    // Every key the server reads, the short one for the environment, a metadata key and the keys that are only typed.
    for (const key of [...SERVER, 'env', 'type', 'text', 'input', 'output', 'meta.plan', 'meta.plan-name']) expect(isTerm(`${key}:x`), key).toBe(true);
    expect(isTerm('-status:ok')).toBe(true);
    expect(isTerm('cost:>0.01')).toBe(true);
    // A name with a colon in it is a name: its first word is no key.
    for (const word of ['chat:completion', '-chat:completion', 'colour:red', 'meta.:x', 'meta:x', 'status:', 'status', 'http://shop.example']) {
      expect(isTerm(word), word).toBe(false);
    }
  });

  it('knows a word that starts a term: a key of the filter and its colon, with a value or none yet', () => {
    for (const word of ['status:', 'status:e', '-status:', 'meta.plan:', 'env:', 'cost:>', 'name:"sup']) expect(startsTerm(word), word).toBe(true);
    for (const word of ['status', 'chat:', 'chat:completion', ':x', '-', 'meta.:', 'http://shop.example']) expect(startsTerm(word), word).toBe(false);
  });

  it('says which key of the filter was left with its colon and no value, and nothing of any other word', () => {
    expect(keyNeedsValue('status:')).toBe('Status needs a value.');
    expect(keyNeedsValue('refund -user:')).toBe('User needs a value.');
    expect(keyNeedsValue('failed:')).toBe('Failed step needs a value.'); // the key in the words its chip has
    expect(keyNeedsValue('type:')).toBe('Step type needs a value.'); // a key that is only typed
    expect(keyNeedsValue('env:')).toBe('Environment needs a value.'); // the server's short key
    expect(keyNeedsValue('meta.plan:')).toBe('meta.plan needs a value.'); // a metadata key is the person's own name
    // Every word the search waits on with no value yet is one it then refuses: none is searched for.
    for (const f of TRACE_FIELDS) expect(keyNeedsValue(`${f.key}:`), f.key).toBe(`${f.label} needs a value.`);
    for (const text of ['status:error', 'chat:', 'meta.:', 'http:', 'status:""', '"status:"', 'refund', '']) expect(keyNeedsValue(text), text).toBeUndefined();
  });

  it('searches a name that holds a colon as the name it is', () => {
    expect(withSearch('', 'name', 'chat:completion')).toBe('name:chat:completion*');
    expect(searchOf('name:chat:completion*', 'name')).toBe('chat:completion');
    expect(withSearch('status:error', 'name', 'chat:completion v2')).toBe('status:error name:"chat:completion v2"*');
    expect(withSearch('', 'text', 'order:1042')).toBe('text:order:1042');
    // Beside a real term the name is still the search.
    expect(withSearch('', 'name', 'chat:completion status:error')).toBe('status:error name:chat:completion*');
  });

  it('knows the place of the one term the search field shows: the first of its shape', () => {
    expect(searchPlace('status:error name:invoke* name:zzz*', 'name')).toBe(1);
    expect(searchPlace('name:exact name:zzz*', 'name')).toBe(1);
    expect(searchPlace('status:error', 'name')).toBe(-1);
    expect(searchPlace('text:a text:b', 'text')).toBe(0);
  });

  it('searches an address as text: a word with :// is no term', () => {
    const q = withSearch('status:error', 'name', 'http://x.y/z');
    expect(searchOf(q, 'name')).toBe('http://x.y/z');
    expect(q.startsWith('status:error name:')).toBe(true);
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

  it('says which term of the filter the search field shows', () => {
    expect(isSearchTerm(parseTerm('name:support*')!, 'name')).toBe(true);
    expect(isSearchTerm(parseTerm('name:support')!, 'name')).toBe(false); // an exact name is a filter
    expect(isSearchTerm(parseTerm('text:refund')!, 'text')).toBe(true);
    expect(isSearchTerm(parseTerm('text:refund')!, 'name')).toBe(false);
    expect(isSearchTerm(parseTerm('-text:refund')!, 'text')).toBe(false);
  });

  it('picks the field the filter\'s search term names, else the one the person picked', () => {
    expect(searchFieldOf('status:error text:refund', 'name')).toBe('text');
    expect(searchFieldOf('output:shipped', 'name')).toBe('output');
    expect(searchFieldOf('status:error', 'input')).toBe('input'); // no search term: the pick stays
    expect(searchFieldOf('', 'name')).toBe('name');
    // Two search terms: the picked one is shown, the other is a chip.
    expect(searchFieldOf('name:a* text:b', 'text')).toBe('text');
    expect(searchFieldOf('name:a* text:b', 'input')).toBe('name');
  });
});
