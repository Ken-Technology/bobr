// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { BulkResult } from '../../lib/changeSets';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures, runs, suiteObjects } from './fixtures';

const seed = JSON.parse(JSON.stringify(suiteObjects)) as typeof suiteObjects;
const runSuites = Object.fromEntries(Object.values(runs).map((r) => [r.id, r.suite]));

beforeEach(() => setTransport(fixtureTransport([...changeSetFixtures, ...fixtures])));
afterEach(() => {
  suiteObjects.splice(0, suiteObjects.length, ...JSON.parse(JSON.stringify(seed)));
  for (const r of Object.values(runs)) r.suite = runSuites[r.id];
});

const rename = (name: string, to: string, dryRun = false) =>
  api.send<BulkResult>('POST', `/admin/v1/objects/suite/${name}/rename`, { to }, { dryRun, reason: 'clearer name' });

describe('suite fixtures', () => {
  it('write suites through a change set', async () => {
    const quality = suiteObjects.find((s) => s.name === 'support-quality')!;
    const res = await api.send<BulkResult>('POST', '/admin/v1/change-sets', {
      writes: [
        { kind: 'suite', name: 'support-quality', patch: { repeats: 2 }, expected_version: quality.version },
        { kind: 'suite', name: 'support-smoke', delete: true },
      ],
    });
    expect(res.change_set?.size).toBe(2);
    const listed = await api.get<typeof suiteObjects>('/admin/v1/objects/suite');
    expect(listed.map((s) => s.name)).toEqual(['support-pairwise', 'support-quality']);
    const after = listed.find((s) => s.name === 'support-quality')!;
    expect(after.version).toBe(quality.version + 1);
    expect((after.spec as { repeats?: number }).repeats).toBe(2);
    expect(res.changes.map((c) => c.change_set)).toEqual([res.change_set!.id, res.change_set!.id]);
  });

  it('undo a change set of suites', async () => {
    const res = await api.send<BulkResult>('POST', '/admin/v1/change-sets', {
      writes: suiteObjects.map((s) => ({ kind: 'suite', name: s.name, patch: { cap_usd: 3 }, expected_version: s.version })),
    });
    await api.send('POST', `/admin/v1/change-sets/${res.change_set!.id}/revert`);
    expect(suiteObjects.map((s) => (s.spec as { cap_usd?: number }).cap_usd)).toEqual([undefined, undefined, undefined]);
  });

  it('rename a suite with its runs, and a dry run writes nothing', async () => {
    const dry = await rename('support-quality', 'help-quality', true);
    expect(dry.changes.map((c) => [c.id, c.name, c.renamed_from])).toEqual([[0, 'help-quality', 'support-quality']]);
    expect(suiteObjects.some((s) => s.name === 'support-quality')).toBe(true);
    expect(Object.values(runs).some((r) => r.suite === 'help-quality')).toBe(false);

    const res = await rename('support-quality', 'help-quality');
    expect(res.change_set).toBeNull();
    expect(res.changes[0].renamed_from).toBe('support-quality');
    expect(res.changes[0].reason).toBe('clearer name');
    expect(suiteObjects.map((s) => s.name)).toEqual(['help-quality', 'support-pairwise', 'support-smoke']);
    expect(Object.values(runs).filter((r) => r.suite === 'support-quality')).toHaveLength(0);
    expect(Object.values(runs).some((r) => r.suite === 'help-quality')).toBe(true);
  });

  it('refuse a rename the server refuses', async () => {
    await expect(rename('nope', 'x')).rejects.toMatchObject({ status: 404, message: 'suite nope does not exist' });
    await expect(rename('support-quality', 'support-smoke')).rejects.toMatchObject({ status: 409, message: 'suite support-smoke already exists' });
    await expect(rename('support-quality', 'support-quality')).rejects.toMatchObject({ status: 400 });
    await expect(rename('support-quality', 'Bad Name')).rejects.toMatchObject({ status: 400 });
  });
});
