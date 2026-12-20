// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { type Facet, filterHref, filtersFrom, formatFilter, parseFilter } from './filter';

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
