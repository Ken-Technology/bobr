// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { api, ApiError, setTransport } from '../../api/client';
import type { WriteResult } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { rubricObjects as labelRubrics } from '../labels/fixtures';
import { fixtures, overviews, rubricObjects } from './fixtures';

const seed = JSON.parse(JSON.stringify({ rubricObjects, labelRubrics, overviews })) as {
  rubricObjects: typeof rubricObjects; labelRubrics: typeof labelRubrics; overviews: typeof overviews;
};
beforeEach(() => setTransport(fixtureTransport(fixtures)));
afterEach(() => {
  const copy = JSON.parse(JSON.stringify(seed)) as typeof seed;
  rubricObjects.splice(0, rubricObjects.length, ...copy.rubricObjects);
  for (const k of Object.keys(labelRubrics)) delete labelRubrics[k];
  Object.assign(labelRubrics, copy.labelRubrics);
  for (const k of Object.keys(overviews) as (keyof typeof overviews)[]) Object.assign(overviews[k], copy.overviews[k]);
});

const put = (name: string, spec: unknown, expected: number, dryRun = false) =>
  api.send<WriteResult>('PUT', `/admin/v1/objects/rubric/${name}`, { spec, expected_version: expected }, { dryRun });
const del = (name: string, expected: number) =>
  api.send<WriteResult>('DELETE', `/admin/v1/objects/rubric/${name}`, undefined, { query: { expected_version: expected } });
const tone = () => rubricObjects.find((r) => r.name === 'tone')!;

describe('rubric fixtures', () => {
  it('write a rubric into both screens and the overviews of its judges, and keep a dry run out', async () => {
    const spec = { ...tone().spec, criteria: [{ ...tone().spec.criteria[0], question: 'How kind is the reply?' }] };
    await put('tone', spec, 1, true);
    expect(tone().version).toBe(1);
    const res = await put('tone', spec, 1);
    expect(res.object.version).toBe(2);
    expect(tone().spec.criteria[0].question).toBe('How kind is the reply?');
    expect(labelRubrics.tone.version).toBe(2);
    expect(overviews.tone.what).toMatchObject({ rubric_version: 2, criteria: [{ question: 'How kind is the reply?' }] });
    await expect(put('tone', spec, 1)).rejects.toMatchObject({ status: 409 });
  });

  it('refuse to delete a rubric a judge names, and delete one no judge names from both screens', async () => {
    const refused = await del('helpful', 1).catch((e: unknown) => e);
    expect(refused).toBeInstanceOf(ApiError);
    expect((refused as ApiError).message).toBe('rubric helpful is still used by judge helpful, judge helpful-pair');
    await put('spare', { criteria: tone().spec.criteria }, 0);
    await del('spare', 1);
    expect(rubricObjects.some((r) => r.name === 'spare')).toBe(false);
    expect(Object.hasOwn(labelRubrics, 'spare')).toBe(false);
  });
});
