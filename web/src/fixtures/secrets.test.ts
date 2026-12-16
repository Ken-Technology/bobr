// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ApiRequest } from '../api/client';
import { secretFixtures } from './secrets';
import { fixtureTransport } from './transport';

const req = (method: string, path: string, body?: unknown, query = ''): ApiRequest => ({
  method, path, query: new URLSearchParams(query), headers: {}, body: body === undefined ? undefined : JSON.stringify(body),
});

describe('demo secrets', () => {
  it('lists the secrets the demo objects name, by name, with no value', async () => {
    const send = fixtureTransport(secretFixtures());
    const res = await send(req('GET', '/admin/v1/secrets'));
    const list = JSON.parse(res.body) as { secrets: { name: string; updated_at: string; value?: string }[] };
    expect(res.status).toBe(200);
    expect(list.secrets.map((s) => s.name)).toEqual(['fake-a-key', 'fake-b-key', 'fake-c-key', 'hook-secret', 'slack-url', 'tempo-headers']);
    expect(list.secrets.every((s) => s.updated_at && s.value === undefined)).toBe(true);
  });

  it('stores a new secret by its name only, and names the vendors that read it', async () => {
    const send = fixtureTransport(secretFixtures());
    expect(JSON.parse((await send(req('PUT', '/admin/v1/secrets/fake-b-key', { value: 'sk-demo' }))).body)).toEqual({ vendors: ['fake-b'] });
    expect(JSON.parse((await send(req('PUT', '/admin/v1/secrets/new-hook', { value: 'https://hooks.example.com/x' }))).body)).toEqual({ vendors: [] });
    const names = (JSON.parse((await send(req('GET', '/admin/v1/secrets'))).body) as { secrets: { name: string }[] }).secrets.map((s) => s.name);
    expect(names).toContain('new-hook');
    expect((await send(req('PUT', '/admin/v1/secrets/empty', {}))).status).toBe(400);
    await send(req('PUT', '/admin/v1/secrets/dry-one', { value: 'x' }, 'dry_run=true'));
    expect((JSON.parse((await send(req('GET', '/admin/v1/secrets'))).body) as { secrets: { name: string }[] }).secrets.map((s) => s.name)).not.toContain('dry-one');
  });
});
