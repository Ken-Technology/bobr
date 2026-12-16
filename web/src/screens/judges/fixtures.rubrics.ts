// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The rubric drawer's writes in `pnpm demo` and the tests: write or delete one rubric, as the server does, into
// both screens that hold rubrics (this screen's list and the labels screen's record) and into the overviews of the
// judges that grade with it, so every page that reads the rubric reads the new version. A write names the version
// it read (0 for a new rubric); a stale one is refused (409). A dry run writes nothing and its change has id 0. A
// write of the stored spec is no change. A rubric a judge names cannot be deleted, as internal/store/refs.go says.
import type { ApiRequest } from '../../api/client';
import type { ApiObject, Change, WriteResult } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import type { JudgeObject, JudgeOverview, RubricObject, RubricSpec } from './judges';

const ONE = /^\/admin\/v1\/objects\/rubric\/([^/]+)$/;
let lastChange = 7600;
const nameOf = (m: RegExpMatchArray | null) => decodeURIComponent(m![1]);
const refuse = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });

function changeOf(req: ApiRequest, name: string, version: number, before: unknown, after: unknown): Change {
  return {
    id: req.query.get('dry_run') === 'true' ? 0 : ++lastChange, project: 'demo', kind: 'rubric', name, version,
    before: before as never, after: after as never, reason: req.headers['X-Bobr-Reason'] ?? '',
    actor: 'ana@example.com', actor_kind: 'user', created_at: new Date().toISOString(),
  };
}

export function rubricWriteFixtures(s: {
  rubrics: RubricObject[];
  labelRubrics: Record<string, ApiObject>;
  judges: JudgeObject[];
  overviews: Record<string, JudgeOverview>;
}): FixtureRoute[] {
  const at = (name: string) => s.rubrics.findIndex((r) => r.name === name);
  const store = (o: RubricObject) => {
    const i = at(o.name);
    if (i < 0) s.rubrics.push(o);
    else s.rubrics[i] = o;
    s.rubrics.sort((a, b) => (a.name < b.name ? -1 : 1));
    s.labelRubrics[o.name] = o as unknown as ApiObject;
    for (const ov of Object.values(s.overviews)) {
      if (ov.what.rubric !== o.name) continue;
      ov.what.criteria = o.spec.criteria;
      ov.what.rubric_version = o.version;
    }
  };
  // The stored rubric: this screen's, else the labels screen's (a rubric only that screen seeds).
  const stored = (name: string): RubricObject | undefined =>
    s.rubrics[at(name)] ?? (Object.hasOwn(s.labelRubrics, name) ? (s.labelRubrics[name] as unknown as RubricObject) : undefined);
  return [
    {
      method: 'PUT',
      path: ONE,
      reply: (req, m) => {
        const name = nameOf(m);
        const cur = stored(name);
        const body = JSON.parse(req.body ?? '{}') as { spec?: RubricSpec; expected_version?: number };
        if ((cur?.version ?? 0) !== body.expected_version) {
          return refuse(409, 'conflict', `rubric ${name} is at version ${cur?.version ?? 0}, not ${String(body.expected_version)}`);
        }
        if (cur && JSON.stringify(cur.spec) === JSON.stringify(body.spec)) {
          return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: cur } };
        }
        const version = (cur?.version ?? 0) + 1;
        const object: RubricObject = { project: 'demo', kind: 'rubric', name, version, spec: body.spec!, updated_at: new Date().toISOString(), updated_by: 'ana@example.com' };
        const change = changeOf(req, name, version, cur?.spec ?? null, body.spec);
        if (change.id !== 0) store(object);
        return { body: { object: object as unknown as ApiObject, change } satisfies WriteResult };
      },
    },
    {
      method: 'DELETE',
      path: ONE,
      reply: (req, m) => {
        const name = nameOf(m);
        const cur = stored(name);
        if (!cur) return refuse(404, 'not_found', `rubric ${name} not found`);
        if (Number(req.query.get('expected_version')) !== cur.version) {
          return refuse(409, 'conflict', `rubric ${name} is at version ${cur.version}, not ${String(req.query.get('expected_version'))}`);
        }
        const users = s.judges.filter((j) => j.spec.rubric === name).map((j) => `judge ${j.name}`).sort();
        if (users.length) return refuse(409, 'conflict', `rubric ${name} is still used by ${users.join(', ')}`);
        const version = cur.version + 1;
        const change = changeOf(req, name, version, cur.spec, null);
        if (change.id !== 0) {
          if (at(name) >= 0) s.rubrics.splice(at(name), 1);
          delete s.labelRubrics[name];
        }
        return { body: { object: { ...(cur as unknown as ApiObject), version, deleted: true }, change } satisfies WriteResult };
      },
    },
  ];
}
