// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { ApiObject, ChangeSetResult } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures } from './fixtures';

const names = async () => (await api.get<ApiObject[]>('/admin/v1/objects/model')).map((o) => o.name);

describe('demo: deleting models in a change set', () => {
  it('refuses the whole set when one model is still named, and writes nothing', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const err = await api.send('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'model', name: 'large-1', delete: true },
      { kind: 'model', name: 'included-1', delete: true },
    ] }, { dryRun: true }).catch((e: unknown) => e);
    expect(err).toMatchObject({ status: 409, code: 'conflict', message: 'model large-1 is still used by operation agents.plan, operation support.reply' });
    expect(await names()).toContain('included-1');
  });

  it('deletes a model nothing names', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes: [{ kind: 'model', name: 'included-1', delete: true }] });
    expect(res.changes.map((c) => [c.name, c.after])).toEqual([['included-1', null]]);
    expect(await names()).not.toContain('included-1');
  });

  it('lets the delete through when the same set points every user elsewhere', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'operation', name: 'agents.plan', patch: { settings: { model: 'small-1' } } },
      { kind: 'operation', name: 'support.reply', patch: { settings: { model: 'small-1' } } },
      { kind: 'model', name: 'large-1', delete: true },
    ] }, { dryRun: true });
    expect(res.changes.map((c) => c.name)).toEqual(['agents.plan', 'support.reply', 'large-1']);
    expect(await names()).toContain('large-1');
  });

  it('still refuses to delete an operation an override names', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const err = await api.send('POST', '/admin/v1/change-sets', { writes: [{ kind: 'operation', name: 'support.reply', delete: true }] }, { dryRun: true })
      .catch((e: unknown) => e);
    expect(err).toMatchObject({ status: 409, code: 'conflict', message: expect.stringMatching(/^operation support\.reply is still used by override /) });
  });
});
