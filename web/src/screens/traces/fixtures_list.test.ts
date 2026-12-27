// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { matcher, summary } from './fixtures_list';
import { TRACE_FIELDS } from './filterKeys';

describe('the demo trace filter', () => {
  const cheap = summary(1, { cost_usd: 0.002, duration_ms: 400, spans: 3, calls: 1, environment: 'staging', tools: ['lookup_order'], models: ['large-1'] });
  const dear = summary(2, { cost_usd: 0.5, duration_ms: 6400, spans: 9, calls: 4, environment: '', tools: [], models: ['small-1'] });
  const keep = (q: string) => {
    const m = matcher(q);
    if (typeof m === 'string') throw new Error(m);
    return [cheap, dear].filter(m).map((t) => t.trace_id);
  };

  it('reads every key the filter builder offers', () => {
    for (const f of TRACE_FIELDS.filter((x) => !x.typed)) expect(typeof matcher(`${f.key}:${f.number ? '>1' : 'x'}`), f.key).toBe('function');
    expect(matcher('nonsense:x')).toMatch(/^unknown key "nonsense"/);
    expect(matcher('constructor:x')).toMatch(/^unknown key "constructor"/);
  });

  it('answers a text search as a project with text search off', () => {
    for (const key of ['text', 'input', 'output']) expect(matcher(`status:error ${key}:refund`), key).toMatch(/^full-text search is off for project demo/);
  });

  it('compares the number keys', () => {
    expect(keep('cost:>0.01')).toEqual([dear.trace_id]);
    expect(keep('cost:<=0.002')).toEqual([cheap.trace_id]);
    expect(keep('duration:>=6400')).toEqual([dear.trace_id]);
    expect(keep('steps:<9 calls:1')).toEqual([cheap.trace_id]);
    expect(keep('-cost:>0.01')).toEqual([cheap.trace_id]);
  });

  it('reads environment as env, and the lists of a trace', () => {
    expect(keep('environment:staging')).toEqual([cheap.trace_id]);
    expect(keep('environment:default')).toEqual([dear.trace_id]);
    expect(keep('env:staging')).toEqual([cheap.trace_id]);
    expect(keep('tool:lookup_order')).toEqual([cheap.trace_id]);
    expect(keep('model:small*')).toEqual([dear.trace_id]);
    expect(keep('model:small-1,large-1')).toEqual([cheap.trace_id, dear.trace_id]);
  });
});
