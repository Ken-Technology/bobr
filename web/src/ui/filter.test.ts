// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import {
  type Facet, type Filter, filterHref, filtersFrom, formatFilter, isFilterNumber, parseFilter, parseTerm, splitTerms, termOf,
  withoutTerm, withTerm,
} from './filter';

const facets: Facet[] = [
  { key: 'model', label: 'model' },
  { key: 'status', label: 'status', values: ['ok', 'error'] },
  { key: 'tenant', label: 'tenant' },
];

describe('filter grammar', () => {
  it('reads filters and free text', () => {
    expect(parseFilter('model:small-1 status:error 14:03 3f2a', facets)).toEqual({
      filters: { model: 'small-1', status: 'error' }, free: '14:03 3f2a', errors: [],
    });
  });

  it('keeps a quoted value whole and lets the last repeat win', () => {
    expect(parseFilter('tenant:"north team" model:a model:b', facets).filters).toEqual({ tenant: 'north team', model: 'b' });
  });

  it('refuses an unknown key, a value outside the list and an empty value, and applies the rest', () => {
    const p = parseFilter('foo:1 status:nope model: tenant:t1', facets);
    expect(p.filters).toEqual({ tenant: 't1' });
    expect(p.errors).toEqual([
      'Unknown filter "foo". Filters: model, status, tenant.',
      '"nope" is not a status. Try: ok, error.',
      'model needs a value.',
    ]);
  });

  it('names the facet by its label in messages, and lists keys for an unknown one', () => {
    const grp: Facet[] = [{ key: 'grp', label: 'group', values: ['north'] }];
    expect(parseFilter('grp: x:1 grp:nope', grp).errors).toEqual([
      'group needs a value.',
      'Unknown filter "x". Filters: grp.',
      '"nope" is not a group. Try: north.',
    ]);
  });

  it('writes filters back as text and as a link, and reads the link', () => {
    expect(formatFilter({ model: 'small-1', tenant: 'north team' }, '3f2a')).toBe('model:small-1 tenant:"north team" 3f2a');
    expect(filterHref('calls', { model: 'small-1', status: '' })).toBe('#/calls?model=small-1');
    expect(filtersFrom(new URLSearchParams('model=small-1&other=x&status='), facets)).toEqual({ model: 'small-1' });
  });

  it('runs a facet check and reads free text that only looks like a filter', () => {
    const checked: Facet[] = [{ key: 'since', label: 'date', check: (v) => (/^\d{4}-\d{2}-\d{2}$/.test(v) ? undefined : `"${v}" is not a date.`) }];
    expect(parseFilter('since:yesterday', checked).errors).toEqual(['"yesterday" is not a date.']);
    expect(parseFilter('since:2026-11-20 1:2 3f2a', checked)).toEqual({
      filters: { since: '2026-11-20' }, free: '1:2 3f2a', errors: [],
    });
  });

  it('takes a value by its word, names the words when it refuses one', () => {
    const kinds: Facet[] = [{ key: 'kind', label: 'kind', values: ['run', 'trace_backfill'], words: { run: 'Eval or Pairwise', trace_backfill: 'Trace backfill' } }];
    expect(parseFilter('kind:Pairwise', kinds).filters).toEqual({ kind: 'run' });
    expect(parseFilter('kind:eval', kinds).filters).toEqual({ kind: 'run' });
    expect(parseFilter('kind:"trace backfill"', kinds).filters).toEqual({ kind: 'trace_backfill' });
    expect(parseFilter('kind:Trace_Backfill', kinds).filters).toEqual({ kind: 'trace_backfill' });
    expect(parseFilter('kind:trace_backfill', kinds).filters).toEqual({ kind: 'trace_backfill' });
    expect(parseFilter('kind:"Eval or Pairwise"', kinds).filters).toEqual({ kind: 'run' });
    expect(parseFilter('kind:weekly', kinds).errors).toEqual(['"weekly" is not a kind. Try: Eval or Pairwise, Trace backfill.']);
  });

  it('reads every token as free text when there is no facet, so a name with a colon is found', () => {
    expect(parseFilter('eu:north acme', [])).toEqual({ filters: {}, free: 'eu:north acme', errors: [] });
  });
});

describe('the server term form', () => {
  // Copied by hand from internal/analytics/testdata/where.json. The client knows no key list, so an alias
  // (error, cache) stays as typed where the server answers the key it stands for.
  const READ: [string, Filter[]][] = [
    ['operation:support.reply', [{ key: 'operation', op: 'eq', values: ['support.reply'] }]],
    ['vendor:fake-a,fake-b', [{ key: 'vendor', op: 'eq', values: ['fake-a', 'fake-b'] }]],
    ['-status:ok', [{ key: 'status', op: 'eq', values: ['ok'], negate: true }]],
    ['cost:>0.01', [{ key: 'cost', op: 'gt', values: ['0.01'] }]],
    ['latency:<=250', [{ key: 'latency', op: 'lte', values: ['250'] }]],
    ['operation:support.*', [{ key: 'operation', op: 'prefix', values: ['support.'] }]],
    ['error:rate_limit cache:hit', [{ key: 'error', op: 'eq', values: ['rate_limit'] }, { key: 'cache', op: 'eq', values: ['hit'] }]],
    ['operation:support.reply vendor:fake-a,fake-b -status:ok cost:>0.01 operation:support.*', [
      { key: 'operation', op: 'eq', values: ['support.reply'] },
      { key: 'vendor', op: 'eq', values: ['fake-a', 'fake-b'] },
      { key: 'status', op: 'eq', values: ['ok'], negate: true },
      { key: 'cost', op: 'gt', values: ['0.01'] },
      { key: 'operation', op: 'prefix', values: ['support.'] },
    ]],
    ['tenant:"acme corp"', [{ key: 'tenant', op: 'eq', values: ['acme corp'] }]],
    ['tier:0,1', [{ key: 'tier', op: 'eq', values: ['0', '1'] }]],
    ['tagged:false source:gateway', [{ key: 'tagged', op: 'eq', values: ['false'] }, { key: 'source', op: 'eq', values: ['gateway'] }]],
    ['prompt:support.reply@3', [{ key: 'prompt', op: 'eq', values: ['support.reply@3'] }]],
    ['trace_id:4bf92f3577b34da6a3ce929d0e0e4736', [{ key: 'trace_id', op: 'eq', values: ['4bf92f3577b34da6a3ce929d0e0e4736'] }]],
    ['', []],
    ['  operation:a   vendor:b  ', [{ key: 'operation', op: 'eq', values: ['a'] }, { key: 'vendor', op: 'eq', values: ['b'] }]],
  ];

  it.each(READ)('reads %j as the server does', (text, want) => {
    expect(splitTerms(text).map(parseTerm)).toEqual(want);
  });

  it('writes back what it read', () => {
    for (const t of [
      'vendor:fake-a,fake-b', '-status:ok', 'operation:support.*', 'cost:>0.01', 'latency:<=250', 'ttft:>=10', '-tokens:<5000',
      'tenant:"acme corp"', 'tenant:"a,b"', 'tenant:"say \\"hi\\""', 'tenant:"a b\\\\c"', 'tenant:a\\b', 'tenant:""', 'tenant:"big*"',
      'tenant:">1"', 'tenant:"acme co"*', 'operation:support.*,shop.*',
    ]) {
      const f = parseTerm(t);
      expect(f && termOf(f), t).toBe(t);
    }
  });

  it('keeps a backslash that escapes nothing, inside quotes and outside', () => {
    expect(parseTerm('tenant:"a\\nb"')?.values).toEqual(['a\\nb']);
    expect(parseTerm('tenant:a\\b')?.values).toEqual(['a\\b']);
    expect(parseTerm('tenant:"a\\\\b"')?.values).toEqual(['a\\b']);
  });

  it('answers undefined for text that is no term', () => {
    for (const t of [
      'refund', 'status', ':ok', 'status:', '-', '"a b":c', 'tenant:"open', 'vendor:fake-a,fake-*', 'vendor:a,,b', 'vendor:,a',
      'cost:>abc', 'cost:>', 'cost:>=1e3', 'cost:>' + '1'.repeat(41),
    ]) {
      expect(parseTerm(t), t).toBeUndefined();
    }
  });

  it('reads a term only the server can refuse: it knows no key and no key rule', () => {
    expect(parseTerm('nope:1')).toEqual({ key: 'nope', op: 'eq', values: ['1'] });
    expect(parseTerm('operation:>1')).toEqual({ key: 'operation', op: 'gt', values: ['1'] });
    expect(parseTerm('tagged:maybe')).toEqual({ key: 'tagged', op: 'eq', values: ['maybe'] });
  });

  it('splits at spaces and tabs outside quotes and keeps a text with an open quote', () => {
    expect(splitTerms('tenant:"acme corp" -status:ok')).toEqual(['tenant:"acme corp"', '-status:ok']);
    expect(splitTerms('a:1\tb:2')).toEqual(['a:1', 'b:2']);
    expect(splitTerms('tenant:"say \\"hi there\\"" x:1')).toEqual(['tenant:"say \\"hi there\\""', 'x:1']);
    expect(splitTerms('status:ok tenant:"open refund')).toEqual(['status:ok', 'tenant:"open refund']);
    expect(splitTerms('   ')).toEqual([]);
  });

  it('puts a term in, in place of another or at the end, and takes one out', () => {
    const f: Filter = { key: 'status', op: 'eq', values: ['error'] };
    expect(withTerm('', f)).toBe('status:error');
    expect(withTerm('refund  cost:>1', f)).toBe('refund cost:>1 status:error');
    expect(withTerm('status:ok cost:>1', f, 0)).toBe('status:error cost:>1');
    expect(withTerm('status:ok', f, 5)).toBe('status:ok status:error');
    expect(withoutTerm('status:ok cost:>1 refund', 1)).toBe('status:ok refund');
    expect(withoutTerm('status:ok', 0)).toBe('');
    expect(withoutTerm('status:ok', 3)).toBe('status:ok');
  });

  it('closes a quote left open before it adds a term after it', () => {
    const f: Filter = { key: 'model', op: 'eq', values: ['large-1'] };
    const text = withTerm('tenant:"open refund', f);
    expect(text).toBe('tenant:"open refund" model:large-1');
    expect(splitTerms(text).map(parseTerm)).toEqual([{ key: 'tenant', op: 'eq', values: ['open refund'] }, f]);
    // A backslash at the end would take the closing quote with it: it is written as the backslash it is.
    expect(withTerm('tenant:"open\\', f)).toBe('tenant:"open\\\\" model:large-1');
    expect(parseTerm(splitTerms(withTerm('tenant:"open\\', f))[0])).toEqual({ key: 'tenant', op: 'eq', values: ['open\\'] });
    // A term written in place of the open one needs no quote, and a closed text stays as typed.
    expect(withTerm('status:ok tenant:"open refund', f, 1)).toBe('status:ok model:large-1');
    expect(withTerm('tenant:"north team" x', f)).toBe('tenant:"north team" x model:large-1');
  });

  it('knows the numbers the server compares with', () => {
    for (const v of ['0.01', '+1', '-2.', '.5', '250']) expect(isFilterNumber(v), v).toBe(true);
    for (const v of ['', 'abc', '1e3', '1,5', '.', '1'.repeat(41)]) expect(isFilterNumber(v), v).toBe(false);
  });
});
