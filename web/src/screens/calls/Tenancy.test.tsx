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

const STALE_NOTE = 'means the model picked for the call is not the one that ran.';

// meta is the panel's line of facts under its title.
const meta = () => document.querySelector('.pmeta') as HTMLElement;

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

    const filter = screen.getByLabelText('Filter or call id');
    expect((filter as HTMLInputElement).value).toBe('payer:tenant');
    await user.clear(filter);
    await user.type(filter, 'payer:operator{Enter}');
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/calls').at(-1)!.query.get('q')).toBe('payer:operator'));
    expect(calls.filter((c) => c.path === '/admin/v1/calls').at(-1)!.query.get('payer')).toBeNull();
    expect(window.location.hash).toBe('#/calls?q=payer%3Aoperator');
  });

  it('marks a tenant-paid row and a stale pick', async () => {
    const paid = row({ id: A, call_id: A, operation: 'support.paid', payer: 'tenant', tenant: 'acme', tenant_key_id: KEY });
    const stale = row({ id: B, call_id: B, operation: 'support.stale', picked: 'alt-1', model: 'small-1', started_at: '2026-11-23T11:57:00Z' });
    const fresh = row({ id: C, call_id: C, operation: 'support.fresh', picked: 'alt-1', model: 'alt-1', payer: 'operator', started_at: '2026-11-23T11:56:00Z' });
    renderWithApp({ routes: [list([paid, stale, fresh])], hash: '#/calls' });

    const p = await screen.findByRole('link', { name: /support\.paid/ });
    expect(within(p.querySelector<HTMLElement>('.c-vendor')!).getByText('tenant key').getAttribute('title')).toBe("Paid by the tenant's own key");
    expect(within(p.querySelector<HTMLElement>('.c-meta')!).getByText('tenant key')).toBeTruthy(); // the phone's line keeps it too
    expect(within(p).queryByText('stale')).toBeNull();
    const s = screen.getByRole('link', { name: /support\.stale/ });
    expect(within(s.querySelector<HTMLElement>('.c-model')!).getByText('stale').getAttribute('title')).toBe('Picked alt-1; small-1 ran');
    // the phone's line keeps it too, with its title
    expect(within(s.querySelector<HTMLElement>('.c-meta')!).getByText('stale').getAttribute('title')).toBe('Picked alt-1; small-1 ran');
    expect(within(s).queryByText('tenant key')).toBeNull();
    const f = screen.getByRole('link', { name: /support\.fresh/ });
    expect(within(f).queryByText('stale')).toBeNull();
    expect(within(f).queryByText('tenant key')).toBeNull();
  });

  it('says what stale means above the list when a row is stale', async () => {
    const stale = row({ id: B, call_id: B, operation: 'support.stale', picked: 'alt-1', model: 'small-1' });
    renderWithApp({ routes: [list([stale])], hash: '#/calls' });
    await screen.findByRole('link', { name: /support\.stale/ });
    const note = screen.getByText(STALE_NOTE).closest('.calls-note') as HTMLElement;
    expect(within(note).getByText('stale')).toBeTruthy();
  });

  it('says nothing about stale when no row is', async () => {
    const fresh = row({ id: C, call_id: C, operation: 'support.fresh', picked: 'alt-1', model: 'alt-1' });
    renderWithApp({ routes: [list([fresh])], hash: '#/calls' });
    await screen.findByRole('link', { name: /support\.fresh/ });
    expect(screen.queryByText(STALE_NOTE)).toBeNull();
  });

  it('shows payer, key hint, privacy and pick in the detail', async () => {
    const r = row({
      id: A, call_id: A, tenant: 'acme', payer: 'tenant', tenant_key_id: KEY, privacy: 'zdr', privacy_met: true, picked: 'alt-1', model: 'alt-1',
    });
    const { calls } = renderWithApp({ routes: [list([r]), detail(r), keys(KEY_LIST)], hash: `#/calls/${A}` });
    expect(await screen.findByText(`key ${KEY}, hint ...me-1`)).toBeTruthy();
    const m = meta();
    expect(m.textContent).toContain('Paid by tenant');
    expect(within(m).getByText('zdr').parentElement?.textContent).toBe('Privacy zdr met');
    expect(within(m).getByText('met')).toBeTruthy();
    expect(within(m).getByText('alt-1').parentElement?.textContent).toBe('Picked alt-1');
    expect(within(m).queryByText('stale')).toBeNull();
    const asked = calls.find((c) => c.path === '/admin/v1/tenants/acme/keys')!;
    expect(asked.query.get('limit')).toBe('500');
  });

  it('shows a stale pick in the detail', async () => {
    const r = row({ id: A, call_id: A, picked: 'alt-1', model: 'small-1' });
    renderWithApp({ routes: [list([r]), detail(r)], hash: `#/calls/${A}` });
    const pill = await screen.findByText('stale', { selector: '.pmeta .pill' });
    expect(pill.getAttribute('title')).toBe('small-1 ran: the pick is no longer allowed');
    expect(within(meta()).getByText('alt-1').parentElement?.textContent).toBe('Picked alt-1 stale');
    expect(meta().textContent).toContain('Paid by operator'); // the store writes operator for a row with no payer
    expect(meta().textContent).not.toContain('Privacy');
  });

  it('step 2\'s call', async () => {
    const r = row({
      id: A, call_id: A, operation: 'support.private', tenant: 't1', payer: 'operator', privacy: 'zdr', privacy_met: true, sensitive: true, vendor: 'fake-z',
    });
    const { calls } = renderWithApp({ routes: [list([r]), detail(r)], hash: `#/calls/${A}` });
    expect(await screen.findByText('Not stored')).toBeTruthy();
    const m = meta();
    expect(m.textContent).toContain('Paid by operator');
    expect(within(m).getByText('zdr').parentElement?.textContent).toBe('Privacy zdr met');
    expect(within(m).getByText('met')).toBeTruthy();
    expect(screen.getByText(/^This call required zero retention\./).textContent).toBe(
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
    expect(meta().textContent).toContain('Paid by tenant');
    expect(screen.getByText('Attempts')).toBeTruthy();
    expect(screen.getByText('Tokens')).toBeTruthy();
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
      expect(meta().textContent).toContain('Paid by tenant');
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
    expect(link.querySelector('.c-st .st')?.textContent).toBe('Refused');

    window.location.hash = `#/calls/${A}`;
    expect(await screen.findByText('Refused: No vendor meets the privacy need')).toBeTruthy();
    const m = meta();
    expect(within(m).getByText('region=eu').parentElement?.textContent).toBe('Privacy region=eu not met');
    const notMet = within(m).getByText('not met');
    expect(notMet.classList.contains('fail')).toBe(true);
  });
});
