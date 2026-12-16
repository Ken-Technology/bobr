// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges' writes in `pnpm demo` and the tests: change sets write judges into this screen's own list,
// each write a new version that starts uncalibrated, the rename route renames a judge with the suites that
// name it, and one judge's write and delete (the judge drawer's) answer as the server does: a stale version
// is refused (409), a dry run writes nothing and its change has id 0, a write of the stored spec is no change,
// and a judge a suite names is not deleted. fixtures.ts passes its own arrays in, so this part imports no data.
import type { ApiRequest } from '../../api/client';
import type { ApiObject, Change, ChangeSet, WriteResult } from '../../api/types';
import { registerSetGuard, registerSetKind, sets } from '../../fixtures/changeSets';
import { registerRenamer } from '../../fixtures/renames';
import type { FixtureRoute } from '../../fixtures/transport';
import { NAME } from '../../lib/objects';
import type { CalibrationAnswer, JudgeObject, JudgeSpec } from './judges';

let nextChange = 7200;
const refuse = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });
const now = () => new Date().toISOString();

function change(kind: Change['kind'], name: string, version: number, before: unknown, after: unknown, reason: string, more: Partial<Change> = {}): Change {
  return { id: nextChange++, project: 'demo', kind, name, version, before: before as never, after: after as never, reason,
    actor: 'ana@example.com', actor_kind: 'user', created_at: now(), ...more };
}

type Scorer = { judge?: string };
const scorers = (s: ApiObject) => (s.spec as unknown as { scorers?: Scorer[] }).scorers ?? [];
const ONE = /^\/admin\/v1\/objects\/judge\/([^/]+)$/;
const stale = (name: string, stored: number, asked: unknown) => refuse(409, 'conflict', `judge ${name} is at version ${stored}, not ${String(asked)}`);
// written is a write's answer: the judge as stored (its spec typed as a judge's, not the generic object's) and its change.
const written = (object: JudgeObject & { deleted?: boolean }, c: Change): WriteResult => ({ object: object as unknown as ApiObject, change: c });
// stillUsed is the server's refusal to delete a judge suites name: "judge helpful is still used by suite support-quality".
const stillUsed = (name: string, users: ApiObject[]) => `judge ${name} is still used by ${users.map((s) => `suite ${s.name}`).sort().join(', ')}`;

export function judgeBulkFixtures(judges: JudgeObject[], calibrations: Record<string, CalibrationAnswer>, suites: ApiObject[]): FixtureRoute[] {
  const at = (name: string) => judges.findIndex((j) => j.name === name);
  const sortJudges = () => judges.sort((a, b) => (a.name < b.name ? -1 : 1));
  const usersOf = (name: string) => suites.filter((s) => scorers(s).some((sc) => sc.judge === name));

  // A new version has no calibration yet: the old one moves into history.
  const newVersion = (name: string, version: number) => {
    const old = calibrations[name];
    calibrations[name] = { judge: name, version, status: 'uncalibrated', reason: '', calibration: null,
      history: old ? [...(old.calibration ? [old.calibration] : []), ...(old.history ?? [])] : [] } as CalibrationAnswer;
  };

  registerSetKind('judge', {
    get: (name) => {
      const j = judges[at(name)];
      return j && { version: j.version, spec: j.spec };
    },
    write: (name, spec, meta) => {
      const cur = judges[at(name)];
      const c = change('judge', name, (cur?.version ?? 0) + 1, cur?.spec ?? null, spec, meta.reason,
        { ...(meta.changeSet ? { change_set: meta.changeSet } : {}), ...(meta.revertOf ? { revert_of: meta.revertOf } : {}) });
      if (spec === null) {
        judges.splice(at(name), 1);
        delete calibrations[name];
      } else {
        const next: JudgeObject = { project: 'demo', kind: 'judge', name, version: c.version, spec: spec as JudgeSpec, updated_at: c.created_at, updated_by: 'ana@example.com' };
        if (cur) judges[at(name)] = next;
        else {
          judges.push(next);
          sortJudges();
        }
        newVersion(name, c.version);
      }
      return c;
    },
  });

  // The server refuses to delete a judge a suite still names (internal/store/refs.go), one sentence per judge:
  // "judge helpful is still used by suite support-quality".
  registerSetGuard((plan) => {
    const gone = plan.filter((p) => p.kind === 'judge' && p.after === null).map((p) => p.name).sort();
    const used = gone.flatMap((name) => {
      const who = usersOf(name);
      return who.length ? [stillUsed(name, who)] : [];
    });
    return used.length ? { status: 409, code: 'conflict', message: used.join('; ') } : undefined;
  });

  // POST /admin/v1/objects/judge/{name}/rename: the judge and every suite scorer that names it, in one step. The
  // judge keeps its calibrations under the new name; two or more changes are one change set.
  function rename(req: ApiRequest, from: string) {
    const cur = judges[at(from)];
    if (!cur) return refuse(404, 'not_found', `judge ${from} does not exist`);
    const to = String((JSON.parse(req.body ?? '{}') as { to?: unknown }).to ?? '');
    if (!NAME.test(to)) return refuse(400, 'invalid', `judge name "${to}" must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`);
    if (to === from) return refuse(400, 'invalid', `judge ${from} is already named ${to}`);
    if (at(to) >= 0) return refuse(409, 'conflict', `judge ${to} already exists`);
    const dry = req.query.get('dry_run') === 'true';
    const reason = req.headers['X-Bobr-Reason'] ?? '';
    const rewritten = usersOf(from).map((s) => {
      const spec = s.spec as unknown as { scorers: Scorer[] };
      return { s, spec: { ...spec, scorers: spec.scorers.map((sc) => (sc.judge === from ? { ...sc, judge: to } : sc)) } };
    });
    // A rename set's id is past every id the demo holds: the change-set fixtures count up from 10, the registry's renames from 900.
    const id = rewritten.length > 0 ? (dry ? 0 : Math.max(999, ...sets.keys()) + 1) : undefined;
    const inSet = id === undefined ? {} : { change_set: id };
    const changes = [
      change('judge', to, cur.version + 1, cur.spec, cur.spec, reason, { renamed_from: from, ...inSet }),
      ...rewritten.map((r) => change('suite', r.s.name, r.s.version + 1, r.s.spec, r.spec, reason, inSet)),
    ];
    const set: ChangeSet | null = id === undefined ? null : { id, project: 'demo', title: `Rename judge ${from} to ${to}`, note: reason,
      actor: 'ana@example.com', actor_kind: 'user', size: changes.length, created_at: now() };
    if (dry) return { body: { change_set: set, changes: changes.map((c) => ({ ...c, id: 0 })), warnings: [] } };
    judges[at(from)] = { ...cur, name: to, version: cur.version + 1, updated_at: now() };
    sortJudges();
    if (calibrations[from]) {
      calibrations[to] = { ...calibrations[from], judge: to };
      delete calibrations[from];
    }
    for (const r of rewritten) {
      r.s.spec = r.spec as unknown as ApiObject['spec'];
      r.s.version += 1;
    }
    if (set) sets.set(set.id, { set, changes });
    return { body: { change_set: set, changes, warnings: [] } };
  }

  // PUT /admin/v1/objects/judge/{name}: body { spec, expected_version } (0 for a new judge). Each write is a new
  // version that starts uncalibrated.
  function put(req: ApiRequest, name: string) {
    const stored = judges[at(name)];
    const body = JSON.parse(req.body ?? '{}') as { spec?: JudgeSpec; expected_version?: number };
    if ((stored?.version ?? 0) !== body.expected_version) return stale(name, stored?.version ?? 0, body.expected_version);
    if (stored && JSON.stringify(stored.spec) === JSON.stringify(body.spec)) {
      return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: stored } };
    }
    const version = (stored?.version ?? 0) + 1;
    const c = change('judge', name, version, stored?.spec ?? null, body.spec, req.headers['X-Bobr-Reason'] ?? '');
    const object: JudgeObject = { project: 'demo', kind: 'judge', name, version, spec: body.spec!, updated_at: c.created_at, updated_by: 'ana@example.com' };
    if (req.query.get('dry_run') === 'true') return { body: written(object, { ...c, id: 0 }) };
    if (stored) judges[at(name)] = object;
    else {
      judges.push(object);
      sortJudges();
    }
    newVersion(name, version);
    return { body: written(object, c) };
  }

  // DELETE /admin/v1/objects/judge/{name}?expected_version=: refused for a judge a suite names.
  function remove(req: ApiRequest, name: string) {
    const stored = judges[at(name)];
    if (!stored) return refuse(404, 'not_found', `judge ${name} not found`);
    const asked = req.query.get('expected_version');
    if (Number(asked) !== stored.version) return stale(name, stored.version, asked);
    const users = usersOf(name);
    if (users.length) return refuse(409, 'conflict', stillUsed(name, users));
    const version = stored.version + 1;
    const c = change('judge', name, version, stored.spec, null, req.headers['X-Bobr-Reason'] ?? '');
    const object = { ...stored, version, deleted: true };
    if (req.query.get('dry_run') === 'true') return { body: written(object, { ...c, id: 0 }) };
    judges.splice(at(name), 1);
    delete calibrations[name];
    return { body: written(object, c) };
  }

  registerRenamer('judge', rename);
  return [
    { method: 'POST', path: /^\/admin\/v1\/objects\/judge\/([^/]+)\/rename$/, reply: (req, m) => rename(req, decodeURIComponent(m![1])) },
    { method: 'PUT', path: ONE, reply: (req, m) => put(req, decodeURIComponent(m![1])) },
    { method: 'DELETE', path: ONE, reply: (req, m) => remove(req, decodeURIComponent(m![1])) },
  ];
}
