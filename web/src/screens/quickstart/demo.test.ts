// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's first call (src/screens/calls/fixtures.ts): nobody runs a snippet in the demo, so the calls fixture
// answers the quickstart's third read for a new caller with a call by that caller. The fixture's rows are module
// state, so each test here uses caller names of its own.
import { createElement } from 'react';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { act, cleanup, render, screen, within } from '@testing-library/react';
import { api, type ApiRequest, setTransport } from '../../api/client';
import type { CallList, CallRow } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { AgentLink, stateOf } from '../agents/columns';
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

  it("makes no call for a read of a caller's newest failed call by the status parameter", async () => {
    const before = (await all()).length;
    for (let i = 0; i < 4; i++) expect((await api.get<CallList>(CALLS, { q: 'caller:previewed-agent', status: 'error', limit: 1 })).calls).toEqual([]);
    expect(await all()).toHaveLength(before);
    // The quickstart's own read still counts from one for that caller.
    expect(await poll('previewed-agent')).toEqual([]);
  });

  describe("under the card of an agent's name in a list", () => {
    afterEach(cleanup);

    // opened opens the card of a never-used agent's name as the keyboard does, waits for its last failed attempt,
    // and closes it again. It answers the read the card sent for it. The list's card is the kit's card of an agent
    // (ui/EntityLink.tsx, AgentCard), whose line is LastFailure; it reads the keys, the quotas and the key's change
    // rows too, which are no call.
    async function opened(caller: string): Promise<ApiRequest> {
      const sent: ApiRequest[] = [];
      const answer = fixtureTransport(fixtures);
      setTransport((req) => {
        sent.push(req);
        return answer(req);
      });
      const now = new Date();
      const key = { id: 'key-hovered', project: 'demo', name: caller, role: 'call' as const, prefix: 'bobr_Hov3red', created_at: now.toISOString() };
      render(createElement(AgentLink, { row: { id: key.id, name: caller, kind: 'agent', role: key.role, key }, state: stateOf(key, false, now), now }));
      const name = screen.getByRole('link', { name: caller });
      act(() => name.focus());
      const card = await screen.findByRole('dialog', { name: `Agent ${caller}` });
      // A caller with no call has no failed attempt, once the read has answered.
      await within(card).findByText('None in 24 hours');
      act(() => name.blur());
      cleanup();
      const reads = sent.filter((r) => r.path === CALLS);
      expect(reads).toHaveLength(1);
      return reads[0];
    }

    it("makes no call for the read its last failed attempt is: the card's own request, each time it opens", async () => {
      const before = (await all()).length;
      let read: ApiRequest | undefined;
      for (let i = 0; i < 4; i++) read = await opened('hovered-agent');
      // The card asks for the caller's attempts that are not ok, by a term of q and with no status parameter.
      expect(read!.query.get('q')).toBe('caller:hovered-agent -status:ok');
      expect(read!.query.get('status')).toBeNull();
      setTransport(fixtureTransport(fixtures));
      expect(await all()).toHaveLength(before);
      // The quickstart's own read still counts from one for that caller.
      expect(await poll('hovered-agent')).toEqual([]);
    });

    it('makes none either were the card to ask for one row: a read that names a status is not the quickstart\'s', async () => {
      const { query } = await opened('hovered-agent-2');
      setTransport(fixtureTransport(fixtures));
      const before = (await all()).length;
      // The same request with the one-row limit of the quickstart's poll, which is what the guard has to tell apart.
      for (let i = 0; i < 4; i++) expect((await api.get<CallList>(CALLS, { ...Object.fromEntries(query), limit: 1 })).calls).toEqual([]);
      expect(await all()).toHaveLength(before);
      expect(await poll('hovered-agent-2')).toEqual([]);
    });
  });
});
