// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import { type ApiRequest, setTransport } from '../api/client';
import { fixtureTransport } from '../fixtures/transport';
import { ApiError } from '../api/client';
import type { NoChange, WriteResult } from '../api/types';
import { deleteObject, getObject, isNoChange, patch, rebase, specKey, unlessDefault, useObjects, useSharedGet, writeObject } from './objects';
import * as registry from '../screens/registry/registry';
import * as objects from './objects';

const obj = (name: string, spec: unknown = {}, version = 1) => ({
  project: 'demo', kind: 'model', name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

function serve(reply: (req: ApiRequest) => { status?: number; body?: unknown }) {
  const calls: ApiRequest[] = [];
  const answer = fixtureTransport([
    { method: 'GET', path: /^\/admin\/v1\/objects\/[a-z_]+$/, reply },
    { method: 'PUT', path: /^\/admin\/v1\/objects\/[a-z_]+\/[^/]+$/, reply },
    { method: 'DELETE', path: /^\/admin\/v1\/objects\/[a-z_]+\/[^/]+$/, reply },
  ]);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
  return calls;
}

describe('patch', () => {
  it('keeps every key it is not given, so a form never drops a field it does not show', () => {
    const spec = { limit: 100, window: 'month', note: 'kept', match: { vendor: ['fake-a'] } };
    const next = patch(spec, { limit: 150 });
    expect(next).toEqual({ limit: 150, window: 'month', note: 'kept', match: { vendor: ['fake-a'] } });
    // A copy: the stored spec is not changed.
    expect(spec.limit).toBe(100);
    expect(next).not.toBe(spec);
  });

  it('removes a key set to undefined', () => {
    const spec: { limit: number; note?: string; window?: string } = { limit: 100, note: 'old', window: 'day' };
    const next = patch(spec, { note: undefined });
    expect(next).toEqual({ limit: 100, window: 'day' });
    expect(Object.hasOwn(next, 'note')).toBe(false);
  });

  it('keeps a key set to null, false or 0, which are values', () => {
    const next = patch({ a: 1 } as Record<string, unknown>, { b: null, c: false, d: 0 });
    expect(next).toEqual({ a: 1, b: null, c: false, d: 0 });
  });
});

describe('the helpers moved from registry.ts', () => {
  it('are the same functions, still exported from registry.ts', () => {
    expect(registry.changeLines).toBe(objects.changeLines);
    expect(registry.changedPaths).toBe(objects.changedPaths);
    expect(registry.valueText).toBe(objects.valueText);
    expect(registry.headerProblem).toBe(objects.headerProblem);
    expect(registry.NAME).toBe(objects.NAME);
    expect(registry.editRole).toBe(objects.editRole);
    expect(registry.priceUsd).toBe(objects.priceUsd);
    expect(registry.SETTING_KEYS).toBe(objects.SETTING_KEYS);
  });

  it('say a change in words', () => {
    expect(objects.changeLines({ settings: { max_tokens: 1024 } }, { settings: { max_tokens: 2048 } })).toEqual(['max tokens: 1,024 to 2,048']);
    expect(objects.changeLines(null, { limit: 1 })).toEqual(['Created']);
  });

  it('without an order, say the changes by path, as the registry screens always have', () => {
    const before = { settings: { temperature: 0.2, model: 'small-1' }, name_hint: 'a' };
    const after = { settings: { temperature: 0.5, model: 'large-1' }, name_hint: 'b' };
    expect(objects.changeLines(before, after, 3)).toEqual([
      'Reverted change 3', 'name_hint: a to b', 'model: small-1 to large-1', 'temperature: 0.2 to 0.5',
    ]);
    expect(registry.changeLines(before, after, 3)).toEqual(objects.changeLines(before, after, 3, []));
  });

  it('keep the kinds a change key may write, and rate limits need admin', () => {
    expect(objects.editRole('operation')).toBe('change');
    expect(objects.editRole('alert')).toBe('change');
    expect(objects.editRole('rate_limit')).toBe('admin');
    expect(objects.editRole('vendor')).toBe('admin');
    expect(objects.CHANGE_KINDS.has('rate_limit')).toBe(false);
    expect(objects.CHANGE_KINDS.has('model')).toBe(true);
  });
});

describe('changeLines in a form\'s order', () => {
  it('orders each change by the longest data-field it falls under, so a nested field follows its own wrapper', () => {
    const before = { name_hint: 'a', settings: { model: 'small-1', cache: { ttl: 60, scope: 'tenant' }, temperature: 0.2 } };
    const after = { name_hint: 'b', settings: { model: 'large-1', cache: { ttl: 120, scope: 'project' }, temperature: 0.5 } };
    // The form draws Temperature, then the cache's TTL, then the model, then the rest of the cache, then the hint.
    const order = ['settings', 'settings.temperature', 'settings.cache.ttl', 'settings.model', 'settings.cache', 'name_hint'];
    expect(objects.changeLines(before, after, undefined, order)).toEqual([
      'temperature: 0.2 to 0.5',
      'settings.cache.ttl: 60 to 120',
      'model: small-1 to large-1',
      'settings.cache.scope: tenant to project',
      'name_hint: a to b',
    ]);
    // A path no data-field names comes last; a top-level key orders as before.
    expect(objects.changeLines({ a: 1, b: 1, c: 1 }, { a: 2, b: 2, c: 2 }, undefined, ['c', 'a'])).toEqual(['c: 1 to 2', 'a: 1 to 2', 'b: 1 to 2']);
    // A data-field is a whole name: "settings.cache" is no prefix of "settings.cache_ttl".
    expect(objects.changeLines({ settings: { cache_ttl: 1, model: 'a' } }, { settings: { cache_ttl: 2, model: 'b' } }, undefined,
      ['settings.model', 'settings.cache', 'settings'])).toEqual(['model: a to b', 'settings.cache_ttl: 1 to 2']);
  });
});

describe('writeObject and deleteObject', () => {
  it('PUT the spec with expected_version, the reason, the on-behalf-of and the dry run', async () => {
    const calls = serve((req) => ({ body: { object: obj('large-1', JSON.parse(req.body!).spec), change: { id: 0 } } }));
    await writeObject('model', 'large-1', { types: ['chat'] }, { expectedVersion: 3, reason: 'Add chat', onBehalfOf: 'OPS-1', dryRun: true });
    const [put] = calls;
    expect(put.method).toBe('PUT');
    expect(put.path).toBe('/admin/v1/objects/model/large-1');
    expect(JSON.parse(put.body!)).toEqual({ spec: { types: ['chat'] }, expected_version: 3 });
    expect(put.headers['X-Bobr-Reason']).toBe('Add chat');
    expect(put.headers['X-Bobr-On-Behalf-Of']).toBe('OPS-1');
    expect(put.query.get('dry_run')).toBe('true');
  });

  it('escape the name in the path', async () => {
    const calls = serve(() => ({ body: { object: obj('x'), change: { id: 1 } } }));
    await writeObject('prompt', 'support/reply', { type: 'text', text: '' }, { expectedVersion: 0, reason: 'New' });
    expect(calls[0].path).toBe('/admin/v1/objects/prompt/support%2Freply');
    expect(calls[0].query.has('dry_run')).toBe(false);
  });

  it('DELETE with expected_version in the query, beside the dry run', async () => {
    const calls = serve(() => ({ body: { object: obj('large-1'), change: { id: 0 } } }));
    await deleteObject('model', 'large-1', { expectedVersion: 4, reason: 'Retired', dryRun: true });
    const [del] = calls;
    expect(del.method).toBe('DELETE');
    expect(del.path).toBe('/admin/v1/objects/model/large-1');
    expect(del.query.get('expected_version')).toBe('4');
    expect(del.query.get('dry_run')).toBe('true');
    expect(del.headers['X-Bobr-Reason']).toBe('Retired');
    expect(del.body).toBeUndefined();
  });

  it('send no note header when no note is given, or an empty one', async () => {
    const calls = serve(() => ({ body: { object: obj('large-1'), change: { id: 2 } } }));
    await writeObject('model', 'large-1', { types: ['chat'] }, { expectedVersion: 1 });
    await writeObject('model', 'large-1', { types: ['chat'] }, { expectedVersion: 1, reason: '', dryRun: true });
    await deleteObject('model', 'large-1', { expectedVersion: 2 });
    expect(calls.map((c) => c.method)).toEqual(['PUT', 'PUT', 'DELETE']);
    expect(calls.map((c) => Object.hasOwn(c.headers, 'X-Bobr-Reason'))).toEqual([false, false, false]);
  });
});

describe('useObjects', () => {
  it('reads the kind once for every caller on the page', async () => {
    const calls = serve(() => ({ body: [obj('large-1'), obj('small-1')] }));
    const a = renderHook(() => useObjects('model'));
    const b = renderHook(() => useObjects('model'));
    expect(a.result.current.loading).toBe(true);
    await waitFor(() => expect(a.result.current.data?.map((o) => o.name)).toEqual(['large-1', 'small-1']));
    expect(b.result.current.data?.map((o) => o.name)).toEqual(['large-1', 'small-1']);
    expect(a.result.current.loading).toBe(false);
    expect(calls.filter((c) => c.path === '/admin/v1/objects/model')).toHaveLength(1);
    a.unmount();
    b.unmount();
  });

  it('reloads for every caller, and reads again once the page has none', async () => {
    let names = ['large-1'];
    const calls = serve(() => ({ body: names.map((n) => obj(n)) }));
    const a = renderHook(() => useObjects('model'));
    const b = renderHook(() => useObjects('model'));
    await waitFor(() => expect(a.result.current.data).toHaveLength(1));
    names = ['large-1', 'small-1'];
    act(() => a.result.current.reload());
    await waitFor(() => expect(b.result.current.data).toHaveLength(2));
    a.unmount();
    b.unmount();
    expect(calls).toHaveLength(2);
    const c = renderHook(() => useObjects('model'));
    await waitFor(() => expect(c.result.current.data).toHaveLength(2));
    expect(calls).toHaveLength(3);
    c.unmount();
  });

  it('reads the list again after a write of its kind', async () => {
    let names = ['large-1'];
    const calls = serve((req) => (req.method === 'GET'
      ? { body: names.map((n) => obj(n)) }
      : { body: { object: obj('small-1'), change: { id: 7 } } }));
    const a = renderHook(() => useObjects('model'));
    await waitFor(() => expect(a.result.current.data).toHaveLength(1));
    names = ['large-1', 'small-1'];
    // A dry run writes nothing, so the list is not read again.
    await act(() => writeObject('model', 'small-1', {}, { expectedVersion: 0, reason: 'New', dryRun: true }));
    expect(calls.filter((c) => c.method === 'GET')).toHaveLength(1);
    await act(() => writeObject('model', 'small-1', {}, { expectedVersion: 0, reason: 'New' }));
    await waitFor(() => expect(a.result.current.data).toHaveLength(2));
    a.unmount();
  });

  it('reads the list again after a delete of its kind, and leaves another kind\'s list alone', async () => {
    const calls = serve((req) => (req.method === 'GET'
      ? { body: [obj('large-1')] }
      : { body: { object: obj('large-1'), change: { id: 8 } } }));
    const reads = (path: string) => calls.filter((c) => c.method === 'GET' && c.path === path).length;
    const models = renderHook(() => useObjects('model'));
    const groups = renderHook(() => useObjects('group'));
    await waitFor(() => expect(models.result.current.data).toHaveLength(1));
    await waitFor(() => expect(groups.result.current.data).toHaveLength(1));
    // A dry run deletes nothing, so the list is not read again.
    await act(() => deleteObject('model', 'large-1', { expectedVersion: 2, dryRun: true }));
    expect(reads('/admin/v1/objects/model')).toBe(1);
    await act(() => deleteObject('model', 'large-1', { expectedVersion: 2 }));
    await waitFor(() => expect(reads('/admin/v1/objects/model')).toBe(2));
    expect(reads('/admin/v1/objects/group')).toBe(1);
    models.unmount();
    groups.unmount();
  });

  it('reports an error', async () => {
    serve(() => ({ status: 403, body: { error: { code: 'forbidden', message: 'needs read' } } }));
    const a = renderHook(() => useObjects('vendor'));
    await waitFor(() => expect(a.result.current.error).toBeDefined());
    expect(a.result.current.loading).toBe(false);
    expect(a.result.current.data).toBeUndefined();
    a.unmount();
  });
});

describe('unlessDefault', () => {
  it('writes a default only when the stored spec held the key', () => {
    expect(unlessDefault(undefined, 'metric', 'usd', 'usd')).toBeUndefined();
    expect(unlessDefault({ limit: 5 }, 'metric', 'usd', 'usd')).toBeUndefined();
    expect(unlessDefault({ limit: 5, metric: 'tokens' }, 'metric', 'usd', 'usd')).toBe('usd');
    expect(unlessDefault({ limit: 5 }, 'metric', 'calls', 'usd')).toBe('calls');
  });

  it('compares arrays and objects by value', () => {
    expect(unlessDefault({ limit: 5 }, 'alert_at', [0.8], [0.8])).toBeUndefined();
    expect(unlessDefault({ limit: 5, alert_at: [0.5] }, 'alert_at', [0.8], [0.8])).toEqual([0.8]);
    expect(unlessDefault({ limit: 5 }, 'alert_at', [0.5, 0.8], [0.8])).toEqual([0.5, 0.8]);
  });
});

describe('rebase', () => {
  it('puts my changes on the latest version and keeps theirs', () => {
    const base = { limit: 5, window: 'month', note: 'old', match: { vendor: ['fake-a'], tenant: ['t-1'] }, alert_at: [0.8] };
    const mine = { limit: 10, window: 'month', match: { vendor: ['fake-a'], tenant: ['t-1', 't-2'] }, alert_at: [0.8] };
    const latest = { limit: 5, window: 'day', note: 'old', match: { vendor: ['fake-b'], tenant: ['t-1'] }, alert_at: [0.5, 0.8], notify: ['ops'] };
    expect(rebase(base, mine, latest)).toEqual({
      limit: 10, window: 'day', match: { vendor: ['fake-b'], tenant: ['t-1', 't-2'] }, alert_at: [0.5, 0.8], notify: ['ops'],
    });
  });

  it('reads a key named constructor on the side that holds it only', () => {
    // Mine removed the entry: it is removed, not written as what every object answers for that name.
    type Spec = { exporters: Record<string, { url: string }> };
    const removed = rebase<Spec>({ exporters: { constructor: { url: 'a' }, main: { url: 'b' } } }, { exporters: { main: { url: 'b' } } }, { exporters: { constructor: { url: 'a' }, main: { url: 'c' } } });
    expect(Object.keys(removed.exporters)).toEqual(['main']);
    expect(removed.exporters.main).toEqual({ url: 'c' });
    // Mine added it: it is added whole.
    const added = rebase<Spec>({ exporters: {} }, { exporters: { constructor: { url: 'a' } } }, { exporters: { main: { url: 'c' } } });
    expect(Object.keys(added.exporters).sort()).toEqual(['constructor', 'main']);
    expect(Object.hasOwn(added.exporters, 'constructor') && added.exporters.constructor).toEqual({ url: 'a' });
  });

  it('keeps a key with dots in its name whole', () => {
    const base = { bucket_limits: { 'acme.com': 2 } };
    const mine = { bucket_limits: { 'acme.com': 3 } };
    const latest = { bucket_limits: { 'acme.com': 2, 'b.io': 1 } };
    expect(rebase(base, mine, latest)).toEqual({ bucket_limits: { 'acme.com': 3, 'b.io': 1 } });
  });
});

describe('useSharedGet', () => {
  it('asks once for every caller of the same path and query', async () => {
    const calls: ApiRequest[] = [];
    const answer = fixtureTransport([{ method: 'GET', path: '/admin/v1/spend', reply: () => ({ body: { rows: [] } }) }]);
    setTransport((req) => {
      calls.push(req);
      return answer(req);
    });
    const hooks = Array.from({ length: 30 }, () => renderHook(() => useSharedGet<{ rows: unknown[] }>('/admin/v1/spend', { by: 'tenant' })));
    await waitFor(() => expect(hooks[29].result.current.data).toEqual({ rows: [] }));
    expect(calls).toHaveLength(1);
    hooks.forEach((h) => h.unmount());
  });
});

describe('getObject, isNoChange and specKey', () => {
  it('getObject reads one object by its escaped name', async () => {
    const calls: ApiRequest[] = [];
    const answer = fixtureTransport([{ method: 'GET', path: /^\/admin\/v1\/objects\/prompt\/[^/]+$/, reply: () => ({ body: obj('support/reply', {}, 4) }) }]);
    setTransport((req) => {
      calls.push(req);
      return answer(req);
    });
    const o = await getObject('prompt', 'support/reply');
    expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual(['GET /admin/v1/objects/prompt/support%2Freply']);
    expect(o.version).toBe(4);
  });

  it('isNoChange tells the server\'s no_change answer from a write result', () => {
    const none = { changed: false, object: obj('large-1'), error: { code: 'no_change', message: 'the spec equals the stored one' } } as unknown as NoChange;
    expect(isNoChange(none)).toBe(true);
    expect(isNoChange({ object: obj('large-1'), change: { id: 3 } } as unknown as WriteResult)).toBe(false);
  });

  it('specKey is the same for equal specs whatever the order of their keys, and differs when a value does', () => {
    expect(specKey({ a: 1, b: { d: [1, 2], c: 'x' } })).toBe(specKey({ b: { c: 'x', d: [1, 2] }, a: 1 }));
    expect(specKey({ a: 1, b: { d: [2, 1] } })).not.toBe(specKey({ a: 1, b: { d: [1, 2] } }));
    expect(specKey(undefined)).toBe('');
  });
});

describe('a refused write', () => {
  it('carries the checks of a check_failed answer', async () => {
    serve(() => ({
      status: 409,
      body: { error: { code: 'check_failed', message: 'the eval gate refused the change', checks: [{ name: 'support.reply/default: accuracy', ok: false, message: '0.62 is under 0.8' }] } },
    }));
    const err = await writeObject('operation', 'support.reply', {}, { expectedVersion: 2, reason: 'x', dryRun: true }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).code).toBe('check_failed');
    expect((err as ApiError).checks).toEqual([{ name: 'support.reply/default: accuracy', ok: false, message: '0.62 is under 0.8' }]);
  });
});
