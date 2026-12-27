// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { FixtureRoute } from '../../fixtures/transport';
import { navigate } from '../../shell/route';
import { renderSettled } from '../../test/render';
import { analyticsFixtures } from '../analytics/fixtures';
import { keyFixtures } from '../keys/fixtures';
import { fixtures as spendFixtures } from '../spend/fixtures';

// The tests run on Node, which reads TZ again when it is set.
declare const process: { env: Record<string, string | undefined> };

// The routes the Agents list's tests give its tabs.
const all = (): FixtureRoute[] => [...keyFixtures(), ...spendFixtures, ...analyticsFixtures()];
const me = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
const TRACE = (n: number, over = {}) => ({
  trace_id: `t${n}`, name: `invoke_agent run ${n}`, started_at: `2026-12-15T11:0${n}:00Z`, ended_at: `2026-12-15T11:0${n}:02Z`, duration_ms: 2000,
  status: 'ok', errors: 0, spans: 3, calls: 1, cost_usd: 0.0123, input_tokens: 900, cache_read_tokens: 0, cache_write_tokens: 0, reasoning_tokens: 0,
  output_tokens: 100, unpriced_calls: 0, tags: [], metadata: {}, operations: [], models: [], names: [], tools: [], agents: [], failed_steps: [],
  truncated: false, sensitive: false, updated_at: '2026-12-15T11:10:00Z', stale: false, ...over,
});
// traced answers the two reads of the traces block: the caller's calls with these trace ids, then those traces,
// the first of them failed and each one minute newer than the one before it.
const traced = (ids: string[]): FixtureRoute[] => [
  { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: ids.map((trace_id, i) => ({ call_id: `c${i}`, trace_id })), next_cursor: '' } }) },
  { method: 'GET', path: '/admin/v1/traces', reply: (req) => ({ body: { traces: (req.query.get('q') ?? '').replace('trace_id:', '').split(',').map((id, i) => TRACE(i + 1, { trace_id: id, status: i ? 'ok' : 'error' })) } }) },
];
// plain answers the two reads for an agent whose n calls ran outside any trace: each call carries a trace id of its
// own, its call id, and the trace list holds none of them.
const plain = (n: number): FixtureRoute[] => [
  { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: {
    calls: Array.from({ length: n }, (_, i) => ({
      id: `r${i}`, call_id: `c${i}`, trace_id: `c${i}`, operation: 'demo.hello', model: 'fake-small', vendor: 'fake', caller: 'support-bot', status: 'ok',
      attempt: 1, started_at: `2026-12-15T11:5${9 - i}:00Z`, ended_at: `2026-12-15T11:5${9 - i}:00.007Z`, latency_ms: 7, cost_usd: 0.0000032,
      usage: { input_tokens: 9, output_tokens: 3 },
    })),
    next_cursor: '',
  } }) },
  { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [] } }) },
];
// failing answers a request with a 500 while on() says so and when is true of it, else as the fixtures answer it:
// the first route that matches a request answers it, so this one hands the rest on itself.
function failing(method: string, path: string, message: string, on: () => boolean, when: (body: string) => boolean = () => true): FixtureRoute {
  const real = [...traced(['a']), ...all()].filter((r) => r.method === method && r.path === path);
  return {
    method, path,
    reply: (req, match) => (on() && when(req.body ?? '') ? { status: 500, body: { error: { code: 'internal', message } } } : real[0].reply(req, match)),
  };
}
const header = () => document.querySelector('header.hdr') as HTMLElement;
const card = (name: string) => screen.getByRole('group', { name });
const menu = async (user: UserEvent) => {
  await user.click(within(header()).getByRole('button', { name: 'More' }));
  return screen.getAllByRole('menuitem').map((m) => m.textContent);
};
// The toast that says what was applied. A list's footer is a status too, so the role alone is not enough.
const toast = () => waitFor(() => {
  const t = document.querySelector<HTMLElement>('.toast[role="status"]');
  if (!t) throw new Error('No toast yet.');
  return t;
});

describe("an agent's page", () => {
  // The demo spend has rows only for hours gone this month: a fixed clock gives every run the same rows.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('shows the key in its header: the crumb, the id and its state once', async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(screen.getByRole('heading', { level: 1, name: 'support-bot' })).toBeTruthy();
    expect(within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getByRole('link', { name: 'Agents' }).getAttribute('href')).toBe('#/agents');
    expect(within(header()).getByRole('button', { name: /^Copy the id key-/ })).toBeTruthy();
    expect(within(header()).getByText('Idle: last used 1 h ago')).toBeTruthy();
    // The words are on the page, so the icon beside them is decoration.
    expect(within(header()).queryByRole('img', { name: /^Idle/ })).toBeNull();
    // No filled button: nothing here is the page's one main action.
    expect(header().querySelector('.btn.pri')).toBeNull();
    // The page keeps to the kit's column.
    expect(document.querySelector('.scroll > .content.agp')).toBeTruthy();
  });

  it('reads as active once it has a call, before its last use is written', async () => {
    // ci-deploy has no last use in the demo. With no call it is not used yet.
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/ci-deploy' });
    expect(within(header()).getByText('Not used yet')).toBeTruthy();
    expect(within(card('Key')).getByText('Never')).toBeTruthy();
    cleanup();
    // Its first call arrived: the server writes the last use to about a minute, the call is listed at once.
    await renderSettled({ routes: [...plain(1), ...all()], hash: '#/agents/ci-deploy' });
    expect(await within(header()).findByText('Active: made its first call')).toBeTruthy();
    expect(within(header()).queryByText('Not used yet')).toBeNull();
    expect(within(card('Key')).queryByText('Never')).toBeNull();
    expect(within(card('Key')).getByText('Not recorded yet')).toBeTruthy();
  });

  it('draws four tiles from one query, the first two as links to the calls', async () => {
    const { calls } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    for (const label of ['Spend, 7 days', 'Calls, 7 days', 'Error rate, 7 days', 'p95 latency, 7 days']) {
      expect(screen.getByText(label)).toBeTruthy();
    }
    const asked = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}'));
    const tiles = asked.filter((b) => b.compare === 'previous');
    expect(tiles).toHaveLength(1);
    expect(tiles[0].where).toBe('caller:support-bot');
    expect(tiles[0].since).toBe('2026-12-09T00:00:00Z');
    const tile = (label: string) => screen.getByText(label).closest('.tile')!;
    expect(tile('Spend, 7 days').getAttribute('href')).toMatch(/^#\/calls\?q=caller%3Asupport-bot/);
    expect(tile('Calls, 7 days').getAttribute('href')).toMatch(/^#\/calls\?/);
    expect(tile('Error rate, 7 days').getAttribute('href')).toBeNull();
    expect(tile('p95 latency, 7 days').getAttribute('href')).toBeNull();
  });

  it('puts one error with Try again in place of the tiles when their query fails', async () => {
    let fail = true;
    const broken = failing('POST', '/admin/v1/query', 'The query failed.', () => fail, (body) => JSON.parse(body || '{}').compare === 'previous');
    const { user } = await renderSettled({ routes: [broken, ...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(screen.queryByText('Spend, 7 days')).toBeNull();
    const failed = screen.getByText('The query failed.').closest('.empty') as HTMLElement;
    fail = false;
    await user.click(within(failed).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Spend, 7 days')).toBeTruthy();
  });

  it('draws the three chart cards, each from its own read', async () => {
    const { calls } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    for (const title of ['Spend by day', 'Calls by operation', 'Errors by vendor']) expect(screen.getByRole('region', { name: title })).toBeTruthy();
    const spend = calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/spend').map((c) => c.query);
    const daily = spend.find((q) => q.get('interval') === 'day');
    expect([daily?.get('by'), daily?.get('caller'), daily?.get('since')]).toEqual(['caller', 'support-bot', '2026-12-02T00:00:00.000Z']);
    expect(spend.some((q) => q.get('by') === 'operation' && q.get('limit') === '1000' && q.get('caller') === 'support-bot')).toBe(true);
    const asked = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}'));
    expect(asked.some((b) => b.where === 'caller:support-bot -status:ok' && b.by?.[0] === 'vendor')).toBe(true);
    // The week beside the week before, each named in the chart's legend.
    const days = screen.getByRole('region', { name: 'Spend by day' });
    expect(within(days).getAllByText('This week').length).toBeGreaterThan(0);
    expect(within(days).getAllByText('Week before').length).toBeGreaterThan(0);
    // support-bot calls agents.plan in the demo: its row links to the operation.
    const ops = screen.getByRole('region', { name: 'Calls by operation' });
    expect(within(ops).getByRole('link', { name: /^agents\.plan, / }).getAttribute('href')).toBe('#/operations/agents.plan');
  });

  it('counts every call in Calls by operation: the busiest ten by calls, the rest as Others', async () => {
    // Twelve operations, the cheapest of them the busiest: a cut by cost would leave it out.
    const byOp = Array.from({ length: 12 }, (_, i) => ({ key: i ? `support.op${i}` : 'support.tag', calls: i ? i : 500, cost_usd: i ? 10 * i : 0.01 }));
    const real = all().filter((r) => r.method === 'GET' && r.path === '/admin/v1/spend');
    const ops: FixtureRoute = {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req, match) => (req.query.get('by') === 'operation' ? { body: { rows: byOp, total: { calls: 566, cost_usd: 660.01 } } } : real[0].reply(req, match)),
    };
    const { calls } = await renderSettled({ routes: [ops, ...traced([]), ...all()], hash: '#/agents/support-bot' });
    // The read is not cut to the ten costliest: the page ranks by calls itself.
    const asked = calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/spend').map((c) => c.query).find((q) => q.get('by') === 'operation');
    expect(asked?.get('limit')).toBe('1000');
    const card = within(screen.getByRole('region', { name: 'Calls by operation' }));
    const list = within(card.getByRole('list', { name: 'Calls by operation' })).getAllByRole('listitem').map((li) => li.textContent);
    expect(list).toHaveLength(11);
    expect(list[0]).toBe('support.tag500');
    expect(list[1]).toBe('support.op1111');
    // The two least busy are one last line, and no link: there is no one operation behind it.
    expect(list[10]).toBe('Others3');
    expect(card.queryByRole('link', { name: /^Others/ })).toBeNull();
    // 500 + 1 + ... + 11.
    expect(card.getByText('566')).toBeTruthy();
  });

  it('labels the days of Spend by day as the UTC days they are, also west of UTC', async () => {
    const tz = process.env.TZ;
    process.env.TZ = 'America/New_York'; // here a UTC day's midnight is the evening before
    try {
      await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
      const days = within(screen.getByRole('region', { name: 'Spend by day' }));
      // The demo's clock is in Dec 15 UTC: the week ends on it, and starts on Dec 9.
      expect(days.getAllByText('Dec 15').length).toBeGreaterThan(0);
      expect(days.getAllByText('Dec 9').length).toBeGreaterThan(0);
      expect(days.queryByText('Dec 8')).toBeNull();
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
  });

  it('lists the recent traces of its calls, newest first, status first', async () => {
    const { calls } = await renderSettled({ routes: [...traced(['a', 'a', 'b']), ...all()], hash: '#/agents/support-bot' });
    // Every chart has a hidden table of its own: the queries are scoped to this one.
    const table = within(await screen.findByRole('table', { name: 'Recent traces' }));
    const rows = table.getAllByRole('row').filter((r) => r.querySelector('td'));
    expect(rows).toHaveLength(2);
    // b started a minute after a, so it lists first.
    expect(table.getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['#/traces/t/b', '#/traces/t/a']);
    expect(table.getByRole('img', { name: 'Error' })).toBeTruthy();
    expect(table.getByRole('img', { name: 'Success' })).toBeTruthy();
    expect(rows[0].querySelectorAll('.chip')).toHaveLength(3);
    const first = calls.find((c) => c.method === 'GET' && c.path === '/admin/v1/calls');
    expect([first?.query.get('q'), first?.query.get('limit')]).toEqual(['caller:support-bot', '100']);
    const asked = calls.find((c) => c.method === 'GET' && c.path === '/admin/v1/traces');
    expect(asked?.query.get('q')).toBe('trace_id:a,b');
    expect(screen.getByRole('link', { name: 'See its calls' }).getAttribute('href')).toMatch(/^#\/calls\?q=caller%3Asupport-bot/);
  });

  it('says what is true of an agent with no call yet, and asks for no trace', async () => {
    const { calls } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(await screen.findByText('No calls to list')).toBeTruthy();
    expect(screen.getByText('Its calls and traces show here once this agent makes a call.')).toBeTruthy();
    expect(screen.queryByText(/carry a trace id/)).toBeNull();
    expect(screen.getByRole('heading', { name: 'Recent traces' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open its calls' }).getAttribute('href')).toMatch(/^#\/calls\?/);
    expect(calls.some((c) => c.path === '/admin/v1/traces')).toBe(false);
  });

  it('lists its latest calls as Recent calls when no trace is listed for them', async () => {
    // A plain call has a trace id of its own, and the trace list holds a trace only once a span was sent for it:
    // the card never says "No traces yet" about an agent that has calls.
    const { calls } = await renderSettled({ routes: [...plain(7), ...all()], hash: '#/agents/support-bot' });
    const table = within(await screen.findByRole('table', { name: 'Recent calls' }));
    expect(screen.getByRole('heading', { name: 'Recent calls' })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Recent traces' })).toBeNull();
    expect(screen.queryByText('No traces yet')).toBeNull();
    expect(screen.queryByText('No calls to list')).toBeNull();
    // The five newest, as the calls come, each a link to its call; a call that failed and retried is one row.
    expect(table.getAllByRole('link', { name: /^demo\.hello/ }).map((a) => a.getAttribute('href'))).toEqual(['#/calls/c0', '#/calls/c1', '#/calls/c2', '#/calls/c3', '#/calls/c4']);
    const rows = table.getAllByRole('row').filter((r) => r.querySelector('td'));
    expect(rows).toHaveLength(5);
    expect(within(rows[0]).getByRole('img', { name: 'Success' })).toBeTruthy();
    expect(rows[0].textContent).toContain('fake-small');
    expect(rows[0].textContent).toContain('7 ms');
    // The traces were asked for, and none is listed.
    expect(calls.find((c) => c.path === '/admin/v1/traces')?.query.get('q')).toBe('trace_id:c0,c1,c2,c3,c4');
    expect(screen.getByRole('link', { name: 'See its calls' }).getAttribute('href')).toMatch(/^#\/calls\?q=caller%3Asupport-bot/);
  });

  it('opens a call from its row in Recent calls', async () => {
    const { user } = await renderSettled({ routes: [...plain(2), ...all()], hash: '#/agents/support-bot' });
    const table = within(await screen.findByRole('table', { name: 'Recent calls' }));
    await user.click(table.getAllByRole('row').filter((r) => r.querySelector('td'))[1]);
    expect(window.location.hash).toBe('#/calls/c1');
  });

  it('keeps Recent traces when one of its calls has a listed trace', async () => {
    const some: FixtureRoute = { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [TRACE(1, { trace_id: 'c1' })] } }) };
    await renderSettled({ routes: [some, ...plain(3), ...all()], hash: '#/agents/support-bot' });
    const table = within(await screen.findByRole('table', { name: 'Recent traces' }));
    expect(table.getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['#/traces/t/c1']);
    expect(screen.queryByRole('table', { name: 'Recent calls' })).toBeNull();
  });

  it('offers Try again when the traces cannot be read', async () => {
    let fail = true;
    const broken = failing('GET', '/admin/v1/traces', 'The traces are away.', () => fail);
    const { user } = await renderSettled({ routes: [broken, ...traced(['a']), ...all()], hash: '#/agents/support-bot' });
    const block = screen.getByRole('heading', { name: 'Recent traces' }).closest('section') as HTMLElement;
    expect(within(block).getByRole('alert')).toBeTruthy();
    fail = false;
    await user.click(within(block).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', { name: 'Recent traces' })).toBeTruthy();
  });

  it('says what it may do, its quota and its key', async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    const may = card('What it may do');
    expect(within(may).getByText('change')).toBeTruthy();
    expect(within(may).getByText(/Also change the registry/)).toBeTruthy();
    expect(within(may).getByText('Claude Code')).toBeTruthy();
    // Its two grants, each on a line of its own, in words.
    expect(may.querySelectorAll('.agp-grants li')).toHaveLength(2);
    const key = card('Key');
    expect(within(key).getByText(/^bobr_Tf6pAa2/)).toBeTruthy();
    expect(within(key).getByText('Last used')).toBeTruthy();
    expect(within(key).getByText(/ by bo@example\.com$/)).toBeTruthy();
    // The demo gives support-bot a quota of 3,000 a month that switches model at its limit.
    const quota = card('Quota');
    expect(within(quota).getByText(/^of \$3,000\.00 a month\. .+ used/)).toBeTruthy();
    expect(within(quota).getByText(/^At the limit: switch to .+\. Alerts at \d+%\.$/)).toBeTruthy();
    expect(within(quota).getByRole('link', { name: /quota\.caller\.support-bot/ }).getAttribute('href')).toMatch(/^#\/budget\//);
    expect(within(quota).getAllByRole('button').map((b) => b.textContent)).toEqual(['Set quota', 'Remove quota']);
  });

  it("names the tenant a key is bound to, and says when it has no grant and no quota", async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/checkout-web' });
    const may = card('What it may do');
    expect(within(may).getByRole('link', { name: 'tenant-a' }).getAttribute('href')).toBe('#/tenants/tenant-a');
    expect(within(may).getByText('No extra grants.')).toBeTruthy();
    expect(within(may).queryByText('Client')).toBeNull();
  });

  it("offers the list's actions to an admin on a live key, and Remove quota only with a quota", async () => {
    const { user } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/ci-deploy' });
    expect(within(header()).getByText('Not used yet')).toBeTruthy();
    expect(within(card('Quota')).getByText('No quota. It may spend without a limit of its own.')).toBeTruthy();
    expect(within(card('Quota')).getAllByRole('button').map((b) => b.textContent)).toEqual(['Set quota']);
    expect(within(card('Key')).getByText('Never')).toBeTruthy();
    expect(await menu(user)).toEqual(['Open its calls', 'Set quota', 'Change role', 'Rename', 'Revoke']);
  });

  it('shows a revoked key with its state and who revoked it, and no action', async () => {
    const { user } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/triage-agent' });
    expect(within(header()).getByText(/^Revoked /)).toBeTruthy();
    expect(within(card('Key')).getByText(/ by bo@example\.com$/)).toBeTruthy();
    expect(within(card('Quota')).getByText('No quota.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Revoke' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Change role' })).toBeNull();
    expect(await menu(user)).toEqual(['Open its calls']);
  });

  it('says when no key has the name', async () => {
    const { calls } = await renderSettled({ routes: all(), hash: '#/agents/nobody' });
    expect(await screen.findByText('No agent named nobody')).toBeTruthy();
    expect(screen.getByText('It may have been renamed. A revoked key stays listed under Revoked.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open Agents' }).getAttribute('href')).toBe('#/agents');
    expect(screen.getByRole('heading', { level: 1, name: 'nobody' })).toBeTruthy();
    expect(within(header()).queryByRole('button', { name: 'More' })).toBeNull();
    expect(within(header()).queryByRole('button', { name: /^Copy the id/ })).toBeNull();
    // Nothing is asked about a caller that is no key.
    expect(calls.some((c) => c.path === '/admin/v1/calls')).toBe(false);
  });

  it("sends a key's id on to the page of its name", async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    const id = within(header()).getByRole('button', { name: /^Copy the id key-/ }).getAttribute('aria-label')!.replace('Copy the id ', '');
    await renderSettled({ routes: [...traced([]), ...all()], hash: `#/agents/${id}` });
    await waitFor(() => expect(location.hash).toBe('#/agents/support-bot'));
  });

  it("tells someone who is not an admin that the page is an admin's, in one state with the way back, and reads nothing for it", async () => {
    const { calls } = await renderSettled({ routes: [me('read'), ...traced([]), ...all()], hash: '#/agents/support-bot' });
    const state = document.querySelector('.agp .empty') as HTMLElement;
    expect(state.querySelector('.empty-t')!.textContent).toBe("Only an admin can open an agent's page");
    expect(within(state).getByText('Agents lists every caller and what it spent.')).toBeTruthy();
    // The way back, and the calls of the caller the address names, which this role can read.
    expect(within(state).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')?.replace(/\?.*/, '')])).toEqual([
      ['Open Agents', '#/agents'], ['Open its calls', '#/calls'],
    ]);
    expect(within(state).getByRole('link', { name: 'Open its calls' }).getAttribute('href')).toContain('support-bot');
    // One state, not a page of dashes: no tile, no chart, no card and no menu, and nothing asked for them.
    expect(document.querySelectorAll('.agp > *')).toHaveLength(1);
    expect(screen.queryByText('Spend, 7 days')).toBeNull();
    expect(screen.queryByRole('group', { name: 'Quota' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Key' })).toBeNull();
    expect(within(header()).getByRole('heading', { level: 1, name: 'support-bot' })).toBeTruthy();
    expect(within(header()).queryByRole('button', { name: 'More' })).toBeNull();
    expect(within(header()).queryByRole('button', { name: /^Copy the id/ })).toBeNull();
    for (const path of ['/admin/v1/keys', '/admin/v1/query', '/admin/v1/spend', '/admin/v1/calls', '/admin/v1/traces']) {
      expect(calls.filter((c) => c.path === path).map((c) => c.path)).toEqual([]);
    }
  });

  it('says the same to a non-admin whatever the address names, since it cannot tell a key from a typo', async () => {
    await renderSettled({ routes: [me('change'), ...traced([]), ...all()], hash: '#/agents/no-such-agent' });
    expect(document.querySelector('.agp .empty-t')!.textContent).toBe("Only an admin can open an agent's page");
    expect(screen.queryByText(/^No agent named/)).toBeNull();
  });

  it('opens from a name in the list, which shows its card on keyboard focus', async () => {
    const { user } = await renderSettled({ routes: all(), hash: '#/agents' });
    const name = within(screen.getByRole('table', { name: 'Agents' })).getByRole('link', { name: 'support-bot' });
    expect(name.getAttribute('href')).toBe('#/agents/support-bot');
    name.focus();
    // The card is drawn on the body, named by the key.
    const tip = await screen.findByRole('dialog', { name: 'support-bot' });
    expect(within(tip).getByText('Idle: last used 1 h ago')).toBeTruthy();
    expect(within(tip).getByText('Claude Code')).toBeTruthy();
    expect(within(tip).getByText(/ calls, 7 days$/)).toBeTruthy();
    expect(within(tip).getByText(/ this month$/)).toBeTruthy();
    expect(within(tip).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')?.replace(/\?.*/, '')])).toEqual([
      ['Open agent', '#/agents/support-bot'], ['Open its calls', '#/calls'],
    ]);
    await user.keyboard('{Escape}');
  });

  it("keeps a person's name a link to their calls", async () => {
    await renderSettled({ routes: all(), hash: '#/people' });
    await waitFor(() => expect(within(screen.getByRole('table', { name: 'People' })).getByRole('link', { name: 'ana@example.com' }).getAttribute('href')).toMatch(/^#\/calls\?/));
  });

  it("keeps a caller's name a link to its calls for someone who cannot read the keys", async () => {
    await renderSettled({ routes: [me('read'), ...all()], hash: '#/agents' });
    await waitFor(() => expect(within(screen.getByRole('table', { name: 'Agents' })).getByRole('link', { name: 'support-bot' }).getAttribute('href')).toMatch(/^#\/calls\?/));
  });

  it('renames from the page and follows the new name', async () => {
    const { user, calls } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    await user.click(within(header()).getByRole('button', { name: 'More' }));
    await user.click(screen.getByRole('menuitem', { name: 'Rename' }));
    const dialog = screen.getByRole('dialog', { name: 'Rename · key support-bot' });
    const field = within(dialog).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'helper-bot');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 1 change' }));

    const done = await toast();
    expect(done.textContent).toContain('Renamed key support-bot to helper-bot.');
    expect(location.hash).toBe('#/agents/helper-bot');
    expect(screen.getByRole('heading', { level: 1, name: 'helper-bot' })).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    // The key is the same one: the page never says the new name is nobody's, and its cards stay.
    expect(screen.queryByText('No agent named helper-bot')).toBeNull();
    await waitFor(() => expect(within(card('Key')).getByText(/^bobr_Tf6pAa2/)).toBeTruthy());
    // Its week is asked again under the new name, with the name it had: the calls from before the rename are its own.
    const wheres = () => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}') as { where: string; compare?: string });
    await waitFor(() => expect(wheres().some((q) => q.compare === 'previous' && q.where === 'caller:helper-bot,support-bot')).toBe(true));
    await waitFor(() => expect(wheres().some((q) => q.where === 'caller:helper-bot,support-bot -status:ok')).toBe(true));
    await waitFor(() => expect(calls.some((c) => c.method === 'GET' && c.path === '/admin/v1/calls' && c.query.get('q') === 'caller:helper-bot,support-bot')).toBe(true));
    // The ways to its calls list them under both names too: the traces block's link, a tile and the chart's total.
    const both = /^#\/calls\?q=caller%3Ahelper-bot%2Csupport-bot&/;
    await waitFor(() => expect(screen.getByRole('link', { name: 'See its calls' }).getAttribute('href')).toMatch(both));
    expect(screen.getByText('Calls, 7 days').closest('.tile')!.getAttribute('href')).toMatch(both);
    expect(screen.getByText('Spend, 7 days').closest('.tile')!.getAttribute('href')).toMatch(both);
    // The next action starts from the new name.
    await user.click(within(card('Key')).getByRole('button', { name: 'Rename' }));
    expect(await screen.findByRole('dialog', { name: 'Rename · key helper-bot' })).toBeTruthy();
  });

  it("lands the old address of a renamed key on its page and says so, and still says when no key had the name", async () => {
    const store = all();
    const { user } = await renderSettled({ routes: [...traced([]), ...store], hash: '#/agents/support-bot' });
    await user.click(within(card('Key')).getByRole('button', { name: 'Rename' }));
    const dialog = screen.getByRole('dialog', { name: 'Rename · key support-bot' });
    const field = within(dialog).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'helper-bot');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 1 change' }));
    await waitFor(() => expect(location.hash).toBe('#/agents/helper-bot'));
    await user.click(within(await toast()).getByRole('button', { name: 'Dismiss' }));

    // The address a bookmark or Recently viewed still holds.
    act(() => navigate('#/agents/support-bot'));
    await waitFor(() => expect(location.hash).toBe('#/agents/helper-bot'));
    expect((await toast()).textContent).toContain('Opened helper-bot, the new name of the key support-bot.');
    expect(screen.getByRole('heading', { level: 1, name: 'helper-bot' })).toBeTruthy();
    expect(screen.queryByText(/^No agent named/)).toBeNull();
    await waitFor(() => expect(within(card('Key')).getByText(/^bobr_Tf6pAa2/)).toBeTruthy());

    // A name no key ever had is still nobody's.
    act(() => navigate('#/agents/never-was'));
    expect(await screen.findByText('No agent named never-was')).toBeTruthy();
    expect(location.hash).toBe('#/agents/never-was');
  });

  it('draws Revoke as the kit\'s danger button and each card\'s icon before its title, with no class of the page for either', async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    const revoke = await within(card('Key')).findByRole('button', { name: 'Revoke' });
    expect(revoke.className).toBe('btn gh dng sm');
    // The others in the card stay outline buttons.
    expect(within(card('Key')).getByRole('button', { name: 'Rename' }).className).toBe('btn out sm');
    // The icon is the header's, before the heading and outside it: the heading's name is the title alone.
    for (const name of ['What it may do', 'Quota', 'Key']) {
      const head = card(name).querySelector('.card-h')!;
      expect([head.firstElementChild!.tagName.toLowerCase(), head.children[1].tagName, head.children[1].textContent], name).toEqual(['svg', 'H2', name]);
      expect(head.querySelector('h2 svg'), name).toBeNull();
    }
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const own = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/agent.css`, 'utf8');
    expect(own).not.toContain('agp-danger');
    expect(own).not.toContain('.card-h');
  });

  it("starts another agent's page clean: not the drawer or the toast of the agent it came from", async () => {
    const { user } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    // A drawer left open on one agent is not open on the next, where it would still change the first.
    await user.click(within(card('What it may do')).getByRole('button', { name: 'Change role' }));
    expect(screen.getByRole('dialog', { name: 'Change role · support-bot' })).toBeTruthy();
    await act(async () => navigate('#/agents/ci-deploy'));
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'ci-deploy' })).toBeTruthy());
    expect(screen.queryByRole('dialog')).toBeNull();
    // Nor is the toast of what was applied there, with its Undo.
    await act(async () => navigate('#/agents/support-bot'));
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'support-bot' })).toBeTruthy());
    await user.click(within(card('Key')).getByRole('button', { name: 'Revoke' }));
    const dialog = screen.getByRole('dialog', { name: 'Revoke · support-bot' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Revoke support-bot' }));
    expect((await toast()).textContent).toContain('Revoked');
    await act(async () => navigate('#/agents/ci-deploy'));
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'ci-deploy' })).toBeTruthy());
    await waitFor(() => expect(document.querySelector('.toast[role="status"]')).toBeNull());
  });

  it('revokes from the page and stays', async () => {
    const { user } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    await user.click(within(card('Key')).getByRole('button', { name: 'Revoke' }));
    // The list's own drawer, for the one key.
    const dialog = screen.getByRole('dialog', { name: 'Revoke · support-bot' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Revoke support-bot' }));

    const done = await toast();
    expect(done.textContent).toContain('Revoked the key support-bot.');
    expect(location.hash).toBe('#/agents/support-bot');
    await waitFor(() => expect(within(header()).getByText(/^Revoked /)).toBeTruthy());
    expect(screen.queryByRole('button', { name: 'Revoke' })).toBeNull();
    expect(within(card('Key')).getByText('Revoked')).toBeTruthy();
    expect(await menu(user)).toEqual(['Open its calls']);
  });

  it("opens the same drawer from a card's button", async () => {
    const { user } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    await user.click(within(card('What it may do')).getByRole('button', { name: 'Change role' }));
    const fromCard = screen.getByRole('dialog', { name: 'Change role · support-bot' });
    await user.click(within(fromCard).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await user.click(within(header()).getByRole('button', { name: 'More' }));
    await user.click(screen.getByRole('menuitem', { name: 'Change role' }));
    expect(screen.getByRole('dialog', { name: 'Change role · support-bot' })).toBeTruthy();
  });
});
