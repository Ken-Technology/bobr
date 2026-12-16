// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// More of Change model and Set thinking on the demo's fixtures: a model with no thinking control, one level for
// every operation, and what the drawers leave alone. The tests share the demo store and run in order.
import { describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { ChangeSetResult } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { thinkingFixtures } from '../../fixtures/thinking';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { fixtures } from './fixtures';

const ROUTES: FixtureRoute[] = [...changeSetFixtures, ...thinkingFixtures(), ...fixtures];

describe('the demo thinking warning', () => {
  it('warns as the server does: a level a model lacks, never none on a model with no thinking control', async () => {
    setTransport(fixtureTransport(ROUTES));
    const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'operation', name: 'search.rerank', patch: { settings: { model: 'mid-1', thinking: 'none' } } },
      { kind: 'operation', name: 'lead.fit', patch: { settings: { model: 'mid-1' } } },
    ] }, { dryRun: true });
    expect(res.changes.map((c) => c.name).sort()).toEqual(['lead.fit', 'search.rerank']);
    expect((res.warnings ?? []).map((w) => w.message)).toEqual([
      'operation lead.fit asks for thinking low, but model mid-1 has no thinking control: no level is sent',
    ]);
  });
});
