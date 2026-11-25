// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { CallRow } from '../../api/types';
import { parseFilter } from '../../ui/filter';
import { CALL_FACETS, callQuery, errorWords, finishNote, groupCalls, outcomeOf, span } from './calls';

const A = '0193a1b2-0000-7000-8000-00000000000a';
const B = '0193a1b2-0000-7000-8000-00000000000b';

function row(over: Partial<CallRow>): CallRow {
  return { attempt: 1, operation: 'support.reply', model: 'large-1', vendor: 'fake-a', status: 'ok', tier: 0, cost_usd: 0.0123, latency_ms: 1530, ...over };
}

const A1 = row({ id: A, call_id: A, status: 'error', error_kind: 'empty_output', cost_usd: 0.004 });
const A2 = row({ id: '0193a1b2-0000-7000-8000-0000000000a2', call_id: A, attempt: 2, tier: 1, vendor: 'fake-b' });
const B1 = row({ id: B, call_id: B, operation: 'support.classify', model: 'small-1' });

describe('groupCalls', () => {
  it('is one group per call, in the order of its first row, with every attempt cost', () => {
    const groups = groupCalls([A2, A1, B1]);
    expect(groups).toHaveLength(2);
    expect(groups[0].latest).toBe(A2);
    expect(groups[0].first).toBe(A1);
    expect(groups[0].cost).toBeCloseTo(0.0163, 10);
    expect(groups[1].latest).toBe(B1);
    expect(groups[1].cost).toBeCloseTo(0.0123, 10);
  });

  it('is empty for no rows', () => {
    expect(groupCalls([])).toEqual([]);
  });
});

describe('span', () => {
  it('runs from the first attempt\'s start to the end of the last', () => {
    const first = row({ started_at: '2026-11-23T11:58:00Z', latency_ms: 180 });
    const last = row({ started_at: '2026-11-23T11:58:00.220Z', latency_ms: 574 });
    expect(span(first, last)).toBe(794);
    expect(span(last, last)).toBe(574);
  });

  it('is the last attempt\'s latency without start times', () => {
    expect(span(row({}), row({ latency_ms: 574 }))).toBe(574);
  });
});

describe('outcomeOf', () => {
  it('is how the call\'s last attempt ended', () => {
    expect(outcomeOf(row({ status: 'ok' }))).toBe('ok');
    expect(outcomeOf(row({ status: 'error' }))).toBe('failed');
    expect(outcomeOf(row({ status: 'refused' }))).toBe('refused');
  });
});

describe('callQuery', () => {
  it('counts tiers from 0 and sends a date as its UTC midnight', () => {
    expect(callQuery({ tier: '2', since: '2026-11-20', until: '2026-11-21T08:00:00Z', model: 'm' }))
      .toEqual({ tier: 1, since: '2026-11-20T00:00:00Z', until: '2026-11-21T08:00:00Z', model: 'm' });
  });

  it('leaves out outcome, which the list reads from the rows', () => {
    expect(callQuery({ outcome: 'failed', model: 'm' })).toEqual({ model: 'm' });
  });

  it('sends every facet and leaves out empty values', () => {
    expect(callQuery({ operation: 'support.reply', group: 'support', vendor: 'fake-a', status: 'error', tenant: 't1', model: '' }))
      .toEqual({ operation: 'support.reply', group: 'support', vendor: 'fake-a', status: 'error', tenant: 't1' });
  });

  it('job_id is a call filter', () => {
    expect(callQuery({ job_id: 'j1' })).toEqual({ job_id: 'j1' });
  });
});

describe('CALL_FACETS', () => {
  const errors = (text: string) => parseFilter(text, CALL_FACETS).errors;

  it('refuses a since that is neither a date nor a time', () => {
    expect(errors('since:yesterday')).toEqual(['since takes a date (2026-11-20) or a time.']);
    expect(errors('until:2026-13-40')).toEqual(['until takes a date (2026-11-20) or a time.']);
    expect(errors('since:')).toEqual(['since needs a value.']);
  });

  it('takes a date and an RFC 3339 time', () => {
    expect(errors('since:2026-11-20 until:2026-11-21T08:00:00Z')).toEqual([]);
    expect(errors('since:2026-11-20T08:00:00.5+02:00')).toEqual([]);
  });

  it('takes a tier from 1 and a known status', () => {
    expect(errors('tier:1 status:refused')).toEqual([]);
    expect(errors('tier:0')).toHaveLength(1);
    expect(errors('tier:1.5')).toHaveLength(1);
    expect(errors('status:lost')).toHaveLength(1);
  });
});

describe('errorWords', () => {
  it('says each error kind in words', () => {
    expect(errorWords('context_length')).toBe('Too long for this model');
    expect(errorWords('rate_limit')).toBe('Rate limit');
    expect(errorWords('limited')).toBe("Over bobr's limit");
  });

  it('keeps a kind it does not know', () => {
    expect(errorWords('new_kind')).toBe('new_kind');
    expect(errorWords('constructor')).toBe('constructor');
  });
});

describe('finishNote', () => {
  it('notes an answer cut short and none that ended on its own', () => {
    expect(finishNote('length')).toBe('Cut off at the token limit.');
    expect(finishNote('content_filter')).toBe("Stopped by the vendor's content filter.");
    expect(finishNote('stop')).toBeUndefined();
    expect(finishNote(undefined)).toBeUndefined();
  });
});
