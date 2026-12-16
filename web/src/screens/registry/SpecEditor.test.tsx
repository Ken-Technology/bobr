// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { SessionProvider } from '../../session/session';
import { SpecEditor } from './SpecEditor';

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

// LARGE is the model the editor opens on, as the model page had it.
const LARGE = obj('model', 'large-1', {
  types: ['chat'], capabilities: { thinking_levels: ['low', 'medium', 'high'] }, price: { input: 3, output: 15 },
  route: [
    { vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', weight: 3, timeout_ms: 30000, first_token_ms: 3000, first_answer_ms: 6000, idle_ms: 10000 }, { vendor: 'fake-b', vendor_model: 'b-large' }] },
    { vendors: [{ vendor: 'fake-c', vendor_model: 'c-large', capabilities: { thinking_levels: ['low', 'high'] } }] },
  ],
}) as unknown as ApiObject;

// routes answers a write of the model: a dry run or a save, recorded in writes, refused when the version is not the
// stored one.
function routes(writes: ApiRequest[]): FixtureRoute[] {
  return [
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/([a-z]+)\/([a-z0-9._-]+)$/,
      reply: (req, m) => {
        writes.push(req);
        const body = JSON.parse(req.body!);
        const current = m![2] === LARGE.name ? LARGE : undefined;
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

// openSpecEditor draws the JSON editor alone, on a model, as the model page's Edit as JSON drew it. The model
// page no longer opens it; a later change deletes it and this file together.
function openSpecEditor(routes: FixtureRoute[], object?: ApiObject) {
  setTransport(fixtureTransport([...routes, ...baseFixtures()]));
  const onClose = vi.fn();
  const onSaved = vi.fn();
  const user = userEvent.setup();
  render(<SessionProvider><SpecEditor kind="model" object={object} onClose={onClose} onSaved={onSaved} /></SessionProvider>);
  return { user, onClose, onSaved };
}

describe('spec editor', () => {
  it("opens on the object's spec as JSON, with its version", () => {
    openSpecEditor(routes([]), LARGE);
    expect((screen.getByLabelText('Spec') as HTMLTextAreaElement).value).toBe(JSON.stringify(LARGE.spec, null, 2));
    expect(screen.getByText('Version 1')).toBeTruthy();
  });

  it('refuses JSON that does not parse without sending anything', async () => {
    const writes: ApiRequest[] = [];
    const { user } = openSpecEditor(routes(writes), LARGE);
    await user.clear(screen.getByLabelText('Spec'));
    await user.type(screen.getByLabelText('Spec'), 'nope');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText(/The spec is not valid JSON/)).toBeTruthy();
    expect(writes).toHaveLength(0);
  });

  it('shows why the server refused a write', async () => {
    const forbidden: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\//,
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'changing sensitive needs the admin role' } } }),
    };
    const { user } = openSpecEditor([forbidden, ...routes([])], LARGE);
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('changing sensitive needs the admin role')).toBeTruthy();
  });

  it('tells the person to reopen the editor when the object changed since they opened it', async () => {
    const conflict: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\//,
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'version 4 is stored' } } }),
    };
    const { user } = openSpecEditor([conflict, ...routes([])], LARGE);
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('This object changed since you opened it. Close the editor and open it again to see the new version.')).toBeTruthy();
  });

  it('says when the spec is the same, and keeps Save off', async () => {
    const same: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\//,
      reply: () => ({ body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: LARGE } }),
    };
    const { user } = openSpecEditor([same, ...routes([])], LARGE);
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('Nothing to change: the spec is the same.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(true);
  });

  it('turns Save off again when the text changes after a check', async () => {
    const writes: ApiRequest[] = [];
    const { user } = openSpecEditor(routes(writes), LARGE);
    await user.click(screen.getByRole('button', { name: 'Check' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(false));
    await user.type(screen.getByLabelText('Note (optional)'), 'y');
    expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(true);
  });

  it('closes the editor on Escape without saving', async () => {
    const writes: ApiRequest[] = [];
    const { user, onClose, onSaved } = openSpecEditor(routes(writes), LARGE);
    expect(screen.getByLabelText('Spec')).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onSaved).not.toHaveBeenCalled();
    expect(writes).toHaveLength(0);
  });

  it('stays open on Escape while a save is on its way, and says it is saving', async () => {
    let release!: () => void;
    const held = new Promise<void>((r) => {
      release = r;
    });
    const writes: ApiRequest[] = [];
    const [put] = routes(writes);
    const slow: FixtureRoute = {
      ...put,
      reply: async (req, m) => {
        if (req.query.get('dry_run') !== 'true') await held;
        return put.reply(req, m);
      },
    };
    const { user, onClose, onSaved } = openSpecEditor([slow, ...routes(writes)], LARGE);
    await user.click(screen.getByRole('button', { name: 'Check' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(false));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await user.keyboard('{Escape}');
    expect(onClose).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'Saving' }).hasAttribute('disabled')).toBe(true);

    release();
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(onSaved).toHaveBeenCalledTimes(1);
    expect(writes).toHaveLength(2);
  });
});
