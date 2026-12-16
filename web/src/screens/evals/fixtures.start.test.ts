// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import { fixtureTransport } from '../../fixtures/transport';
import type { EvalRunDetail } from './evals';
import { fixtures } from './fixtures';

beforeAll(() => setTransport(fixtureTransport(fixtures)));

describe('Start run in the demo', () => {
  it('starts a new run of the picked suite, which the list and the run page show', async () => {
    const a = await api.send<EvalRunDetail>('POST', '/admin/v1/eval/runs', { suite: 'support-smoke', candidates: ['variant:default'] });
    const b = await api.send<EvalRunDetail>('POST', '/admin/v1/eval/runs', { suite: 'support-quality', candidates: ['variant:default'] });
    expect(a.id).not.toBe(b.id);
    expect([a.suite, a.status, b.suite]).toEqual(['support-smoke', 'running', 'support-quality']);
    expect((await api.get<EvalRunDetail>(`/admin/v1/eval/runs/${a.id}`)).tested?.checks.map((c) => c.name)).toEqual(['format']);
    expect((await api.get<{ runs: { id: string }[] }>('/admin/v1/eval/runs')).runs[0].id).toBe(b.id);
  });
});
