// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { listFixtures, matcher, sessionMatcher, summary } from './fixtures_list';
import { SESSION_FIELDS, TRACE_FIELDS } from './filterKeys';
import type { SessionSummary } from './list';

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

describe('the demo trace list', () => {
  // The sessions and the users routes read the two times as the traces route does (internal/api/sessions.go).
  it.each(['traces', 'sessions', 'users'])('refuses a since or an until of %s that is no RFC 3339 time, in the server\'s sentence', async (list) => {
    const path = `/admin/v1/${list}`;
    const route = listFixtures.find((r) => r.path === path)!;
    const ask = async (query: Record<string, string>) => {
      const r = await route.reply({ method: 'GET', path, query: new URLSearchParams(query), headers: {} }, null);
      return [r.status ?? 200, (r.body as { error?: { message: string } }).error?.message];
    };
    expect(await ask({ since: '2026-11-20' })).toEqual([400, 'since must be an RFC 3339 time, like 2026-01-02T15:04:05Z']);
    expect(await ask({ until: 'soon' })).toEqual([400, 'until must be an RFC 3339 time, like 2026-01-02T15:04:05Z']);
    expect(await ask({ since: '2026-11-20T00:00:00Z', until: '2026-11-28T00:00:00Z' })).toEqual([200, undefined]);
  });
});

describe('the demo session filter', () => {
  const s = (id: string, over: Partial<SessionSummary> = {}): SessionSummary => ({
    session_id: id, first_at: '2026-11-24T08:00:00Z', last_at: '2026-11-24T10:00:00Z', traces: 1, calls: 1, cost_usd: 0.01, errors: 0,
    user_id: 'user-7', ...over,
  });
  // sess-42 and sess-50 have traces in the demo (TRACES); sess-99 has none.
  const rows = [s('sess-42'), s('sess-50', { user_id: 'user-8', cost_usd: 0.5 }), s('sess-99')];
  const keep = (q: string) => {
    const m = sessionMatcher(q);
    if (typeof m === 'string') throw new Error(m);
    return rows.filter(m).map((x) => x.session_id);
  };

  it('names its keys in sentence case and writes a cost as the Cost column does', () => {
    expect(SESSION_FIELDS.map((f) => [f.key, f.label])).toEqual([['user', 'User'], ['environment', 'Environment'], ['tag', 'Tag'], ['cost', 'Cost']]);
    expect(SESSION_FIELDS[3].format!('0.1')).toBe('$0.10');
  });

  it('reads every key the filter builder offers, and refuses another', () => {
    for (const f of SESSION_FIELDS) expect(typeof sessionMatcher(`${f.key}:${f.number ? '>1' : 'x'}`), f.key).toBe('function');
    expect(typeof sessionMatcher('env:staging')).toBe('function');
    expect(sessionMatcher('status:error')).toBe('unknown key status');
    expect(sessionMatcher('constructor:x')).toBe('unknown key constructor');
  });

  it('reads user and cost from the session, tag and environment from its traces', () => {
    expect(keep('')).toEqual(['sess-42', 'sess-50', 'sess-99']);
    expect(keep('user:user-8')).toEqual(['sess-50']);
    expect(keep('-user:user-8')).toEqual(['sess-42', 'sess-99']);
    expect(keep('user:user-*')).toEqual(['sess-42', 'sess-50', 'sess-99']);
    expect(keep('cost:>0.1')).toEqual(['sess-50']);
    expect(keep('cost:<=0.01 user:user-7')).toEqual(['sess-42', 'sess-99']);
    expect(keep('tag:beta')).toEqual(['sess-42']);
    expect(keep('environment:staging')).toEqual(['sess-50']);
    expect(keep('-tag:beta')).toEqual(['sess-50', 'sess-99']);
  });
});
