// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's first call (src/screens/calls/fixtures.ts): nobody runs a snippet in the demo, so the calls fixture
// answers the quickstart's third read for a new caller with a call by that caller. The fixture's rows are module
// state, so each test here uses caller names of its own.
import { beforeEach, describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { CallList, CallRow } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures } from '../calls/fixtures';

const CALLS = '/admin/v1/calls';
const poll = async (caller: string, limit = 1) => (await api.get<CallList>(CALLS, { q: `caller:${caller}`, limit })).calls;
// The newest two hours: the project's history goes on past the 500 rows a page holds.
const all = async () => (await api.get<CallList>(CALLS, { limit: 500, since: new Date(Date.now() - 2 * 3_600_000).toISOString() })).calls;

describe("the demo's first call", () => {
  beforeEach(() => setTransport(fixtureTransport(fixtures)));

  it('arrives on the third read the quickstart makes for a new caller, and is a call like any other after', async () => {
    const before = (await all()).length;
    expect(await poll('quickstart')).toEqual([]);
    expect(await poll('quickstart')).toEqual([]);
    const [call] = await poll('quickstart');
    expect(call).toMatchObject({ caller: 'quickstart', status: 'ok', operation: 'agents.plan', model: 'large-1', vendor: 'fake-c', attempt: 1 });
    expect(call.latency_ms).toBeGreaterThan(0);
    expect(call.cost_usd).toBeGreaterThan(0);
    // The next read finds the same call and makes no second one.
    expect((await poll('quickstart')).map((c) => c.id)).toEqual([call.id]);
    const rows = await all();
    expect(rows).toHaveLength(before + 1);
    expect(rows[0].id).toBe(call.id);
    const one = await api.get<{ call_id: string; attempts: CallRow[] }>(`${CALLS}/${call.call_id}`);
    expect(one.attempts.map((a) => a.id)).toEqual([call.id]);
  });

  it('gives each new caller a call of its own', async () => {
    for (const caller of ['docs-bot-key', 'ci-key']) {
      await poll(caller);
      await poll(caller);
    }
    const [a] = await poll('docs-bot-key');
    const [b] = await poll('ci-key');
    expect([a.caller, b.caller]).toEqual(['docs-bot-key', 'ci-key']);
    expect(a.id).not.toBe(b.id);
  });

  it('counts only a read for one row of one caller: a list filtered by caller makes no call', async () => {
    const before = (await all()).length;
    for (let i = 0; i < 4; i++) expect(await poll('someone-filtering', 100)).toEqual([]);
    for (let i = 0; i < 4; i++) expect((await api.get<CallList>(CALLS, { q: '-caller:nobody-at-all', limit: 1 })).calls).toHaveLength(1);
    for (let i = 0; i < 4; i++) expect((await api.get<CallList>(CALLS, { limit: 1 })).calls).toHaveLength(1);
    expect(await all()).toHaveLength(before);
  });

  it("makes no call for a read of a caller's newest failed call: an agent's card asks that each time it opens", async () => {
    const before = (await all()).length;
    for (let i = 0; i < 4; i++) expect((await api.get<CallList>(CALLS, { q: 'caller:hovered-agent', status: 'error', limit: 1 })).calls).toEqual([]);
    expect(await all()).toHaveLength(before);
    // The quickstart's own read still counts from one for that caller.
    expect(await poll('hovered-agent')).toEqual([]);
  });
});
