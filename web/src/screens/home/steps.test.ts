// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { APIKey, ApiObject } from '../../api/types';
import { agentKeys, kindOf } from '../keys/spenders';
import { CONNECT, QUICKSTART } from './links';
import { type StartReads, stepsOf } from './steps';
import { agentRows } from './summary';

const NOW = new Date('2026-03-10T12:00:00Z');
const obj = (name: string, spec: unknown) => ({ kind: 'x', name, spec, version: 1 }) as unknown as ApiObject;
const key = (name: string, over: Partial<APIKey> = {}) =>
  ({ id: name, project: 'demo', name, role: 'call', prefix: 'bobr_x', created_at: '2026-03-01T00:00:00Z', ...over }) as APIKey;
const reads = (over: Partial<StartReads> = {}): StartReads => ({
  vendors: [], models: [], calls: { calls: [], next_cursor: '' } as unknown as StartReads['calls'], keys: [],
  budgets: { budgets: [] } as unknown as StartReads['budgets'], runs: { runs: [] } as unknown as StartReads['runs'], ...over,
});
const step = (r: StartReads, k: string) => stepsOf(r, NOW).find((s) => s.key === k)!;

describe('the addresses Home links to', () => {
  it("are the quickstart sheet's and the connect grid's", () => {
    expect([QUICKSTART, CONNECT]).toEqual(['#/quickstart', '#/agents?connect=']);
  });
});

describe('the get-started steps', () => {
  it('are six on a new project, none done, in order, each with where it leads and no third line', () => {
    const steps = stepsOf(reads(), NOW);
    expect(steps.map((s) => [s.title, s.done, s.href])).toEqual([
      ['Add a vendor key', false, '#/vendors'],
      ['Add a model', false, '#/models'],
      ['Send your first call', false, '#/quickstart'],
      ['Connect an agent', false, '#/agents?connect='],
      ['Set a budget', false, '#/budgets'],
      ['Run your first eval', false, '#/evals'],
    ]);
    expect(steps.map((s) => s.hint)).toEqual([
      'Paste a key from a model vendor.', 'Pick models and their vendors.', 'Copy a snippet, watch the call arrive.',
      'Give an agent its own key and quota.', 'Cap what an agent or operation spends.', 'Score answers before a model change.',
    ]);
    expect(steps.every((s) => s.action === undefined)).toBe(true);
  });

  it('count a vendor once it has a key, and say how many vendors there are', () => {
    expect(step(reads({ vendors: [obj('fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' })] }), 'vendor').done).toBe(false);
    const one = step(reads({ vendors: [obj('fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', key_ref: 'fake-a-key' })] }), 'vendor');
    expect([one.done, one.fact]).toEqual([true, '1 vendor']);
  });

  it('count a model once a tier of its route names a vendor', () => {
    expect(step(reads({ models: [obj('large-1', { route: [] })] }), 'model').done).toBe(false);
    const two = step(reads({ models: [obj('large-1', { route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'large-1' }] }] }), obj('small-1', { route: [] })] }), 'model');
    expect([two.done, two.fact]).toEqual([true, '2 models']);
  });

  it('say when the last call and the last eval run were, and lead to their lists', () => {
    const call = step(reads({ calls: { calls: [{ call_id: 'c1', started_at: '2026-03-10T11:57:00Z' }], next_cursor: '' } as unknown as StartReads['calls'] }), 'call');
    expect([call.done, call.fact, call.href]).toEqual([true, 'Last call 3\u00a0min\u00a0ago', '#/calls']);
    const run = step(reads({ runs: { runs: [{ id: 'r1', created_at: '2026-03-10T10:00:00Z' }] } as unknown as StartReads['runs'] }), 'eval');
    expect([run.done, run.fact]).toEqual([true, 'Last run 2\u00a0h\u00a0ago']);
  });

  it('count an agent once a live key made for a client has called, and say how many agents the Agents tab lists', () => {
    const quiet = [key('ci-deploy', { role: 'change', client: 'codex' }), key('checkout-web', { last_used_at: '2026-03-10T11:00:00Z' }),
      key('triage-agent', { client: 'cursor', last_used_at: '2026-03-01T00:00:00Z', revoked_at: '2026-03-02T00:00:00Z' })];
    expect(step(reads({ keys: quiet }), 'agent').done).toBe(false);
    const called = step(reads({ keys: [...quiet, key('support-bot', { client: 'claude-code', last_used_at: '2026-03-10T11:00:00Z' })] }), 'agent');
    expect([called.done, called.fact, called.href]).toEqual([true, '2 agents', '#/agents']);
  });

  it("do not take the project's own admin key, which signing in to the app uses, for a connected agent", () => {
    const own = key('admin', { role: 'admin', last_used_at: '2026-03-10T11:59:00Z' });
    const signedIn = step(reads({ keys: [own] }), 'agent');
    expect([signedIn.done, signedIn.href]).toEqual([false, '#/agents?connect=']);
    // Nor any other key with a role and no client: a person's or a script's key is not an agent someone connected.
    const more = step(reads({ keys: [own, key('ops-script', { role: 'change', last_used_at: '2026-03-10T11:00:00Z' }), key('support-bot', { client: 'claude-code' })] }), 'agent');
    expect(more.done).toBe(false);
  });

  it('say the number of agents the Agents tab counts, a key with a role and no client included', () => {
    // The tab lists every live key made for a client or with a role above call (keys/spenders kindOf): the admin
    // key and a script's key are rows of it. So the fact is 3 here, never "1 agent" over a tab that counts 3.
    const keys = [key('admin', { role: 'admin' }), key('ops-script', { role: 'change' }), key('checkout-web'),
      key('support-bot', { client: 'claude-code', last_used_at: '2026-03-10T11:00:00Z' }),
      key('triage-agent', { client: 'cursor', revoked_at: '2026-03-02T00:00:00Z' })];
    const tab = keys.filter((k) => !k.revoked_at && kindOf(k) === 'agent');
    expect(tab.map((k) => k.name)).toEqual(['admin', 'ops-script', 'support-bot']);
    expect(agentKeys(keys)).toEqual(tab);
    expect(agentRows(keys, undefined, undefined, NOW).map((a) => a.name).sort()).toEqual(tab.map((k) => k.name).sort());
    const s = step(reads({ keys }), 'agent');
    expect([s.done, s.fact]).toEqual([true, '3 agents']);
  });

  it("count any budget row, an agent's quota included", () => {
    const quota = step(reads({ budgets: { budgets: [{ name: 'quota.caller.support-bot' }] } as unknown as StartReads['budgets'] }), 'budget');
    expect([quota.done, quota.fact]).toEqual([true, '1 budget']);
    const both = step(reads({ budgets: { budgets: [{ name: 'ci-deploy' }, { name: 'quota.caller.support-bot' }] } as unknown as StartReads['budgets'] }), 'budget');
    expect(both.fact).toBe('2 budgets');
  });

  it('leave out a step whose list was not read', () => {
    expect(stepsOf(reads({ keys: undefined }), NOW).map((s) => s.key)).toEqual(['vendor', 'model', 'call', 'budget', 'eval']);
    expect(stepsOf({}, NOW)).toEqual([]);
  });
});
