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
      { kind: 'model', name: 'mid-1', delete: true },
    ] }, { dryRun: true }).catch((e: unknown) => e);
    expect(err).toMatchObject({ status: 409, code: 'conflict', message: 'model large-1 is still used by operation agents.plan, operation support.reply' });
    expect(await names()).toContain('mid-1');
  });

  it('deletes a model nothing names', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...fixtures]));
    const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes: [{ kind: 'model', name: 'mid-1', delete: true }] });
    expect(res.changes.map((c) => [c.name, c.after])).toEqual([['mid-1', null]]);
    expect(await names()).not.toContain('mid-1');
  });
});
