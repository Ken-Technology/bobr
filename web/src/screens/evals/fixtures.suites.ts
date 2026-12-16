// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The routes of the suite editor, answered before the screen's other routes: read, write and delete one suite
// of suiteObjects, as the server does. A write or a delete names the version it read (0 for a new suite), and
// a stale one is refused (409). A dry run writes nothing and its change has id 0. A write of the stored spec
// is no change. The note is optional.
import type { ApiRequest } from '../../api/client';
import type { Change, WriteResult } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import type { RegistryObject } from './evals';
import { notFound, suiteObjects } from './fixtures.data';

const ONE = /^\/admin\/v1\/objects\/suite\/([^/]+)$/;
let lastChange = 9000;

const nameOf = (m: RegExpMatchArray | null) => decodeURIComponent(m![1]);
const indexOf = (name: string) => suiteObjects.findIndex((o) => o.name === name);
const conflict = (name: string, stored: number, asked: unknown) =>
  ({ status: 409, body: { error: { code: 'conflict', message: `suite ${name} is at version ${stored}, not ${String(asked)}` } } });

// changeOf is the change a write or a delete makes at version; a dry run's has id 0 and is kept nowhere.
function changeOf(req: ApiRequest, name: string, version: number, before: unknown, after: unknown): Change {
  return {
    id: req.query.get('dry_run') === 'true' ? 0 : ++lastChange, project: 'demo', kind: 'suite', name, version,
    before: before as never, after: after as never, reason: req.headers['X-Bobr-Reason'] ?? '',
    actor: 'ana@example.com', actor_kind: 'user', created_at: new Date().toISOString(),
  };
}

export const suiteFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: ONE,
    reply: (_req, m) => {
      const o = suiteObjects[indexOf(nameOf(m))];
      return o ? { body: o } : notFound(`suite ${nameOf(m)}`);
    },
  },
  {
    method: 'PUT',
    path: ONE,
    reply: (req, m) => {
      const name = nameOf(m);
      const i = indexOf(name);
      const stored = i < 0 ? undefined : suiteObjects[i];
      const body = JSON.parse(req.body ?? '{}') as { spec?: RegistryObject['spec']; expected_version?: number };
      if ((stored?.version ?? 0) !== body.expected_version) return conflict(name, stored?.version ?? 0, body.expected_version);
      if (stored && JSON.stringify(stored.spec) === JSON.stringify(body.spec)) {
        return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: stored } };
      }
      const version = (stored?.version ?? 0) + 1;
      const object: RegistryObject = {
        project: 'demo', kind: 'suite', name, version, spec: body.spec!, updated_at: new Date().toISOString(), updated_by: 'ana@example.com',
      };
      const change = changeOf(req, name, version, stored?.spec ?? null, body.spec);
      if (change.id !== 0) {
        if (i < 0) suiteObjects.push(object);
        else suiteObjects[i] = object;
        suiteObjects.sort((a, b) => (a.name < b.name ? -1 : 1));
      }
      return { body: { object, change } satisfies WriteResult };
    },
  },
  {
    method: 'DELETE',
    path: ONE,
    reply: (req, m) => {
      const name = nameOf(m);
      const i = indexOf(name);
      if (i < 0) return notFound(`suite ${name}`);
      const stored = suiteObjects[i];
      if (Number(req.query.get('expected_version')) !== stored.version) return conflict(name, stored.version, req.query.get('expected_version'));
      const version = stored.version + 1;
      const change = changeOf(req, name, version, stored.spec, null);
      if (change.id !== 0) suiteObjects.splice(i, 1);
      return { body: { object: { ...stored, version, deleted: true }, change } satisfies WriteResult };
    },
  },
];
