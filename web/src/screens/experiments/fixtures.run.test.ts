// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';
import { api, ApiError, setTransport } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, OperationSpec } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures as registryFixtures } from '../registry/fixtures';
import { fixtures } from './fixtures';

type S = components['schemas'];

const NAME = 'classify-small';
const OP = 'support.classify';
const start = (weights: Record<string, number>, o: { dryRun?: boolean; reason?: string } = {}) =>
  api.send<S['ABWriteResult']>('POST', `/admin/v1/experiments/${NAME}/start`, { weights }, o);
const weightsOf = async () => ((await api.get<ApiObject>(`/admin/v1/objects/operation/${OP}`)).spec as unknown as OperationSpec).variants
  ?.map((v) => [v.name, v.weight]);
const detail = () => api.get<S['ExperimentDetail']>(`/admin/v1/experiments/${NAME}`);
const refusal = async (p: Promise<unknown>) => {
  const e = await p.then(() => undefined, (err: unknown) => err);
  expect(e).toBeInstanceOf(ApiError);
  return { status: (e as ApiError).status, message: (e as ApiError).message };
};

beforeAll(() => setTransport(fixtureTransport([...fixtures, ...registryFixtures])));

// The demo's start route, in order: what it refuses, then a dry run, then the start. The fixtures keep their state
// between these tests, as the demo keeps it between clicks.
describe('POST /admin/v1/experiments/{name}/start (demo fixture)', () => {
  it("refuses what the server refuses, in the server's words, and writes nothing", async () => {
    expect(await refusal(start({ default: 0, small: 100 }))).toEqual({ status: 409, message: `control: variant default of operation ${OP} has weight 0` });
    expect(await refusal(start({ default: 90, large: 10 }))).toEqual({ status: 400, message: `operation ${OP} has no variant large` });
    expect(await refusal(start({ default: 110, small: -10 }))).toEqual({ status: 400, message: 'the weight of small must be 0 or more' });
    expect(await refusal(api.send('POST', '/admin/v1/experiments/draft-concise/start', { weights: { default: 50 } })))
      .toEqual({ status: 409, message: 'concluded: experiment draft-concise is concluded; create a new one to test again' });
    expect(await weightsOf()).toEqual([['default', 100], ['small', 0]]);
    expect((await detail()).phases).toEqual([]);
  });

  it('a dry run says what it would write and leaves the draft as it was', async () => {
    const res = await start({ default: 90, small: 10 }, { dryRun: true });
    expect(res.changes.map((c) => [c.kind, c.name])).toEqual([['operation', OP], ['experiment', NAME]]);
    expect((res.changes[1].after as { state?: string }).state).toBe('running');
    expect(await weightsOf()).toEqual([['default', 100], ['small', 0]]);
    const d = await detail();
    expect(d.spec.state ?? 'draft').toBe('draft');
    expect(d.phases).toEqual([]);
    expect(await refusal(api.get(`/admin/v1/experiments/${NAME}/report`))).toMatchObject({ status: 404 });
  });

  it('a start with no note runs phase 1 at the weights sent, with a first report', async () => {
    const res = await start({ default: 90, small: 10 });
    expect(res.changes.map((c) => [c.kind, c.name])).toEqual([['operation', OP], ['experiment', NAME]]);
    expect(await weightsOf()).toEqual([['default', 90], ['small', 10]]);
    const d = await detail();
    expect(d.spec.state).toBe('running');
    expect(d.phases.map((p) => [p.number, p.weights, p.arms])).toEqual([[1, { default: 90, small: 10 }, ['default', 'small']]]);
    const report = await api.get<S['Report']>(`/admin/v1/experiments/${NAME}/report`);
    expect([report.phase, report.state, report.split_check.status, report.split_check.expected]).toEqual([1, 'running', 'too_few', { default: 0.9, small: 0.1 }]);
    expect(report.result).toEqual({ status: 'no_control', control: 'default', sentence: 'No result yet: control default has had no units in this phase.' });
    // A second start is refused: it runs now.
    expect(await refusal(start({ default: 50, small: 50 }))).toEqual({ status: 409, message: `running: experiment ${NAME} is already running` });
    expect(await weightsOf()).toEqual([['default', 90], ['small', 10]]);
  });
});
