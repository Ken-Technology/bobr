// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { parseFilter } from '../../ui/filter';
import { runs } from './fixtures';
import { kindWords, RUN_FACETS } from './runs';

describe('kindWords', () => {
  it('says each kind in words', () => {
    expect(kindWords(runs['run-q2'])).toBe('Eval');
    expect(kindWords(runs['run-q0'])).toBe('Rescore');
    expect(kindWords({ ...runs['run-q2'], kind: 'calibration' })).toBe('Calibration');
    expect(kindWords({ ...runs['run-q2'], kind: 'trace_online' })).toBe('Trace online');
  });

  it('calls a run of a suite that compares with a pairwise judge Pairwise', () => {
    expect(kindWords(runs['run-pair-1'])).toBe('Pairwise');
    expect(kindWords({ ...runs['run-pair-1'], kind: 'rescore' })).toBe('Rescore');
  });

  it('says where an imported run came from', () => {
    expect(kindWords(runs['run-imp-1'])).toBe('Imported from promptfoo');
    expect(kindWords({ ...runs['run-imp-1'], context: {} })).toBe('Imported');
  });
});

describe('RUN_FACETS', () => {
  it('takes a suite, an operation, a kind and a status', () => {
    expect(parseFilter('suite:support-smoke operation:support.reply kind:rescore status:done', RUN_FACETS)).toEqual({
      filters: { suite: 'support-smoke', operation: 'support.reply', kind: 'rescore', status: 'done' },
      free: '',
      errors: [],
    });
  });

  it('refuses a kind or a status it does not know, and a name that is not one', () => {
    const p = parseFilter('kind:weekly status:late operation:Support.Reply', RUN_FACETS);
    expect(p.filters).toEqual({});
    expect(p.errors).toEqual([
      '"weekly" is not a kind. Try: run, calibration, backfill, online, rescore, import, trace_backfill, trace_online.',
      '"late" is not a status. Try: running, paused, done, stopped, failed.',
      '"Support.Reply" is not an operation name.',
    ]);
  });
});
