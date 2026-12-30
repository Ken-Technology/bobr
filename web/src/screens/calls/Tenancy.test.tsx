// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';

const A = '0193a1b2-0000-7000-8000-0000000000f1';
const B = '0193a1b2-0000-7000-8000-0000000000f2';
const C = '0193a1b2-0000-7000-8000-0000000000f3';
const KEY = 'tk_aaaaaaaaaaaaaaaaaaaaaaaaaa';

function row(over: Record<string, unknown>) {
  return {
    id: '', call_id: '', attempt: 1, project: 'demo', started_at: '2026-11-23T11:58:00Z', operation: 'support.reply',
    group: 'support', variant: 'default', type: 'chat', model: 'large-1', model_version: 1, vendor: 'fake-a',
    vendor_model: 'a-large', status: 'ok', finish_reason: 'stop', tier: 0,
    usage: { input_tokens: 1200, cache_read_tokens: 800, cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 300, output_tokens: 210 },
    cost_usd: 0.0123, cost_source: 'price_table', latency_ms: 1530, cache_status: 'off', trusted: true, source: 'gateway',
    ...over,
  };
}

const list = (calls: unknown[]): FixtureRoute => ({ method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls, next_cursor: '' } }) });
const detail = (r: ReturnType<typeof row>): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/calls/${r.call_id}`, reply: () => ({ body: { call_id: r.call_id, attempts: [r] } }),
});
const keys = (body: unknown, status = 200): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/tenants/acme/keys', reply: () => ({ status, body }),
});

const KEY_LIST = {
  keys: [{
    id: KEY, project: 'demo', tenant: 'acme', vendor: 'fake-a', hint: 'me-1', verified: 'ok', mode: 'fallback',
    created_at: '2026-11-20T10:00:00Z', created_by: 'ana@example.com',
  }],
  next_cursor: '',
};

// fact is a row of the open call's attributes: the value beside its label, null when the call has no such row.
const fact = (label: string) => {
  const rows = document.querySelector<HTMLElement>('.cpanel .pfacts')!;
  return (within(rows).queryByText(label, { selector: 'dt' })?.nextElementSibling ?? null) as HTMLElement | null;
};

// why is the sentence a flag says on hover, focus and a press: the description of the mark its word sits in.
const why = (word: HTMLElement) => document.getElementById(word.closest('.term')!.getAttribute('aria-describedby')!)!.textContent;

describe('calls: tenancy', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-23T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  // payer is a key of the filter grammar: the text sends it in q, and the server checks its value.
  it('filters by payer', async () => {
    const one = row({ id: A, call_id: A, payer: 'tenant', tenant: 'acme', tenant_key_id: KEY });
    const { calls, user } = renderWithApp({ routes: [list([one])], hash: '#/calls?payer=tenant' });
    await screen.findByRole('link', { name: /support\.reply/ });
    expect(calls.filter((c) => c.path === '/admin/v1/calls').at(-1)!.query.get('q')).toBe('payer:tenant');

    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: Payer is tenant' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Remove filter: Payer is tenant' }));
    await user.click(screen.getByRole('textbox', { name: 'Search calls' }));
    await user.paste('payer:operator');
    await user.keyboard('{Enter}');
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/calls').at(-1)!.query.get('q')).toBe('payer:operator'));
    expect(calls.filter((c) => c.path === '/admin/v1/calls').at(-1)!.query.get('payer')).toBeNull();
    expect(window.location.hash).toBe('#/calls?q=payer%3Aoperator');
  });

  it('marks a tenant-paid row and a stale pick', async () => {
    const paid = row({ id: A, call_id: A, operation: 'support.paid', payer: 'tenant', tenant: 'acme', tenant_key_id: KEY });
    const stale = row({ id: B, call_id: B, operation: 'support.stale', picked: 'alt-1', model: 'small-1', started_at: '2026-11-23T11:57:00Z' });
    const fresh = row({ id: C, call_id: C, operation: 'support.fresh', picked: 'alt-1', model: 'alt-1', payer: 'operator', started_at: '2026-11-23T11:56:00Z' });
    renderWithApp({ routes: [list([paid, stale, fresh])], hash: '#/calls' });

    const p = (await screen.findByRole('link', { name: /support\.paid/ })).closest('tr')!;
    expect(within(p).getByText('Tenant key').getAttribute('title')).toBe("Paid by the tenant's own key");
    expect(within(p).queryByText('Stale pick')).toBeNull();
    const s = screen.getByRole('link', { name: /support\.stale/ }).closest('tr')!;
    // The mark is the kit's flag, amber: its word is text in the row, and its sentence says which model ran.
    const mark = within(s).getByText('Stale pick');
    expect(mark.className).toBe('flag-w');
    expect(mark.closest('.flag')!.className).toBe('term-w flag warn');
    expect(why(mark)).toBe('Picked alt-1; small-1 ran');
    expect(within(s).queryByText('Tenant key')).toBeNull();
    const f = screen.getByRole('link', { name: /support\.fresh/ }).closest('tr')!;
    expect(within(f).queryByText('Stale pick')).toBeNull();
    expect(within(f).queryByText('Tenant key')).toBeNull();
  });

  it('says what a stale pick is on the chip itself, with no line above the list', async () => {
    const stale = row({ id: B, call_id: B, operation: 'support.stale', picked: 'alt-1', model: 'small-1' });
    renderWithApp({ routes: [list([stale])], hash: '#/calls' });
    const s = (await screen.findByRole('link', { name: /support\.stale/ })).closest('tr')!;
    expect(why(within(s).getByText('Stale pick'))).toBe('Picked alt-1; small-1 ran');
    expect(document.querySelector('.calls-note')).toBeNull();
  });

  it('shows payer, key hint, privacy and pick in the detail', async () => {
    const r = row({
      id: A, call_id: A, tenant: 'acme', payer: 'tenant', tenant_key_id: KEY, privacy: 'zdr', privacy_met: true, picked: 'alt-1', model: 'alt-1',
    });
    const { calls } = renderWithApp({ routes: [list([r]), detail(r), keys(KEY_LIST)], hash: `#/calls/${A}` });
    expect(await screen.findByText(`key ${KEY}, hint ...me-1`)).toBeTruthy();
    expect(fact('Tenant')!.querySelector('a')!.getAttribute('href')).toBe('#/tenants/acme');
    expect(fact('Paid by')!.textContent).toBe(`Tenant key ${KEY}, hint ...me-1`);
    expect(fact('Privacy')!.textContent).toBe('zdr met');
    expect(within(fact('Privacy')!).getByText('met')).toBeTruthy();
    // The model a pick chose is a model like any other: its tag, which is its link.
    expect(fact('Picked')!.textContent).toBe('alt-1');
    expect(fact('Picked')!.querySelector('a.chip')!.getAttribute('href')).toBe('#/models/alt-1');
    expect(within(fact('Picked')!).queryByText('Stale pick')).toBeNull();
    const asked = calls.find((c) => c.path === '/admin/v1/tenants/acme/keys')!;
    expect(asked.query.get('limit')).toBe('500');
  });

  it('shows a stale pick in the detail', async () => {
    const r = row({ id: A, call_id: A, picked: 'alt-1', model: 'small-1' });
    renderWithApp({ routes: [list([r]), detail(r)], hash: `#/calls/${A}` });
    // The same flag as the list's row, with the list's sentence, and what it means in words beside it: no
    // tooltip alone says it.
    const flag = await screen.findByText('Stale pick', { selector: '.pfacts .flag-w' });
    expect(flag.closest('.flag')!.className).toBe('term-w flag warn');
    expect(why(flag)).toBe('Picked alt-1; small-1 ran');
    // The row as read: the model, the flag's word, then the sentence (the flag's own tip is not part of it).
    const line = fact('Picked')!.cloneNode(true) as HTMLElement;
    line.querySelector('[role="tooltip"]')!.remove();
    expect(line.textContent).toBe('alt-1 Stale pick small-1 ran: the pick is no longer allowed');
    expect(fact('Paid by')!.textContent).toBe('Operator'); // the store writes operator for a row with no payer
    expect(fact('Privacy')).toBeNull();
  });

  it('step 2\'s call', async () => {
    const r = row({
      id: A, call_id: A, operation: 'support.private', tenant: 't1', payer: 'operator', privacy: 'zdr', privacy_met: true, sensitive: true, vendor: 'fake-z',
    });
    const { calls } = renderWithApp({ routes: [list([r]), detail(r)], hash: `#/calls/${A}` });
    // The list's row says "Not stored" too, on its lock flag: this is the note in the place of the open call's text.
    const input = await screen.findByRole('tabpanel');
    expect(within(input).getByText('Not stored', { selector: '.note b' })).toBeTruthy();
    expect(why(within(screen.getByRole('table', { name: 'Calls' })).getByText('Not stored'))).toBe('Not stored: the call required zero retention, so bobr keeps no text of it');
    expect(fact('Paid by')!.textContent).toBe('Operator');
    expect(fact('Privacy')!.textContent).toBe('zdr met');
    expect(within(input).getByText(/^This call required zero retention\./).textContent).toBe(
      'This call required zero retention. bobr keeps tokens, cost and timing for it, but never the request or response text.',
    );
    expect(screen.queryByText(/is marked sensitive/)).toBeNull();
    expect(calls.some((c) => c.path.endsWith('/capture'))).toBe(false);
    expect(calls.some((c) => c.path.includes('/tenants/'))).toBe(false); // the operator's key needs no key list
  });

  it('the key list not built yet', async () => {
    const r = row({ id: A, call_id: A, tenant: 'acme', payer: 'tenant', tenant_key_id: KEY, privacy: 'zdr', privacy_met: true });
    const stub = keys({ error: { code: 'not_found', message: 'GET /admin/v1/tenants/{tenant}/keys is not built yet' } }, 404);
    const { calls } = renderWithApp({ routes: [list([r]), detail(r), stub], hash: `#/calls/${A}` });
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/tenants/acme/keys')).toBe(true));
    expect(await screen.findByText(`key ${KEY}`)).toBeTruthy();
    expect(screen.queryByText(/hint/)).toBeNull();
    expect(fact('Paid by')!.textContent).toBe(`Tenant key ${KEY}`);
    // In the panel: the list behind it has a Tokens column too.
    const panel = within(document.querySelector<HTMLElement>('.cpanel')!);
    expect(panel.getByText('Attempts')).toBeTruthy();
    expect(panel.getByText('Tokens')).toBeTruthy();
  });

  it('shows the key id alone when the list no longer has it', async () => {
    const r = row({ id: A, call_id: A, tenant: 'acme', payer: 'tenant', tenant_key_id: 'tk_bbbbbbbbbbbbbbbbbbbbbbbbbb' });
    const { calls } = renderWithApp({ routes: [list([r]), detail(r), keys(KEY_LIST)], hash: `#/calls/${A}` });
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/tenants/acme/keys')).toBe(true));
    expect(await screen.findByText('key tk_bbbbbbbbbbbbbbbbbbbbbbbbbb')).toBeTruthy();
    expect(screen.queryByText(/me-1/)).toBeNull();
  });

  for (const tenant of ['..', '.']) {
    it(`a tenant named ${tenant} reads no key route`, async () => {
      // What a browser does: it drops "." and ".." from a path, so ".." reaches GET /admin/v1/keys,
      // which answers a list of API keys.
      const browser: FixtureRoute = { method: 'GET', path: /\/\.\.?\//, reply: () => ({ body: { keys: [{ id: KEY, hint: 'api1' }] } }) };
      const r = row({ id: A, call_id: A, tenant, payer: 'tenant', tenant_key_id: KEY });
      const { calls } = renderWithApp({ routes: [browser, list([r]), detail(r)], hash: `#/calls/${A}` });
      expect(await screen.findByText(`key ${KEY}`)).toBeTruthy();
      expect(fact('Paid by')!.textContent).toBe(`Tenant key ${KEY}`);
      expect(calls.filter((c) => /\/keys(\/|$)/.test(new URL(c.path, 'http://h').pathname))).toEqual([]);
      expect(screen.queryByText(/hint/)).toBeNull();
    });
  }

  it('a refused privacy call', async () => {
    const r = row({
      id: A, call_id: A, status: 'refused', error_kind: 'privacy', privacy: 'region=eu', privacy_met: false, cost_usd: 0, latency_ms: 0, payer: 'operator',
    });
    renderWithApp({ routes: [list([r]), detail(r)], hash: '#/calls' });
    const link = await screen.findByRole('link', { name: /support\.reply/ });
    expect(within(link.closest('tr')!).getByRole('img', { name: 'Refused' })).toBeTruthy();

    window.location.hash = `#/calls/${A}`;
    const ledger = await screen.findByRole('region', { name: 'Attempts' });
    expect(within(ledger).getByText('No vendor meets the privacy need').classList.contains('warn')).toBe(true);
    expect(fact('Privacy')!.textContent).toBe('region=eu not met');
    const notMet = within(fact('Privacy')!).getByText('not met');
    expect(notMet.classList.contains('fail')).toBe(true);
  });
});
