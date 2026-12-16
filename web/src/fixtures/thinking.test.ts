// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { components } from '../api/schema';
import { thinkingFixtures } from './thinking';
import { fixtureTransport } from './transport';

type Answer = components['schemas']['ThinkingLevels'];

const get = async (query = '') => {
  const res = await fixtureTransport(thinkingFixtures())({
    method: 'GET', path: '/admin/v1/thinking/levels', query: new URLSearchParams(query), headers: {},
  });
  return { status: res.status, body: JSON.parse(res.body) };
};

describe('thinking levels fixture', () => {
  it('lists every chat model and family, sorted, each entry with six levels in ladder order', async () => {
    const { status, body } = await get();
    const models = (body as Answer).models;
    expect(status).toBe(200);
    expect(models.map((m) => `${m.name}=${m.model}`)).toEqual([
      'included-1=included-1', 'large-1=large-1', 'locked-swift=large-1', 'mid-1=mid-1', 'small-1=small-1', 'small-2=small-2', 'swift=large-1',
    ]);
    for (const v of models.flatMap((m) => m.vendors)) {
      expect(v.sends.map((s) => s.level)).toEqual(['none', 'minimal', 'low', 'medium', 'high', 'max']);
    }
  });

  it('answers one model alone, and not_found for a name that is neither a chat model nor a family', async () => {
    const one = (await get('model=large-1')).body as Answer;
    expect(one.models).toHaveLength(1);
    expect(one.models[0].vendors[2]).toMatchObject({ vendor: 'fake-c', tier: 2 });
    expect(one.models[0].vendors[2].sends[3]).toEqual({
      level: 'medium', sent: 'high', word: 'High', wire: 'output_config.effort: high, thinking.type: adaptive',
    });
    expect(await get('model=embed-1')).toMatchObject({ status: 404, body: { error: { code: 'not_found' } } });
  });
});
