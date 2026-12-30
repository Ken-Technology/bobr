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

  it('counts no case yet on a run it just started, as the server counts the cases with a result', async () => {
    const preview = await api.send<{ tested: { cases: number } }>('POST', '/admin/v1/eval/runs', { suite: 'support-smoke', candidates: ['variant:default'] }, { dryRun: true });
    const run = await api.send<EvalRunDetail>('POST', '/admin/v1/eval/runs', { suite: 'support-smoke', candidates: ['variant:default'] });
    expect(preview.tested.cases).toBeGreaterThan(0);
    expect((await api.get<EvalRunDetail>(`/admin/v1/eval/runs/${run.id}`)).tested?.cases).toBe(0);
  });
});

describe('Stop in the demo', () => {
  it('keeps the stop: the run, the list and its result say stopped from then on, and a second stop is refused', async () => {
    const started = await api.send<EvalRunDetail>('POST', '/admin/v1/eval/runs', { suite: 'support-quality', candidates: ['variant:default', 'variant:concise'] });
    const answer = await api.send<EvalRunDetail>('POST', `/admin/v1/eval/runs/${started.id}/stop`);
    expect([answer.status, answer.stop_reason]).toEqual(['stopped', 'requested']);
    const read = await api.get<EvalRunDetail>(`/admin/v1/eval/runs/${started.id}`);
    expect([read.status, read.stop_reason, read.finished_at]).toEqual(['stopped', 'requested', answer.finished_at]);
    // The result says why it is undecided as the server words a stop, and no longer that the run is running.
    const candidate = read.verdicts!.find((v) => v.role === 'candidate')!;
    expect(candidate.sentence).toBe('variant:concise is undecided: the run was stopped (requested).');
    expect(read.verdicts!.flatMap((v) => v.reasons.map((r) => r.code))).not.toContain('run_running');
    expect(candidate.reasons.find((r) => r.code === 'run_stopped')).toEqual({ code: 'run_stopped', effect: 'blocks', text: 'the run was stopped: requested', why: 'requested' });
    const listed = (await api.get<{ runs: { id: string; status: string }[] }>('/admin/v1/eval/runs')).runs.find((r) => r.id === started.id);
    expect(listed?.status).toBe('stopped');
    await expect(api.send('POST', `/admin/v1/eval/runs/${started.id}/stop`)).rejects.toMatchObject({ status: 409 });
  });
});
