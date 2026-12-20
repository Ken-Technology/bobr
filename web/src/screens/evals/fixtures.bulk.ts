// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Suites tab's bulk writes in `pnpm demo` and the tests: change sets write suites into the evals fixtures' own
// suite list, and the rename route renames a suite with its runs, as the server does (internal/api/rename.go).
// fixtures.ts passes its own suite list and runs in, so this part imports no data. Only fixtures mode and tests
// import this file.
import type { ApiRequest } from '../../api/client';
import type { Change } from '../../api/types';
import { registerSetKind } from '../../fixtures/changeSets';
import { registerRenamer } from '../../fixtures/renames';
import type { FixtureRoute } from '../../fixtures/transport';
import { NAME } from '../../lib/objects';
import type { EvalRun, RegistryObject } from './evals';

const ACTOR = 'ana@example.com';
let nextChange = 7000;
const refuse = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });

function change(name: string, version: number, before: unknown, after: unknown, reason: string, more: Partial<Change> = {}): Change {
  return {
    id: nextChange++, project: 'demo', kind: 'suite', name, version, before: before as never, after: after as never, reason,
    actor: ACTOR, actor_kind: 'user', created_at: new Date().toISOString(), ...more,
  };
}

// suiteBulkFixtures registers kind suite with the change-set fixtures, writing into suites in place (replace an
// element, splice one out), and answers POST /admin/v1/objects/suite/{name}/rename.
export function suiteBulkFixtures(suites: RegistryObject[], runs: Record<string, EvalRun>): FixtureRoute[] {
  const at = (name: string) => suites.findIndex((s) => s.name === name);
  const put = (name: string, version: number, spec: unknown, when: string) => {
    const next: RegistryObject = { project: 'demo', kind: 'suite', name, version, spec: spec as RegistryObject['spec'], updated_at: when, updated_by: ACTOR };
    const i = at(name);
    if (i >= 0) suites[i] = next;
    else {
      suites.push(next);
      suites.sort((a, b) => (a.name < b.name ? -1 : 1));
    }
  };

  registerSetKind('suite', {
    get: (name) => {
      const s = suites[at(name)];
      return s && { version: s.version, spec: s.spec };
    },
    write: (name, spec, meta) => {
      const cur = suites[at(name)];
      const c = change(name, (cur?.version ?? 0) + 1, cur?.spec ?? null, spec, meta.reason, {
        ...(meta.changeSet ? { change_set: meta.changeSet } : {}),
        ...(meta.revertOf ? { revert_of: meta.revertOf } : {}),
      });
      if (spec === null) suites.splice(at(name), 1);
      else put(name, c.version, spec, c.created_at);
      return c;
    },
  });

  // A suite renames alone (nothing names one), and its runs follow it. A dry run writes nothing and its change has id 0.
  function rename(req: ApiRequest, from: string) {
    const cur = suites[at(from)];
    const to = String((JSON.parse(req.body ?? '{}') as { to?: unknown }).to ?? '');
    if (!to) return refuse(400, 'invalid', "to is required: the object's new name");
    if (!NAME.test(to)) return refuse(400, 'invalid', `suite name "${to}" must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`);
    if (to === from) return refuse(400, 'invalid', `suite ${from} is already named ${to}`);
    if (!cur) return refuse(404, 'not_found', `suite ${from} does not exist`);
    if (at(to) >= 0) return refuse(409, 'conflict', `suite ${to} already exists`);
    const reason = req.headers['X-Bobr-Reason'] ?? '';
    const dry = req.query.get('dry_run') === 'true';
    const c = { ...change(to, cur.version + 1, cur.spec, cur.spec, reason, { renamed_from: from }), ...(dry ? { id: 0 } : {}) };
    if (!dry) {
      suites.splice(at(from), 1);
      put(to, c.version, cur.spec, c.created_at);
      for (const r of Object.values(runs)) if (r.suite === from) r.suite = to;
    }
    return { body: { change_set: null, changes: [c], warnings: [] } };
  }

  registerRenamer('suite', rename);
  return [{ method: 'POST', path: /^\/admin\/v1\/objects\/suite\/([^/]+)\/rename$/, reply: (req, m) => rename(req, decodeURIComponent(m![1])) }];
}
