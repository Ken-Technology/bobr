// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it } from 'vitest';
import type { components } from '../../api/schema';
import { api, setTransport } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import type { BulkResult } from '../../lib/changeSets';
import { datasetBulkFixtures, type DatasetStores } from './fixtures.bulk';

type Dataset = components['schemas']['Dataset'];
type Case = components['schemas']['Case'];
type ChangeResult = components['schemas']['ChangeResult'];

const ds = (name: string, n: number): Dataset => ({ name, kind: 'cases', operation: 'support.reply', created_at: '2026-11-01T09:00:00Z', cases: n, dev: n, holdout: 0 });
const kase = (id: string): Case => ({ id, split: 'dev', input: { messages: [{ role: 'user', content: [{ type: 'text', text: id }] }] }, valid_from: '2026-11-01T09:00:00Z' });
const suite = (name: string, dataset: string) => ({ project: 'demo', kind: 'suite', name, version: 1, spec: { operation: 'support.reply', dataset, scorers: [] }, updated_at: '2026-11-01T09:00:00Z', updated_by: 'ana@example.com' }) as unknown as ApiObject;

let s: DatasetStores;
beforeEach(() => {
  s = {
    datasets: [ds('gold', 2), ds('silver', 1), { name: 'labels.helpful', kind: 'labels', rubric: 'helpful', created_at: '2026-11-01T09:00:00Z', cases: 0, dev: 0, holdout: 0 }],
    cases: new Map([['gold', [kase('c1'), kase('c2')]], ['silver', [kase('c3')]]]),
    suites: [suite('reply-a', 'gold'), suite('reply-b', 'gold'), suite('reply-c', 'silver')],
  };
  setTransport(fixtureTransport(datasetBulkFixtures(s)));
});

const del = (name: string, dryRun = false) => api.send<ChangeResult>('DELETE', `/admin/v1/eval/datasets/${name}`, undefined, { dryRun });
const rename = (name: string, to: string, dryRun = false) => api.send<BulkResult>('POST', `/admin/v1/eval/datasets/${name}/rename`, { to }, { dryRun });
const batch = (route: 'delete' | 'update', body: object, dryRun = false) =>
  api.send<BulkResult>('POST', `/admin/v1/eval/datasets/${route}`, body, { dryRun });

describe('dataset fixtures', () => {
  it('delete a dataset with its cases; a dry run writes nothing', async () => {
    const dry = await del('gold', true);
    expect(dry.change).toMatchObject({ id: 0, kind: 'dataset', name: 'gold', after: null, before: { cases: 2 } });
    expect(s.datasets).toHaveLength(3);
    const res = await del('gold');
    expect(res.change!.id).toBeGreaterThan(0);
    expect(s.datasets.map((d) => d.name)).toEqual(['silver', 'labels.helpful']);
    expect(s.cases.has('gold')).toBe(false);
    await expect(del('gold')).rejects.toMatchObject({ status: 404, message: 'dataset gold not found' });
  });

  it('rename a dataset with its cases and the suites that name it, in one change set', async () => {
    const dry = await rename('gold', 'gold-v2', true);
    expect(dry.change_set).toMatchObject({ id: 0, title: 'Rename dataset gold to gold-v2', size: 3 });
    expect(dry.changes.map((c) => [c.id, c.kind, c.name])).toEqual([[0, 'dataset', 'gold-v2'], [0, 'suite', 'reply-a'], [0, 'suite', 'reply-b']]);
    expect(s.datasets[0].name).toBe('gold');

    const res = await rename('gold', 'gold-v2');
    expect(res.change_set!.id).toBeGreaterThan(0);
    expect(res.changes[0].renamed_from).toBe('gold');
    expect(res.changes.every((c) => c.change_set === res.change_set!.id)).toBe(true);
    expect(s.datasets.map((d) => d.name)).toEqual(['gold-v2', 'silver', 'labels.helpful']);
    expect(s.cases.get('gold-v2')).toHaveLength(2);
    expect(s.cases.has('gold')).toBe(false);
    expect(s.suites.map((x) => (x.spec as unknown as { dataset: string }).dataset)).toEqual(['gold-v2', 'gold-v2', 'silver']);
    expect(s.suites.map((x) => x.version)).toEqual([2, 2, 1]);
    await expect(del('gold')).rejects.toMatchObject({ status: 404 });
  });

  it('rename a dataset no suite names alone', async () => {
    s.suites.splice(2, 1);
    const res = await rename('silver', 'bronze');
    expect(res.change_set).toBeNull();
    expect(res.changes.map((c) => c.name)).toEqual(['bronze']);
    expect(res.changes[0].change_set).toBeUndefined();
  });

  it('refuse a rename the server refuses', async () => {
    await expect(rename('nope', 'x')).rejects.toMatchObject({ status: 404, message: 'dataset nope does not exist' });
    await expect(rename('gold', 'gold')).rejects.toMatchObject({ status: 400, message: 'dataset gold is already named gold' });
    await expect(rename('gold', 'Bad Name')).rejects.toMatchObject({ status: 400 });
    await expect(rename('gold', 'labels.other')).rejects.toMatchObject({ status: 400, message: "dataset names starting with labels. are kept for rubrics' labelled examples" });
    await expect(rename('labels.helpful', 'helpful')).rejects.toMatchObject({ status: 400, message: 'dataset labels.helpful holds the labelled examples of rubric helpful and keeps its name' });
    await expect(rename('gold', 'silver')).rejects.toMatchObject({ status: 409, message: 'dataset silver already exists' });
    await del('silver');
    await expect(rename('gold', 'silver')).rejects.toMatchObject({ status: 409, message: 'dataset silver was deleted, and its history keeps the name; pick another name' });
  });

  it('delete many in one change set that cannot be undone, all or none', async () => {
    await expect(batch('delete', { names: ['gold', 'missing'] })).rejects.toMatchObject({ status: 404, message: 'dataset missing not found' });
    expect(s.datasets).toHaveLength(3);
    const dry = await batch('delete', { names: ['gold', 'silver'] }, true);
    expect(dry.change_set).toMatchObject({ id: 0, title: 'Delete 2 datasets', size: 2, no_undo: true });
    expect(s.datasets).toHaveLength(3);
    const res = await batch('delete', { names: ['gold', 'silver'] });
    expect(res.change_set!.id).toBeGreaterThan(0);
    expect(res.changes.map((c) => [c.name, c.after ?? null, c.change_set])).toEqual([
      ['gold', null, res.change_set!.id], ['silver', null, res.change_set!.id],
    ]);
    expect(s.datasets.map((d) => d.name)).toEqual(['labels.helpful']);
    expect(s.cases.has('gold')).toBe(false);
  });

  it('give many one description: one that has it is unchanged, a labels dataset refuses them all', async () => {
    s.datasets[0].description = 'kept';
    await expect(batch('update', { names: ['silver', 'labels.helpful'], description: 'kept' })).rejects.toMatchObject({ status: 400 });
    expect(s.datasets[1].description).toBeUndefined();
    const res = await batch('update', { names: ['gold', 'silver'], description: 'kept' });
    expect(res.unchanged).toEqual(['dataset gold']);
    expect(res.change_set).toBeNull();
    expect(res.changes.map((c) => c.name)).toEqual(['silver']);
    expect(s.datasets[1].description).toBe('kept');
  });
});
