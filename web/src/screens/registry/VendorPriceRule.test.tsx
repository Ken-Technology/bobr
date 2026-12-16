// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { inboxRoutes } from '../inbox/fixtures';
import { ruleSentence } from '../upstream/rules';

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
const obj = (kind: string, name: string, spec: unknown, version: number) =>
  ({ project: 'demo', kind, name, version, spec, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com' });

// routes answers the registry lists the vendor page reads, with fake-a following the project and fake-b applying
// prices itself, and records each PUT.
function routes(writes: ApiRequest[]): FixtureRoute[] {
  const lists: Record<string, unknown[]> = {
    vendor: [
      obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', upstream: { new_model: 'ignore' } }, 3),
      obj('vendor', 'fake-b', { adapter: 'openai', base_url: 'https://fake-b.example.com/v1', upstream: { price_change: 'auto' } }, 5),
    ],
    settings: [obj('settings', 'project', { catalog: { upstream: { price_change: 'ask' } } }, 2)],
  };
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: lists[m![1]] ?? [] }) },
    {
      method: 'PUT', path: /^\/admin\/v1\/objects\/vendor\/([^/]+)$/,
      reply: (req, m) => {
        writes.push(req);
        const body = JSON.parse(req.body!) as { spec: unknown; expected_version: number };
        return { body: { object: obj('vendor', m![1], body.spec, body.expected_version + 1), change: { id: 9 } } };
      },
    },
    ...inboxRoutes(),
  ];
}
// block is the vendor's price setting; its first line names the vendor in mono.
const block = () => screen.getByText(/changes a price:/).closest('.rg-rule') as HTMLElement;

describe('a vendor price setting', () => {
  it("shows the project's rule, and the price changes waiting", async () => {
    const { calls } = await renderSettled({ hash: '#/vendors/fake-a', routes: routes([]) });
    expect(block().textContent).toMatch(/^When fake-a changes a price:/);
    const read = calls.find((c) => c.path === '/admin/v1/inbox' && c.query.get('kind') === 'price_change');
    expect(read?.query.get('limit')).toBe('200');
    expect(block().textContent).toContain("Ask me in the inbox (the project's rule)");
    expect(within(block()).getByRole('link', { name: '1 price change waits in the inbox' }).getAttribute('href')).toBe('#/inbox?group=models');
    expect(within(block()).getByRole('link', { name: 'All rules' }).getAttribute('href')).toBe('#/upstream');
  });

  it("shows a vendor's own rule", async () => {
    await renderSettled({ hash: '#/vendors/fake-b', routes: routes([]) });
    expect(block().textContent).toMatch(/^When fake-b changes a price:/);
    expect(block().textContent).toContain('Apply automatically');
    expect(block().textContent).not.toContain("the project's rule");
    // fake-b's one price change was applied automatically, so none waits.
    expect(within(block()).queryByRole('link', { name: /in the inbox/ })).toBeNull();
  });

  it('sets the vendor rule and keeps its other rules', async () => {
    const writes: ApiRequest[] = [];
    const { user } = await renderSettled({ hash: '#/vendors/fake-a', routes: routes(writes) });
    expect(block().textContent).toMatch(/^When fake-a changes a price:/);
    await user.click(within(block()).getByRole('button', { name: 'Change' }));
    const dialog = screen.getByRole('dialog', { name: 'Price changes at fake-a' });
    await user.selectOptions(within(dialog).getByLabelText('When fake-a changes a price'), 'ignore');
    expect(within(dialog).getByText(ruleSentence('price_change', 'ignore'))).toBeTruthy();
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'fake-a reprices daily');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(JSON.parse(writes[0].body!)).toEqual({
      expected_version: 3,
      spec: { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', upstream: { new_model: 'ignore', price_change: 'ignore' } },
    });
    expect(writes[0].headers['X-Bobr-Reason']).toBe('fake-a reprices daily');
  });

  it("goes back to the project's rule", async () => {
    const writes: ApiRequest[] = [];
    const { user } = await renderSettled({ hash: '#/vendors/fake-b', routes: routes(writes) });
    expect(block().textContent).toMatch(/^When fake-b changes a price:/);
    await user.click(within(block()).getByRole('button', { name: 'Change' }));
    const dialog = screen.getByRole('dialog', { name: 'Price changes at fake-b' });
    await user.selectOptions(within(dialog).getByLabelText('When fake-b changes a price'), '');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(JSON.parse(writes[0].body!).spec).toEqual({ adapter: 'openai', base_url: 'https://fake-b.example.com/v1' });
    expect(writes[0].headers['X-Bobr-Reason']).toBeUndefined();
  });

  it('says so when someone else changed the vendor first', async () => {
    const conflict: FixtureRoute = {
      method: 'PUT', path: '/admin/v1/objects/vendor/fake-a',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'version 3 is stale' } } }),
    };
    const { user } = await renderSettled({ hash: '#/vendors/fake-a', routes: [conflict, ...routes([])] });
    expect(block().textContent).toMatch(/^When fake-a changes a price:/);
    await user.click(within(block()).getByRole('button', { name: 'Change' }));
    const dialog = screen.getByRole('dialog', { name: 'Price changes at fake-a' });
    await user.selectOptions(within(dialog).getByLabelText('When fake-a changes a price'), 'auto');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect((await within(dialog).findByRole('alert')).textContent).toMatch(/^Someone else changed this vendor/);
  });

  it('has no Change for someone who may not edit vendors', async () => {
    await renderSettled({ hash: '#/vendors/fake-a', routes: [signedInAs('change'), ...routes([])] });
    expect(block().textContent).toMatch(/^When fake-a changes a price:/);
    expect(within(block()).queryByRole('button', { name: 'Change' })).toBeNull();
  });
});
