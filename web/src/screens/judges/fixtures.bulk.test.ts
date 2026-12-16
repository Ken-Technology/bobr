// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { api, ApiError, setTransport } from '../../api/client';
import type { WriteResult } from '../../api/types';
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

const put = (name: string, spec: unknown, expected: number, dryRun = false) =>
  api.send<WriteResult>('PUT', `/admin/v1/objects/judge/${name}`, { spec, expected_version: expected }, { dryRun });
const del = (name: string, expected: number) =>
  api.send<WriteResult>('DELETE', `/admin/v1/objects/judge/${name}`, undefined, { query: { expected_version: expected } });

describe('one judge', () => {
  it('writes a judge as a new uncalibrated version, and refuses a stale version', async () => {
    const spec = { ...judgeObjects[0].spec, temperature: 0 };
    const dry = await put('helpful', spec, 2, true);
    expect(dry.change.id).toBe(0);
    expect(judgeObjects[0].version).toBe(2);
    const res = await put('helpful', spec, 2);
    expect(res.object.version).toBe(3);
    expect(judgeObjects.find((j) => j.name === 'helpful')!.version).toBe(3);
    expect((await cal('helpful')).status).toBe('uncalibrated');
    await expect(put('helpful', spec, 2)).rejects.toMatchObject({ status: 409 });
  });

  it('creates a judge at version 1 and opens an overview for it', async () => {
    const res = await put('reply-check', { rubric: 'tone', kind: 'classify', model: 'large-1' }, 0);
    expect(res.object.version).toBe(1);
    const o = await api.get<{ version: number; trust: { status: string }; what: { model?: string } }>('/admin/v1/eval/judges/reply-check');
    expect(o).toMatchObject({ version: 1, trust: { status: 'uncalibrated' }, what: { model: 'large-1' } });
  });

  it('answers no verdicts and no disagreements for a new judge, and 404 for a judge that does not exist', async () => {
    await put('reply-check', { rubric: 'tone', kind: 'classify', model: 'large-1' }, 0);
    expect(await api.get('/admin/v1/eval/judges/reply-check/verdicts')).toMatchObject({ judge: 'reply-check', version: 1, verdicts: [] });
    expect(await api.get('/admin/v1/eval/judges/reply-check/disagreements')).toMatchObject({ version: 1, compared: 0, examples: [] });
    await expect(api.get('/admin/v1/eval/judges/nope/verdicts')).rejects.toMatchObject({ status: 404 });
    await expect(api.get('/admin/v1/eval/judges/nope')).rejects.toMatchObject({ status: 404 });
  });

  it('refuses to delete a judge a suite names, and deletes one no suite names', async () => {
    const refused = await del('helpful', 2).catch((e: unknown) => e);
    expect(refused).toBeInstanceOf(ApiError);
    expect((refused as ApiError).message).toContain('judge helpful is still used by suite support-quality');
    await del('tone', 1);
    expect(judgeObjects.some((j) => j.name === 'tone')).toBe(false);
  });
});
