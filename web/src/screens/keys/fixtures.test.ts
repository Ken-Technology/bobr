// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it } from 'vitest';
import { type ApiError, api, setTransport } from '../../api/client';
import type { APIKey, Change, ChangeList, KeyBatchResult } from '../../api/types';
import { callerNow } from '../../fixtures/callers';
import { fixtureTransport } from '../../fixtures/transport';
import { keyFixtures } from './fixtures';

const post = <T>(path: string, body: unknown, o: { dryRun?: boolean; reason?: string } = {}) => api.send<T>('POST', path, body, o);
const refused = (path: string, body: unknown) => post(path, body).catch((e: unknown) => e as ApiError);
const byName = async (name: string) => (await api.get<APIKey[]>('/admin/v1/keys')).find((k) => k.name === name);
const role = (v: unknown) => (v as { role: string }).role;

beforeEach(() => setTransport(fixtureTransport(keyFixtures())));

describe('the demo key batch routes', () => {
  it('revoke many as one set, answer the keys in the order asked, and write nothing on a dry run', async () => {
    const dry = await post<KeyBatchResult>('/admin/v1/keys/revoke', { ids: ['key-7', 'key-3'] }, { dryRun: true });
    expect(dry.change_set).toMatchObject({ id: 0, title: 'Revoke 2 keys', size: 2 });
    expect(dry.keys.map((k) => k.name)).toEqual(['support-bot', 'ci-deploy']);
    expect(dry.changes.map((c) => [c.id, c.after])).toEqual([[0, null], [0, null]]);
    expect((await byName('ci-deploy'))?.revoked_at).toBeUndefined();

    const res = await post<KeyBatchResult>('/admin/v1/keys/revoke', { ids: ['key-7', 'key-3'] }, { reason: 'tidy' });
    expect(res.change_set!.id).toBeGreaterThan(0);
    expect(res.change_set!.note).toBe('tidy');
    expect(res.changes.map((c: Change) => c.change_set)).toEqual([res.change_set!.id, res.change_set!.id]);
    expect((await byName('ci-deploy'))?.revoked_at).toBeDefined();
    const log = await api.get<ChangeList>('/admin/v1/changes', { kind: 'key', name: 'ci-deploy' });
    expect(log.changes.map((c) => c.version)).toEqual([2, 1]);
  });

  it('answer a key already revoked as it is, with no change', async () => {
    const res = await post<KeyBatchResult>('/admin/v1/keys/revoke', { ids: ['key-2'] });
    expect(res.change_set).toBeNull();
    expect(res.changes).toEqual([]);
    expect(res.keys.map((k) => k.name)).toEqual(['old-ingest']);
  });

  it('change roles, leave a key already at the role, and refuse what the server refuses', async () => {
    const res = await post<KeyBatchResult>('/admin/v1/keys/update', { ids: ['key-3', 'key-4'], role: 'read' });
    expect(res.change_set).toBeNull();
    expect(res.changes.map((c) => [c.name, role(c.before), role(c.after)])).toEqual([['ci-deploy', 'change', 'read']]);
    const two = await post<KeyBatchResult>('/admin/v1/keys/update', { ids: ['key-4', 'key-7'], role: 'call' }, { dryRun: true });
    expect(two.change_set?.title).toBe('Set the role of 2 keys to call');

    expect(await refused('/admin/v1/keys/update', { ids: ['key-3'], role: 'owner' })).toMatchObject({ status: 400, message: 'role must be call, read, change or admin, not "owner"' });
    expect(await refused('/admin/v1/keys/update', { ids: ['key-2'], role: 'read' })).toMatchObject({ status: 400, message: 'key old-ingest is revoked; a revoked key keeps its role' });
    expect(await refused('/admin/v1/keys/update', { ids: ['key-5'], role: 'read' })).toMatchObject({ status: 400, message: 'key checkout-web: tenant and grants are allowed only on call and change keys' });
    expect(await refused('/admin/v1/keys/update', { ids: ['key-1'], role: 'read' })).toMatchObject({ status: 409, message: 'this would leave the project with no admin key' });
    expect(await refused('/admin/v1/keys/revoke', { ids: [] })).toMatchObject({ status: 400, message: 'ids must name 1 to 1000 keys' });
    expect(await refused('/admin/v1/keys/revoke', { ids: ['key-3', 'key-3'] })).toMatchObject({ status: 400, message: 'key key-3 is named twice' });
    expect(await refused('/admin/v1/keys/revoke', { ids: ['key-99'] })).toMatchObject({ status: 404, message: 'key key-99 does not exist' });
  });
});

describe('the demo key rename route', () => {
  it('renames a key, moves its history, and counts its calls under the new name', async () => {
    const res = await post<{ key: APIKey; changes: Change[] }>('/admin/v1/keys/key-3/rename', { to: 'deploy-bot' }, { reason: 'clearer' });
    expect(res.key.name).toBe('deploy-bot');
    expect(res.changes[0]).toMatchObject({ kind: 'key', name: 'deploy-bot', renamed_from: 'ci-deploy' });
    const log = await api.get<ChangeList>('/admin/v1/changes', { kind: 'key', name: 'deploy-bot' });
    expect(log.changes.map((c) => c.version)).toEqual([2, 1]);
    expect(callerNow('ci-deploy')).toBe('deploy-bot');
    expect(callerNow('support-bot')).toBe('support-bot');
  });

  it('writes nothing on a dry run', async () => {
    await post('/admin/v1/keys/key-3/rename', { to: 'deploy-bot' }, { dryRun: true });
    expect(await byName('ci-deploy')).toBeDefined();
    expect(callerNow('ci-deploy')).toBe('ci-deploy');
  });

  it('refuses what the server refuses, a former name included', async () => {
    await post('/admin/v1/keys/key-3/rename', { to: 'deploy-bot' });
    const rename = (id: string, to: string) => refused(`/admin/v1/keys/${id}/rename`, { to });
    expect(await rename('key-99', 'x')).toMatchObject({ status: 404, message: 'key key-99 does not exist' });
    expect(await rename('key-4', 'dashboard-reader')).toMatchObject({ status: 400, message: 'key dashboard-reader is already named dashboard-reader' });
    expect(await rename('key-2', 'x')).toMatchObject({ status: 400, message: 'key old-ingest is revoked; a revoked key keeps its name' });
    expect(await rename('key-4', 'a,b')).toMatchObject({ status: 400, message: "a key name is 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit" });
    expect(await rename('key-4', 'admin')).toMatchObject({ status: 409, message: 'key admin already exists' });
    expect(await rename('key-4', 'ci-deploy')).toMatchObject({ status: 409, message: 'key ci-deploy is a former name of key deploy-bot, and its calls count there; pick another name' });
    // A new key cannot take a former name either.
    expect(await refused('/admin/v1/keys', { name: 'ci-deploy', role: 'call' })).toMatchObject({ status: 409 });
  });

  it('lets a key take back a former name of its own', async () => {
    await post('/admin/v1/keys/key-3/rename', { to: 'deploy-bot' });
    const back = await post<{ key: APIKey }>('/admin/v1/keys/key-3/rename', { to: 'ci-deploy' });
    expect(back.key.name).toBe('ci-deploy');
    expect(callerNow('deploy-bot')).toBe('ci-deploy');
    expect(callerNow('ci-deploy')).toBe('ci-deploy');
  });
});

describe('the demo key client', () => {
  it('keeps the client a key is made for, on the key and in its change row', async () => {
    const made = await post<{ key: string; api_key: APIKey }>('/admin/v1/keys', { name: 'coder', role: 'call', client: 'claude-code' });
    expect(made.api_key).toMatchObject({ name: 'coder', role: 'call', client: 'claude-code' });
    expect((await byName('coder'))?.client).toBe('claude-code');
    const log = await api.get<ChangeList>('/admin/v1/changes', { kind: 'key', name: 'coder' });
    expect(log.changes[0].after).toEqual({ name: 'coder', role: 'call', client: 'claude-code' });
  });

  it('leaves the client out of a key made without one', async () => {
    const made = await post<{ api_key: APIKey }>('/admin/v1/keys', { name: 'plain', role: 'call' });
    expect('client' in made.api_key).toBe(false);
    const log = await api.get<ChangeList>('/admin/v1/changes', { kind: 'key', name: 'plain' });
    expect(log.changes[0].after).toEqual({ name: 'plain', role: 'call' });
  });

  it('refuses a client the server refuses', async () => {
    const rule = "a key client is 1-64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit";
    for (const client of ['Claude Code', '-cli', 'a'.repeat(65)]) {
      expect(await refused('/admin/v1/keys', { name: 'odd', role: 'call', client })).toMatchObject({ status: 400, message: rule });
    }
    expect(await byName('odd')).toBeUndefined();
  });

  it('seeds six agents with a client, oldest first, and changes no key into an agent', async () => {
    const keys = await api.get<APIKey[]>('/admin/v1/keys');
    expect(keys.filter((k) => k.client).map((k) => [k.name, k.role, k.client])).toEqual([
      ['pr-reviewer', 'change', 'codex'], ['ide-assist', 'call', 'cursor'], ['ci-deploy', 'change', 'codex'], ['shop-search', 'call', 'openai-sdk'],
      ['triage-agent', 'change', 'cursor'], ['support-bot', 'change', 'claude-code'],
    ]);
    // The list is oldest first, as the server's, whatever a key's place in the demo's table; a key's id is that place.
    expect(keys.map((k) => k.created_at)).toEqual(keys.map((k) => k.created_at).sort());
    expect(keys.find((k) => k.name === 'support-bot')!.id).toBe('key-7');
    // A rename and a role change keep it, on the key and on both sides of each change row.
    await post('/admin/v1/keys/key-7/rename', { to: 'support-agent' });
    await post('/admin/v1/keys/update', { ids: ['key-7'], role: 'call' });
    expect((await byName('support-agent'))?.client).toBe('claude-code');
    const log = await api.get<ChangeList>('/admin/v1/changes', { kind: 'key', name: 'support-agent' });
    expect(log.changes.slice(0, 2).flatMap((c) => [c.before, c.after]).map((v) => (v as { client?: string } | undefined)?.client))
      .toEqual(['claude-code', 'claude-code', 'claude-code', 'claude-code']);
  });
});
