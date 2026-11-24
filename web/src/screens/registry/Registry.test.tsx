// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

const OBJECTS: Record<string, ReturnType<typeof obj>[]> = {
  operation: [
    obj('operation', 'support.classify', { group: 'support', type: 'chat' }),
    obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { model: 'large-1', thinking: 'medium', max_tokens: 512 } }, 3),
    obj('operation', 'support.draft', { group: 'support', type: 'chat', settings: { model: 'large-1', vendors: ['fake-c', 'fake-a'] } }),
  ],
  group: [obj('group', 'support', { settings: { model: 'small-1' } })],
  model: [
    obj('model', 'large-1', {
      types: ['chat'], capabilities: { thinking_levels: ['low', 'medium', 'high'] }, price: { input: 3, output: 15 },
      route: [
        { vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', weight: 3, timeout_ms: 30000 }, { vendor: 'fake-b', vendor_model: 'b-large' }] },
        { vendors: [{ vendor: 'fake-c', vendor_model: 'c-large', capabilities: { thinking_levels: ['low', 'high'] } }] },
      ],
    }),
    obj('model', 'small-1', { types: ['chat'], price: { input: 0.2, output: 0.8 }, route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-small' }] }] }),
  ],
  vendor: [obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' })],
  override: [],
  settings: [],
};

function routes(writes: ApiRequest[]): FixtureRoute[] {
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z]+)$/, reply: (_req, m) => ({ body: OBJECTS[m![1]] ?? [] }) },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/([a-z]+)\/([a-z0-9._-]+)$/,
      reply: (req, m) => {
        writes.push(req);
        const body = JSON.parse(req.body!);
        const current = OBJECTS[m![1]]?.find((o) => o.name === m![2]);
        if (body.expected_version !== (current?.version ?? 0)) {
          return { status: 409, body: { error: { code: 'conflict', message: 'the object changed' } } };
        }
        const version = (current?.version ?? 0) + 1;
        return {
          body: {
            object: { ...obj(m![1], m![2], body.spec, version) },
            change: {
              id: req.query.get('dry_run') === 'true' ? 0 : 99, project: 'demo', kind: m![1], name: m![2], version,
              before: current?.spec ?? null, after: body.spec, reason: req.headers['X-Bobr-Reason'],
              actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
  ];
}

describe('registry', () => {
  it('shows what an operation runs, inherited values named by their source', async () => {
    renderWithApp({ routes: routes([]), hash: '#/operations/support.classify' });
    expect(await screen.findByText('small-1')).toBeTruthy();
    expect(screen.getAllByText('from group').length).toBeGreaterThan(0);
  });

  it('draws the route in the vendor order the operation sets, with timeouts and own capabilities', async () => {
    renderWithApp({ routes: routes([]), hash: '#/operations/support.draft/route' });
    expect(await screen.findByText('Vendor order from the operation: fake-c, fake-a')).toBeTruthy();
    expect(screen.getByText('Tier 2')).toBeTruthy();
    expect(screen.queryByText('Tier 3')).toBeNull();
    expect(screen.queryByText('fake-b')).toBeNull();
    const [c] = screen.getAllByText('fake-c');
    const [a] = screen.getAllByText('fake-a');
    expect(c.compareDocumentPosition(a) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getByText(/30 s per attempt/)).toBeTruthy();
    expect(screen.getByText('Own capabilities').getAttribute('title')).toContain('low, high');
  });

  it('filters the operations by the model they run, and by name', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/operations?model=small-1' });
    expect(await screen.findByRole('link', { name: 'support.classify' })).toBeTruthy(); // small-1 from its group
    expect(screen.queryByRole('link', { name: 'support.reply' })).toBeNull();
    await user.clear(screen.getByLabelText('Filter operations'));
    await user.type(screen.getByLabelText('Filter operations'), 'reply{Enter}');
    expect(await screen.findByRole('link', { name: 'support.reply' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'support.classify' })).toBeNull();
    expect(window.location.hash).toContain('q=reply');
  });
});

const CHANGES = {
  changes: [
    {
      id: 12, project: 'demo', kind: 'operation', name: 'support.reply', version: 3,
      before: { settings: { max_tokens: 256 } }, after: { settings: { max_tokens: 512 } },
      reason: 'longer answers', actor: 'ana@example.com', actor_kind: 'user', on_behalf_of: 'TASK-7', created_at: '2026-11-22T10:00:00Z',
    },
    {
      id: 11, project: 'demo', kind: 'operation', name: 'support.reply', version: 1,
      before: null, after: { group: 'support', type: 'chat' },
      reason: 'registered on its first call', actor: 'gateway', actor_kind: 'system', created_at: '2026-11-20T10:00:00Z',
    },
  ],
  next_cursor: '',
};
const changesRoute: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: CHANGES }) };

describe('registry: changes', () => {
  it('lists an operation\'s changes with what changed, who, on whose behalf and why', async () => {
    const { calls } = renderWithApp({ routes: [changesRoute, ...routes([])], hash: '#/operations/support.reply/changes' });
    expect(await screen.findByText('settings.max_tokens: 256 to 512')).toBeTruthy();
    expect(screen.getByText('longer answers')).toBeTruthy();
    expect(screen.getByText('TASK-7')).toBeTruthy();
    expect(screen.getByText('gateway')).toBeTruthy();
    expect(screen.getByText('Created')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    const asked = calls.find((c) => c.path === '/admin/v1/changes')!;
    expect(asked.query.get('kind')).toBe('operation');
    expect(asked.query.get('name')).toBe('support.reply');
    expect(asked.query.get('limit')).toBe('20');
  });

  it('says so while the server has no change list', async () => {
    // No changes fixture: the server's not-built answer.
    const notBuilt: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/changes',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'GET /admin/v1/changes is not built yet' } } }),
    };
    renderWithApp({ routes: [notBuilt, ...routes([])], hash: '#/operations/support.reply/changes' });
    expect(await screen.findByText('This server does not have this yet.')).toBeTruthy();
  });

  it('loads the next page while there is one', async () => {
    const paged: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/changes',
      reply: (req) => (req.query.get('cursor') === 'p2'
        ? { body: { changes: [CHANGES.changes[1]], next_cursor: '' } }
        : { body: { changes: [CHANGES.changes[0]], next_cursor: 'p2' } }),
    };
    const { user } = renderWithApp({ routes: [paged, ...routes([])], hash: '#/operations/support.reply/changes' });
    expect(await screen.findByText('settings.max_tokens: 256 to 512')).toBeTruthy();
    expect(screen.queryByText('Created')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByText('Created')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('shows an unknown operation as an empty state with a way back', async () => {
    renderWithApp({ routes: routes([]), hash: '#/operations/nope.op' });
    expect(await screen.findByText('No operation named nope.op.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All operations' }).getAttribute('href')).toBe('#/operations');
  });

  it('shows a failed list as an error with a retry', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }),
    };
    renderWithApp({ routes: [failing, ...routes([])], hash: '#/models' });
    expect(await screen.findByText('the store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });
});
