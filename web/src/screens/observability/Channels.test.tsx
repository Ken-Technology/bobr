// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';

const CHANNELS = {
  'ops-hook': { type: 'webhook', url: 'https://hooks.example.com/bobr', secret_ref: 'hook-secret' },
  pager: { type: 'webhook', url: 'https://hooks.example.com/pager' },
  'team-slack': { type: 'slack', url_ref: 'slack-url' },
};

const object = (kind: string, name: string, spec: object) => ({ project: 'demo', kind, name, version: 1, spec, updated_at: '2026-11-25T10:00:00Z', updated_by: 'ana@example.com' });

const ALERTS = [
  object('alert', 'slow-replies', { measure: 'latency_p95_ms', notify: ['ops-hook'] }),
  object('alert', 'error-rate', { measure: 'error_rate', notify: ['ops-hook', 'team-slack'] }),
  // An alert that is off still names its channel: it sends there again once it is on.
  object('alert', 'legacy-errors', { measure: 'errors', notify: ['ops-hook'], disabled: true }),
  object('alert', 'inbox-only', { measure: 'calls' }),
  // A name that is no channel of the settings has no row to stand in.
  object('alert', 'lost', { measure: 'calls', notify: ['gone'] }),
];
const BUDGETS = [
  object('budget', 'vendor-cap', { limit: 5, notify: ['ops-hook'] }),
  object('budget', 'quiet-cap', { limit: 3 }),
];

function routes(over: { alerts?: FixtureRoute['reply']; budgets?: FixtureRoute['reply'] } = {}): FixtureRoute[] {
  return [
    { method: 'GET', path: '/admin/v1/objects/settings/project', reply: () => ({ body: object('settings', 'project', { observability: { channels: CHANNELS } }) }) },
    { method: 'GET', path: '/admin/v1/otel/status', reply: () => ({ body: { exporters: [] } }) },
    { method: 'GET', path: '/admin/v1/objects/alert', reply: over.alerts ?? (() => ({ body: ALERTS })) },
    { method: 'GET', path: '/admin/v1/objects/budget', reply: over.budgets ?? (() => ({ body: BUDGETS })) },
  ];
}

const row = async (name: string) => (await screen.findByRole('rowheader', { name })).closest('tr') as HTMLElement;
// used is a row's Used by cell: its value, without the label a phone shows before it.
const used = (r: HTMLElement) => [...r.querySelectorAll('td')].find((td) => td.querySelector('.dtbl-lbl')?.textContent === 'Used by')!.querySelector('.dtbl-v') as HTMLElement;
const failed = () => ({ status: 500, body: { error: { code: 'internal', message: 'the registry is not reachable' } } });

describe('channels: used by', () => {
  it('names the alerts and the budgets that send to a channel, each a link to its page', async () => {
    const { calls } = renderWithApp({ routes: routes(), hash: '#/channels' });
    const table = await screen.findByRole('table', { name: 'Channels' });
    expect([...table.querySelectorAll('thead .dtbl-hd th')].map((th) => th.textContent)).toEqual(['State', 'Name', 'Type', 'Sends to', 'Signed with', 'Used by', '']);
    const hook = used(await row('ops-hook'));
    // The alerts by name, then the budgets: each the kit's tag of its kind, so its icon says which it is.
    const links = await within(hook).findAllByRole('link');
    expect(links.map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['error-rate', '#/alerts/error-rate'], ['legacy-errors', '#/alerts/legacy-errors'], ['slow-replies', '#/alerts/slow-replies'], ['vendor-cap', '#/budget/vendor-cap'],
    ]);
    for (const a of links) expect(a.className).toBe('chip ol');
    expect(within(used(await row('team-slack'))).getAllByRole('link').map((a) => a.textContent)).toEqual(['error-rate']);
    // Each list is read once, through the read every screen shares.
    for (const kind of ['alert', 'budget']) expect(calls.filter((c) => c.method === 'GET' && c.path === `/admin/v1/objects/${kind}`)).toHaveLength(1);
  });

  it('a channel nothing sends to says so, in plain words', async () => {
    renderWithApp({ routes: routes(), hash: '#/channels' });
    const pager = used(await row('pager'));
    expect((await within(pager).findByText('Not used')).className).toBe('muted');
    expect(within(pager).queryByRole('link')).toBeNull();
  });

  it('does not say Not used of a channel while a list cannot be read', async () => {
    renderWithApp({ routes: routes({ budgets: failed }), hash: '#/channels' });
    const pager = used(await row('pager'));
    expect(await within(pager).findByText('Could not be read')).toBeTruthy();
    expect(within(pager).queryByText('Not used')).toBeNull();
    // What was read is still named: the alerts of a channel, without its budgets.
    expect((await within(used(await row('ops-hook'))).findAllByRole('link')).map((a) => a.textContent)).toEqual(['error-rate', 'legacy-errors', 'slow-replies']);
  });

  it('the type is a plain word in the secondary tone, not a chip', async () => {
    renderWithApp({ routes: routes(), hash: '#/channels' });
    const type = within(await row('team-slack')).getByText('Slack');
    expect(type.className).toBe('muted');
    expect(type.closest('.chip')).toBeNull();
  });
});
