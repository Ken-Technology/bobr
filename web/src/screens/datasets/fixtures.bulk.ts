// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The datasets list's writes in `pnpm demo` and the tests: DELETE and rename of one dataset, and the batches that
// delete many or give many one description, as the server answers them (internal/store/eval_datasets.go,
// eval_dataset_rename.go, eval_datasets_bulk.go), writing into the stores fixtures.ts passes in: its datasets and
// cases, and the evals fixtures' suites. A rename that rewrites suites is one change set. The demo answers every role
// alike; the real server asks an admin key to delete a labels dataset. Only fixtures mode and tests import this file.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, Change, ChangeSet } from '../../api/types';
import { sets } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { NAME } from '../../lib/objects';

type Dataset = components['schemas']['Dataset'];
type Case = components['schemas']['Case'];

export interface DatasetStores { datasets: Dataset[]; cases: Map<string, Case[]>; suites: ApiObject[] }

let nextChange = 7400;
const refuse = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });
const now = () => new Date().toISOString();
const datasetOf = (o: ApiObject) => (o.spec as unknown as { dataset?: string }).dataset;

export function datasetBulkFixtures(s: DatasetStores): FixtureRoute[] {
  const deleted = new Set<string>(); // names a deleted dataset's history keeps
  const versions = new Map<string, number>();
  const at = (name: string) => s.datasets.findIndex((d) => d.name === name);
  // snapshot is the dataset as its change records it, with its live cases counted.
  const snapshot = (d: Dataset) => {
    const live = s.cases.get(d.name) ?? [];
    const holdout = live.filter((c) => c.split === 'holdout').length;
    return { kind: d.kind, operation: d.operation, rubric: d.rubric, description: d.description, cases: live.length, dev: live.length - holdout, holdout };
  };
  const change = (kind: Change['kind'], name: string, version: number, before: unknown, after: unknown, reason: string, more: Partial<Change> = {}): Change => ({
    id: nextChange++, project: 'demo', kind, name, version, before: before as Change['before'], after: after as Change['after'], reason,
    actor: 'ana@example.com', actor_kind: 'user', created_at: now(), ...more,
  });

  function remove(req: ApiRequest, name: string) {
    const i = at(name);
    if (i < 0) return refuse(404, 'not_found', `dataset ${name} not found`);
    const version = (versions.get(name) ?? 1) + 1;
    const c = change('dataset', name, version, snapshot(s.datasets[i]), null, req.headers['X-Bobr-Reason'] ?? '');
    if (req.query.get('dry_run') === 'true') return { body: { change: { ...c, id: 0 } } };
    s.datasets.splice(i, 1);
    s.cases.delete(name);
    deleted.add(name);
    versions.set(name, version);
    return { body: { change: c } };
  }

  // rename refuses as the server does, in its order: the new name, then the dataset, then a name taken.
  function rename(req: ApiRequest, from: string) {
    const to = String((JSON.parse(req.body ?? '{}') as { to?: unknown }).to ?? '');
    if (!NAME.test(to)) return refuse(400, 'invalid', `dataset name ${JSON.stringify(to)} must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`);
    if (to === from) return refuse(400, 'invalid', `dataset ${from} is already named ${to}`);
    const d = s.datasets[at(from)];
    if (!d) return refuse(404, 'not_found', `dataset ${from} does not exist`);
    if (d.kind === 'labels') return refuse(400, 'invalid', `dataset ${from} holds the labelled examples of rubric ${d.rubric} and keeps its name`);
    if (to.startsWith('labels.')) return refuse(400, 'invalid', "dataset names starting with labels. are kept for rubrics' labelled examples");
    if (deleted.has(to)) return refuse(409, 'conflict', `dataset ${to} was deleted, and its history keeps the name; pick another name`);
    if (at(to) >= 0) return refuse(409, 'conflict', `dataset ${to} already exists`);

    const dry = req.query.get('dry_run') === 'true';
    const reason = req.headers['X-Bobr-Reason'] ?? '';
    const users = s.suites.filter((o) => datasetOf(o) === from);
    // Above the ids the change-set route counts up from, so the two never meet.
    const id = users.length === 0 ? undefined : dry ? 0 : Math.max(999, ...sets.keys()) + 1;
    const inSet = id === undefined ? {} : { change_set: id };
    const version = (versions.get(from) ?? 1) + 1;
    const snap = snapshot(d);
    const changes = [
      change('dataset', to, version, snap, snap, reason, { renamed_from: from, ...inSet }),
      ...users.map((u) => change('suite', u.name, u.version + 1, u.spec, { ...(u.spec as object), dataset: to }, reason, inSet)),
    ];
    const set: ChangeSet | null = id === undefined ? null : {
      id, project: 'demo', title: `Rename dataset ${from} to ${to}`, note: reason, actor: 'ana@example.com', actor_kind: 'user', size: changes.length, created_at: now(),
    };
    if (dry) return { body: { change_set: set, changes: changes.map((c) => ({ ...c, id: 0 })), warnings: [] } };

    s.datasets[at(from)] = { ...d, name: to };
    s.cases.set(to, s.cases.get(from) ?? []);
    s.cases.delete(from);
    versions.set(to, version);
    for (const u of users) {
      u.spec = { ...(u.spec as object), dataset: to } as unknown as ApiObject['spec'];
      u.version += 1;
      u.updated_at = now();
    }
    if (set) sets.set(set.id, { set, changes });
    return { body: { change_set: set, changes, warnings: [] } };
  }

  // batch answers POST /admin/v1/eval/datasets/delete and /update as the server does: it checks every name first, so
  // one refused name writes nothing; then one change per dataset that changes, and a set for two or more, which no
  // undo reverts.
  function batch(req: ApiRequest, route: 'delete' | 'update') {
    const body = JSON.parse(req.body ?? '{}') as { names?: string[]; description?: string };
    const names = body.names ?? [];
    if (route === 'update' && typeof body.description !== 'string') return refuse(400, 'invalid', 'description is required; an empty one clears it');
    if (names.length === 0 || names.length > 1000) return refuse(400, 'invalid', 'names must name 1 to 1000 datasets');
    const twice = names.find((n, i) => names.indexOf(n) !== i);
    if (twice) return refuse(400, 'invalid', `dataset ${twice} is named twice`);
    for (const n of names) {
      const d = s.datasets[at(n)];
      if (!d) return refuse(404, 'not_found', `dataset ${n} not found`);
      if (route === 'update' && d.kind === 'labels') return refuse(400, 'invalid', `dataset ${n} is written only by the label queue and label import`);
    }
    const dry = req.query.get('dry_run') === 'true';
    const reason = req.headers['X-Bobr-Reason'] ?? '';
    const description = body.description || undefined;
    const changes: Change[] = [];
    const unchanged: string[] = [];
    for (const n of names) {
      const d = s.datasets[at(n)];
      const before = snapshot(d);
      const version = (versions.get(n) ?? 1) + 1;
      if (route === 'delete') changes.push(change('dataset', n, version, before, null, reason));
      else if (d.description === description) unchanged.push(`dataset ${n}`);
      else changes.push(change('dataset', n, version, before, { ...before, description }, reason));
    }
    const k = changes.length;
    // Above the ids the change-set route counts up from, so the two never meet.
    const id = k < 2 ? undefined : dry ? 0 : Math.max(999, ...sets.keys()) + 1;
    const set: ChangeSet | null = id === undefined ? null : {
      id, project: 'demo', title: route === 'delete' ? `Delete ${k} datasets` : `${description ? 'Set' : 'Clear'} the description of ${k} datasets`,
      note: reason, actor: 'ana@example.com', actor_kind: 'user', size: k, created_at: now(), no_undo: true,
    };
    if (dry) return { body: { change_set: set, changes: changes.map((c) => ({ ...c, id: 0 })), unchanged } };
    for (const c of changes) {
      if (set) c.change_set = set.id;
      versions.set(c.name, c.version);
      const i = at(c.name);
      if (route === 'delete') {
        s.datasets.splice(i, 1);
        s.cases.delete(c.name);
        deleted.add(c.name);
      } else {
        s.datasets[i] = { ...s.datasets[i], description };
      }
    }
    if (set) sets.set(set.id, { set, changes });
    return { body: { change_set: set, changes, unchanged } };
  }

  const nameOf = (m: RegExpMatchArray | null) => decodeURIComponent(m![1]);
  return [
    { method: 'DELETE', path: /^\/admin\/v1\/eval\/datasets\/([^/]+)$/, reply: (req, m) => remove(req, nameOf(m)) },
    { method: 'POST', path: /^\/admin\/v1\/eval\/datasets\/([^/]+)\/rename$/, reply: (req, m) => rename(req, nameOf(m)) },
    { method: 'POST', path: '/admin/v1/eval/datasets/delete', reply: (req) => batch(req, 'delete') },
    { method: 'POST', path: '/admin/v1/eval/datasets/update', reply: (req) => batch(req, 'update') },
  ];
}
