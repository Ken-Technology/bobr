// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, ApiError, type ApiRequest, onUnauthorized, setTransport } from './client';

function record(status: number, body: unknown): ApiRequest[] {
  const seen: ApiRequest[] = [];
  setTransport(async (req) => {
    seen.push(req);
    return { status, body: body === undefined ? '' : JSON.stringify(body) };
  });
  return seen;
}

describe('api client', () => {
  afterEach(() => sessionStorage.clear());

  it('puts the reason, the person and dry_run on a write', async () => {
    const seen = record(200, { changed: true });
    await api.send('PUT', '/admin/v1/objects/model/small-1', { a: 1 }, { reason: 'try it', onBehalfOf: 'ana@example.com', dryRun: true });
    expect(seen).toHaveLength(1);
    expect(seen[0].method).toBe('PUT');
    expect(seen[0].headers['X-Bobr-Reason']).toBe('try it');
    expect(seen[0].headers['X-Bobr-On-Behalf-Of']).toBe('ana@example.com');
    expect(seen[0].headers['Content-Type']).toBe('application/json');
    expect(seen[0].query.get('dry_run')).toBe('true');
    expect(seen[0].body).toBe('{"a":1}');
  });

  it('sends the reason and the person as their UTF-8 bytes, one character per byte', async () => {
    const seen = record(200, { changed: true });
    await api.send('PUT', '/x', {}, { reason: 'café', onBehalfOf: '日本' });
    expect(seen[0].headers['X-Bobr-Reason']).toBe('cafÃ©');
    expect(seen[0].headers['X-Bobr-On-Behalf-Of']).toBe('æ\u0097¥æ\u009c¬');
    // Each character is one byte, so fetch sends the header as it is and the server reads valid UTF-8.
    const bytes = Uint8Array.from(seen[0].headers['X-Bobr-Reason'], (c) => c.charCodeAt(0));
    expect(new TextDecoder().decode(bytes)).toBe('café');
  });

  it('sends the stored key and the query', async () => {
    sessionStorage.setItem('bobr-key', 'bobr_k');
    const seen = record(200, { ok: true });
    expect(await api.get('/admin/v1/calls', { limit: 5, model: 'small-1', skip: undefined })).toEqual({ ok: true });
    expect(seen[0].headers['Authorization']).toBe('Bearer bobr_k');
    expect(seen[0].query.toString()).toBe('limit=5&model=small-1');
  });

  it('asks for JSON on every read', async () => {
    const seen = record(200, { ok: true });
    await api.get('/x');
    expect(seen[0].headers['Accept']).toBe('application/json');
  });

  it('getText sends its own Accept and the key, and answers the body as it is', async () => {
    sessionStorage.setItem('bobr-key', 'bobr_k');
    const seen: ApiRequest[] = [];
    setTransport(async (req) => {
      seen.push(req);
      return { status: 200, body: 'kind: vendor\n' };
    });
    expect(await api.getText('/x', 'application/yaml', { limit: 5, skip: undefined })).toBe('kind: vendor\n');
    expect(seen[0].method).toBe('GET');
    expect(seen[0].headers['Accept']).toBe('application/yaml');
    expect(seen[0].headers['Authorization']).toBe('Bearer bobr_k');
    expect(seen[0].query.toString()).toBe('limit=5');
  });

  it('get and getText answer a 404 envelope as the same ApiError', async () => {
    record(404, { error: { code: 'not_found', message: 'no such thing' } });
    for (const read of [() => api.get('/x'), () => api.getText('/x', 'application/yaml')]) {
      const e = (await read().catch((x: unknown) => x)) as ApiError;
      expect(e).toBeInstanceOf(ApiError);
      expect([e.status, e.code, e.message]).toEqual([404, 'not_found', 'no such thing']);
    }
  });

  it('getText tells the listeners about a 401, as get does', async () => {
    const fn = vi.fn();
    const off = onUnauthorized(fn);
    record(401, { error: { code: 'unauthorized', message: 'missing API key' } });
    const e = (await api.getText('/admin/v1/export', 'application/yaml').catch((x: unknown) => x)) as ApiError;
    expect([e.status, e.code]).toEqual([401, 'unauthorized']);
    expect(fn).toHaveBeenCalledTimes(1);
    off();
  });

  it('asks for no type on a write: only reads name one', async () => {
    const seen = record(200, {});
    await api.send('POST', '/x', { a: 1 });
    await api.sendText('PUT', '/x', 'a', 'text/plain');
    expect(seen.map((r) => r.headers['Accept'])).toEqual([undefined, undefined]);
  });

  it('reads an empty answer as undefined', async () => {
    record(204, undefined);
    expect(await api.send('POST', '/auth/logout')).toBeUndefined();
  });

  it('turns an error envelope into an ApiError', async () => {
    record(409, { error: { code: 'conflict', message: 'it changed' } });
    const e = await api.get('/admin/v1/objects/model/small-1').catch((x: unknown) => x);
    expect(e).toBeInstanceOf(ApiError);
    expect((e as ApiError).status).toBe(409);
    expect((e as ApiError).code).toBe('conflict');
    expect((e as ApiError).message).toBe('it changed');
  });

  it('turns a body that is not an envelope into internal', async () => {
    setTransport(async () => ({ status: 502, body: '<html>bad gateway</html>' }));
    const e = (await api.get('/healthz').catch((x: unknown) => x)) as ApiError;
    expect([e.status, e.code, e.message]).toEqual([502, 'internal', 'HTTP 502']);
  });

  it('sendText sends the text unchanged with its content type, the key, the reason and dry_run', async () => {
    sessionStorage.setItem('bobr-key', 'bobr_k');
    const seen = record(200, { added: 2, changed: 0, unchanged: 0 });
    const text = '{"id":"a","input":{"messages":[]}}\n{"id":"b","input":{"messages":[]}}\n';
    const out = await api.sendText('POST', '/admin/v1/eval/datasets/d/cases', text, 'application/x-ndjson', {
      reason: 'seed', onBehalfOf: 'ana@example.com', dryRun: true,
    });
    expect(out).toEqual({ added: 2, changed: 0, unchanged: 0 });
    expect(seen[0].method).toBe('POST');
    expect(seen[0].body).toBe(text);
    expect(seen[0].headers['Content-Type']).toBe('application/x-ndjson');
    expect(seen[0].headers['Authorization']).toBe('Bearer bobr_k');
    expect(seen[0].headers['X-Bobr-Reason']).toBe('seed');
    expect(seen[0].headers['X-Bobr-On-Behalf-Of']).toBe('ana@example.com');
    expect(seen[0].query.toString()).toBe('dry_run=true');

    await api.sendText('PUT', '/x', 'café', 'text/plain', { reason: 'café' });
    expect(seen[1].headers['X-Bobr-Reason']).toBe('cafÃ©');
    expect(seen[1].query.has('dry_run')).toBe(false);
    expect(seen[1].headers['X-Bobr-On-Behalf-Of']).toBeUndefined();
  });

  it('sendText answers an error envelope as an ApiError', async () => {
    record(400, { error: { code: 'invalid', message: 'line 2: a case needs an id' } });
    const e = (await api.sendText('POST', '/x', 'x', 'application/x-ndjson').catch((x: unknown) => x)) as ApiError;
    expect(e).toBeInstanceOf(ApiError);
    expect([e.status, e.code, e.message]).toEqual([400, 'invalid', 'line 2: a case needs an id']);
  });

  it('tells the listeners about a 401 once, until they unsubscribe', async () => {
    const fn = vi.fn();
    const off = onUnauthorized(fn);
    record(401, { error: { code: 'unauthorized', message: 'missing API key' } });
    await expect(api.get('/admin/v1/status')).rejects.toBeInstanceOf(ApiError);
    expect(fn).toHaveBeenCalledTimes(1);
    off();
    await expect(api.get('/admin/v1/status')).rejects.toBeInstanceOf(ApiError);
    expect(fn).toHaveBeenCalledTimes(1);
  });

  it('puts query on the address of a write, beside dry_run', async () => {
    const seen = record(200, {});
    await api.send('DELETE', '/admin/v1/objects/model/small-1', undefined, { reason: 'gone', query: { expected_version: 4, skip: undefined }, dryRun: true });
    expect(seen[0].query.toString()).toBe('expected_version=4&dry_run=true');
    expect(seen[0].body).toBeUndefined();
  });

  it('keeps the checks of a refused write on the ApiError, and only a list of them', async () => {
    const checks = [
      { name: 'eval gate of support.reply', ok: false, message: 'Scored 0.71, under 0.80.' },
      { name: 'eval gate of support.classify', ok: true, advisory: true },
    ];
    record(409, { error: { code: 'check_failed', message: 'A check failed.', checks } });
    const e = (await api.send('PUT', '/admin/v1/objects/operation/support.reply', { spec: {} }).catch((x: unknown) => x)) as ApiError;
    expect(e).toBeInstanceOf(ApiError);
    expect(e.code).toBe('check_failed');
    expect(e.checks).toEqual(checks);
    record(409, { error: { code: 'conflict', message: 'it changed', checks: 'not a list' } });
    const f = (await api.get('/admin/v1/objects/model/small-1').catch((x: unknown) => x)) as ApiError;
    expect(f.checks).toBeUndefined();
  });
});
