// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { fixtures } from './fixtures';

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

describe('registry: editing', () => {
  it('edits an operation: a dry run shows the change, then save writes it with the version it read', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/operations/support.reply' });

    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    const spec = screen.getByLabelText('Spec');
    await user.clear(spec);
    spec.focus();
    await user.paste(JSON.stringify({ group: 'support', type: 'chat', settings: { model: 'large-1', thinking: 'medium', max_tokens: 1024 } }));
    await user.type(screen.getByLabelText('Reason'), 'longer replies');
    expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(true);

    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('settings.max_tokens: 512 to 1024')).toBeTruthy();
    expect(writes[0].query.get('dry_run')).toBe('true');
    expect(writes[0].headers['X-Bobr-Reason']).toBe('longer replies');

    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1].query.get('dry_run')).toBeNull();
    expect(JSON.parse(writes[1].body!).expected_version).toBe(3);
    await waitFor(() => expect(screen.queryByLabelText('Spec')).toBeNull());
  });

  it('refuses JSON that does not parse without sending anything', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/operations/support.reply' });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await user.clear(screen.getByLabelText('Spec'));
    await user.type(screen.getByLabelText('Spec'), 'nope');
    await user.type(screen.getByLabelText('Reason'), 'x');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText(/The spec is not valid JSON/)).toBeTruthy();
    expect(writes).toHaveLength(0);
  });

  it('hides edits from a reader', async () => {
    const reader: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };
    renderWithApp({ routes: [reader, ...routes([])], hash: '#/operations/support.reply' });
    expect(await screen.findByText('large-1')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
  });

  it('shows why the server refused a write', async () => {
    const forbidden: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\//,
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'changing sensitive needs the admin role' } } }),
    };
    const { user } = renderWithApp({ routes: [forbidden, ...routes([])], hash: '#/operations/support.reply' });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await user.type(screen.getByLabelText('Reason'), 'hide it');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('changing sensitive needs the admin role')).toBeTruthy();
  });

  it('tells the person to reopen the editor when the object changed since they opened it', async () => {
    const conflict: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\//,
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'version 4 is stored' } } }),
    };
    const { user } = renderWithApp({ routes: [conflict, ...routes([])], hash: '#/operations/support.reply' });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await user.type(screen.getByLabelText('Reason'), 'x');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('This object changed since you opened it. Close the editor and open it again to see the new version.')).toBeTruthy();
  });

  it('says when the spec is the same, and keeps Save off', async () => {
    const same: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\//,
      reply: () => ({ body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: OBJECTS.operation[1] } }),
    };
    const { user } = renderWithApp({ routes: [same, ...routes([])], hash: '#/operations/support.reply' });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await user.type(screen.getByLabelText('Reason'), 'x');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('Nothing to change: the spec is the same.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(true);
  });

  it('turns Save off again when the text changes after a check', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/operations/support.reply' });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await user.type(screen.getByLabelText('Reason'), 'x');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(false));
    await user.type(screen.getByLabelText('Reason'), 'y');
    expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(true);
  });

  it('creates an operation: checks the name first, then writes with expected version 0', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/operations' });
    await user.click(await screen.findByRole('button', { name: 'New operation' }));
    expect(screen.getByText('New operation', { selector: '.ph-t' })).toBeTruthy();
    await user.type(screen.getByLabelText('Name'), 'Bad Name');
    await user.type(screen.getByLabelText('Reason'), 'new flow');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText(/A name is 1 to 128 characters/)).toBeTruthy();
    expect(writes).toHaveLength(0);
    await user.clear(screen.getByLabelText('Name'));
    await user.type(screen.getByLabelText('Name'), 'support.summarize');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('Created')).toBeTruthy();
    expect(writes[0].path).toBe('/admin/v1/objects/operation/support.summarize');
    expect(JSON.parse(writes[0].body!)).toEqual({ spec: { group: '', type: 'chat' }, expected_version: 0 });
  });

  it('closes the editor on Escape without saving', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/operations/support.reply' });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    expect(screen.getByLabelText('Spec')).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(screen.queryByLabelText('Spec')).toBeNull();
    expect(writes).toHaveLength(0);
  });

  it('reverts a change with a reason, then loads the list again', async () => {
    const reverts: ApiRequest[] = [];
    const revert: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/changes/12/revert',
      reply: (req) => {
        reverts.push(req);
        return { body: { object: OBJECTS.operation[1], change: { ...CHANGES.changes[0], id: 13, revert_of: 12 } } };
      },
    };
    const { user, calls } = renderWithApp({ routes: [changesRoute, revert, ...routes([])], hash: '#/operations/support.reply/changes' });
    const line = await screen.findByText('settings.max_tokens: 256 to 512');
    const entry = line.closest('.chg') as HTMLElement;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await user.type(within(entry).getByLabelText('Reason'), 'too long');
    const listsBefore = calls.filter((c) => c.path === '/admin/v1/changes').length;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await waitFor(() => expect(reverts).toHaveLength(1));
    expect(reverts[0].headers['X-Bobr-Reason']).toBe('too long');
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/changes').length).toBe(listsBefore + 1));
  });

  it('says a revert is not there yet while the server has no revert route', async () => {
    const notBuilt: FixtureRoute = {
      method: 'POST',
      path: /^\/admin\/v1\/changes\/\d+\/revert$/,
      reply: (req) => ({ status: 404, body: { error: { code: 'not_found', message: `POST ${req.path} is not built yet` } } }),
    };
    const { user } = renderWithApp({ routes: [changesRoute, notBuilt, ...routes([])], hash: '#/operations/support.reply/changes' });
    const entry = (await screen.findByText('settings.max_tokens: 256 to 512')).closest('.chg') as HTMLElement;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await user.type(within(entry).getByLabelText('Reason'), 'too long');
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    expect(await within(entry).findByText('This server cannot revert yet.')).toBeTruthy();
  });

  it('shows the server\'s refusal of a revert under the button', async () => {
    const forbidden: FixtureRoute = {
      method: 'POST',
      path: /^\/admin\/v1\/changes\/\d+\/revert$/,
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'reverting a capture change needs the admin role' } } }),
    };
    const { user } = renderWithApp({ routes: [changesRoute, forbidden, ...routes([])], hash: '#/operations/support.reply/changes' });
    const entry = (await screen.findByText('settings.max_tokens: 256 to 512')).closest('.chg') as HTMLElement;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await user.type(within(entry).getByLabelText('Reason'), 'undo');
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    expect(await within(entry).findByText('reverting a capture change needs the admin role')).toBeTruthy();
  });
});

describe('registry: demo fixtures', () => {
  it('answer a check, a save and a revert as the server would', async () => {
    const { user, calls } = renderWithApp({ routes: fixtures, hash: '#/operations/support.reply/changes' });
    expect(await screen.findByText('settings.thinking: low to medium')).toBeTruthy();
    expect(screen.getByText('TASK-7')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'Edit' }));
    const spec = screen.getByLabelText('Spec') as HTMLTextAreaElement;
    const edited = JSON.parse(spec.value);
    edited.settings.max_tokens = 2048;
    await user.clear(spec);
    spec.focus();
    await user.paste(JSON.stringify(edited));
    await user.type(screen.getByLabelText('Reason'), 'room for longer replies');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('settings.max_tokens: 1024 to 2048')).toBeTruthy();
    const dry = calls.filter((c) => c.method === 'PUT').at(-1)!;
    expect(dry.query.get('dry_run')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByLabelText('Spec')).toBeNull());
    const saved = (await screen.findAllByText('settings.max_tokens: 1024 to 2048'))[0];
    const entry = saved.closest('.chg') as HTMLElement;
    expect(within(entry).getByText('v5')).toBeTruthy();

    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await user.type(within(entry).getByLabelText('Reason'), 'back to the old limit');
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    expect(await screen.findByText(/^Reverted change \d+$/)).toBeTruthy();
    const reverted = screen.getByText('settings.max_tokens: 2048 to 1024').closest('.chg') as HTMLElement;
    expect(within(reverted).getByText('v6')).toBeTruthy();
    expect(within(reverted).getByText(/^Reverted change \d+$/)).toBeTruthy();
  });
});
