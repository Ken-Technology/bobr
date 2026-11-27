// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ApiObject, ChangeList, WriteResult } from '../../api/types';
import { fixtures } from './fixtures';

// call answers one request from the demo's observability fixtures, as the fixture transport does.
async function call(method: string, path: string, opts: { query?: Record<string, string>; reason?: string; body?: unknown } = {}) {
  const r = fixtures.find((x) => x.method === method && (typeof x.path === 'string' ? x.path === path : x.path.test(path)))!;
  const m = typeof r.path === 'string' ? null : path.match(r.path);
  const headers: Record<string, string> = opts.reason ? { 'X-Bobr-Reason': opts.reason } : {};
  const req = {
    method, path, query: new URLSearchParams(opts.query), headers,
    body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
  };
  return r.reply(req, m);
}

const settings = async () => (await call('GET', '/admin/v1/objects/settings/project')).body as ApiObject;
const history = async () => ((await call('GET', '/admin/v1/changes', { query: { kind: 'settings', name: 'project' } })).body as ChangeList).changes;

describe('demo settings history', () => {
  it('lists the settings changes, takes a write, and reverts one', async () => {
    const start = await settings();
    const before = await history();
    expect(before.map((c) => c.version)).toEqual([4, 3, 2, 1]);
    expect(before[0].after).toEqual(start.spec);

    const spec = JSON.parse(JSON.stringify(start.spec)) as { observability: { trace_url?: string } };
    delete spec.observability.trace_url;
    const put = await call('PUT', '/admin/v1/objects/settings/project', { reason: 'no trace tool', body: { spec, expected_version: 4 } });
    const written = (put.body as WriteResult).change!;
    expect(written).toMatchObject({ version: 5, reason: 'no trace tool' });
    expect((await history())[0]).toEqual(written);

    const reverted = await call('POST', `/admin/v1/changes/${written.id}/revert`, { reason: 'we still use jaeger' });
    expect((reverted.body as WriteResult).change).toMatchObject({ version: 6, revert_of: written.id });
    expect(await settings()).toMatchObject({ version: 6, spec: start.spec });
    expect((await history()).map((c) => c.version)).toEqual([6, 5, 4, 3, 2, 1]);
  });

  it('pages the history by the last id', async () => {
    const page = (await call('GET', '/admin/v1/changes', { query: { kind: 'settings', name: 'project', limit: '2' } })).body as ChangeList;
    expect(page.changes).toHaveLength(2);
    const next = (await call('GET', '/admin/v1/changes', { query: { kind: 'settings', name: 'project', limit: '2', cursor: page.next_cursor } }))
      .body as ChangeList;
    expect(next.changes[0].version).toBe(page.changes[1].version - 1);
  });

  it("leaves every other object's history and revert to the registry fixture", async () => {
    const other = (await call('GET', '/admin/v1/changes', { query: { kind: 'operation', name: 'support.reply' } })).body as ChangeList;
    expect(other.changes.length).toBeGreaterThan(0);
    expect(other.changes.every((c) => c.kind === 'operation' && c.name === 'support.reply')).toBe(true);
    const reverted = await call('POST', `/admin/v1/changes/${other.changes[0].id}/revert`, { reason: 'undo' });
    expect((reverted.body as WriteResult).change).toMatchObject({ kind: 'operation', name: 'support.reply', revert_of: other.changes[0].id });
  });
});
