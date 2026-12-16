// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { fixtureTransport } from '../../fixtures/transport';
import type { BulkResult } from '../../lib/changeSets';
import { suiteObjects } from '../evals/fixtures';
import { calibrations, fixtures, judgeObjects } from './fixtures';
import type { CalibrationAnswer } from './judges';

const seed = JSON.parse(JSON.stringify({ judgeObjects, calibrations, suiteObjects })) as { judgeObjects: typeof judgeObjects; calibrations: typeof calibrations; suiteObjects: typeof suiteObjects };
beforeEach(() => setTransport(fixtureTransport([...changeSetFixtures, ...fixtures])));
afterEach(() => {
  const copy = JSON.parse(JSON.stringify(seed)) as typeof seed;
  judgeObjects.splice(0, judgeObjects.length, ...copy.judgeObjects);
  suiteObjects.splice(0, suiteObjects.length, ...copy.suiteObjects);
  for (const k of Object.keys(calibrations)) delete (calibrations as Record<string, unknown>)[k];
  Object.assign(calibrations, copy.calibrations);
});

const cal = (name: string) => api.get<CalibrationAnswer>(`/admin/v1/eval/judges/${name}/calibration`);
const rename = (name: string, to: string, dryRun = false) =>
  api.send<BulkResult>('POST', `/admin/v1/objects/judge/${name}/rename`, { to }, { dryRun, reason: 'clearer name' });
const scorersOf = (suite: string) => (suiteObjects.find((s) => s.name === suite)!.spec as unknown as { scorers: { judge?: string }[] }).scorers;

describe('judge fixtures', () => {
  it('write a judge through a change set as a new uncalibrated version', async () => {
    const res = await api.send<BulkResult>('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'judge', name: 'helpful', patch: { max_tokens: 400 }, expected_version: 2 },
      { kind: 'judge', name: 'tone', delete: true },
    ] });
    expect(res.change_set?.size).toBe(2);
    const helpful = await api.get<{ version: number; spec: { max_tokens: number } }>('/admin/v1/objects/judge/helpful');
    expect(helpful).toMatchObject({ version: 3, spec: { max_tokens: 400 } });
    expect(await cal('helpful')).toMatchObject({ version: 3, status: 'uncalibrated', calibration: null });
    expect((await cal('helpful')).history[0].id).toBe('cal-h3');
    await expect(cal('tone')).rejects.toMatchObject({ status: 404 });
  });

  it('rename a judge with the suites that name it, as one change set', async () => {
    const dry = await rename('helpful', 'helpful-v2', true);
    expect(dry.change_set).toMatchObject({ id: 0, title: 'Rename judge helpful to helpful-v2' });
    expect(dry.changes.map((c) => [c.id, c.kind, c.name])).toEqual([[0, 'judge', 'helpful-v2'], [0, 'suite', 'support-quality']]);
    expect(judgeObjects.some((j) => j.name === 'helpful')).toBe(true);

    const res = await rename('helpful', 'helpful-v2');
    expect(res.change_set?.size).toBe(2);
    expect(res.changes[0].renamed_from).toBe('helpful');
    expect(judgeObjects.map((j) => j.name)).toEqual(['helpful-pair', 'helpful-v2', 'tone']);
    expect(scorersOf('support-quality').map((s) => s.judge)).toContain('helpful-v2');
    expect(scorersOf('support-pairwise').map((s) => s.judge)).toEqual(['helpful-pair']);
    expect((await cal('helpful-v2')).status).toBe('advisory');
  });

  it('rename a judge no suite names alone', async () => {
    const res = await rename('tone', 'warmth');
    expect(res.change_set).toBeNull();
    expect(res.changes.map((c) => c.name)).toEqual(['warmth']);
  });

  it('refuse a rename the server refuses', async () => {
    await expect(rename('nope', 'x')).rejects.toMatchObject({ status: 404, message: 'judge nope does not exist' });
    await expect(rename('helpful', 'tone')).rejects.toMatchObject({ status: 409, message: 'judge tone already exists' });
    await expect(rename('helpful', 'helpful')).rejects.toMatchObject({ status: 400 });
    await expect(rename('helpful', 'Bad Name')).rejects.toMatchObject({ status: 400 });
  });
});
