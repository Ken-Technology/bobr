// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { parseFilter } from '../../ui/filter';
import { importOf } from './evals';
import { runs } from './fixtures';
import { kindWords, orderOf, RUN_FACETS, RUN_RANGES, runText, sinceOf, sortOf } from './runs';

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
      '"weekly" is not a kind. Try: Eval or Pairwise, Calibration, Backfill, Online, Rescore, Imported, Trace backfill, Trace online.',
      '"late" is not a status. Try: running, paused, done, stopped, failed.',
      '"Support.Reply" is not an operation name.',
    ]);
  });

  it('takes a kind by the word its column shows: a pairwise run is kind run', () => {
    expect(parseFilter('kind:pairwise', RUN_FACETS).filters).toEqual({ kind: 'run' });
    expect(parseFilter('kind:Eval', RUN_FACETS).filters).toEqual({ kind: 'run' });
    expect(parseFilter('kind:"Trace backfill"', RUN_FACETS).filters).toEqual({ kind: 'trace_backfill' });
    expect(parseFilter('kind:imported', RUN_FACETS).filters).toEqual({ kind: 'import' });
  });
});

describe('the range of the runs list', () => {
  const now = new Date('2026-12-27T12:00:00Z');

  it('offers every run first, then the last day, week and month', () => {
    expect(RUN_RANGES.map((r) => r.label)).toEqual(['All time', 'Last 24 hours', 'Last 7 days', 'Last 30 days']);
  });

  it('starts a range that many hours before now, and nowhere for every run or a range it does not know', () => {
    expect(new Date(sinceOf('24h', now)!).toISOString()).toBe('2026-12-26T12:00:00.000Z');
    expect(new Date(sinceOf('7d', now)!).toISOString()).toBe('2026-12-20T12:00:00.000Z');
    expect(new Date(sinceOf('30d', now)!).toISOString()).toBe('2026-11-27T12:00:00.000Z');
    expect(sinceOf('all', now)).toBeUndefined();
    expect(sinceOf('90d', now)).toBeUndefined();
  });
});

describe('the order of the runs list', () => {
  it('reads the order the address asks for, and newest first for none or one it cannot read', () => {
    expect(sortOf('cost.desc')).toEqual({ key: 'cost', dir: 'desc' });
    expect(sortOf('started.asc')).toEqual({ key: 'started', dir: 'asc' });
    for (const none of [null, undefined, '', 'cost', 'cost.up', 'suite.asc']) expect(sortOf(none)).toEqual({ key: 'started', dir: 'desc' });
  });

  it('writes an order in the address, and leaves newest first out of it', () => {
    expect(orderOf({ key: 'cost', dir: 'asc' })).toBe('cost.asc');
    expect(orderOf({ key: 'started', dir: 'asc' })).toBe('started.asc');
    expect(orderOf({ key: 'started', dir: 'desc' })).toBeUndefined();
    expect(sortOf(orderOf({ key: 'cost', dir: 'desc' }))).toEqual({ key: 'cost', dir: 'desc' });
  });
});

describe('runText', () => {
  it('gives the search what the row says: the id, the suite, the operation, the kind, the status and why it stopped', () => {
    const text = runText({ ...runs['run-q2'], operation: 'support.reply', status: 'stopped', stop_reason: 'budget reached' });
    expect(text).toEqual(expect.arrayContaining(['run-q2', runs['run-q2'].suite, 'support.reply', 'Eval', 'Stopped', 'budget reached']));
    // An imported run is found by what it came from: the tool, and the file the import named.
    expect(runText(runs['run-imp-1'])).toEqual(expect.arrayContaining(['Imported from promptfoo', importOf(runs['run-imp-1'])!.source]));
    expect(importOf(runs['run-imp-1'])!.source).not.toBe('');
  });
});
