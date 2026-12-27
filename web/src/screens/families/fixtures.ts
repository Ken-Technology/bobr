// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Fixtures for the families screens, in `pnpm demo` and the tests: a family that follows the
// catalog with two moves (one reverted) and a newer member waiting, and a locked family with no
// move. Both run large-1, the registry fixtures' model that is acme/swift-3; swift moved to it from
// swift-2, acme/swift-2, which retires. Every name is invented. A test builds its own copy with
// familyData() and familyRoutes(), and puts a route of its own first to change one answer.
import type { ApiRequest } from '../../api/client';
import type { Change } from '../../api/types';
import { registerSetKind } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import type { ApiObject, CheckResult, Estimate, FamilySpec, FamilyStatus, Move, Notice } from './types';

const NAME = '([a-z0-9][a-z0-9._-]*)';
const PERSON = 'ana@example.com';

// familyObject is a family object as the registry answers it.
export function familyObject(name: string, spec: FamilySpec, version = 1): ApiObject {
  return {
    project: 'demo', kind: 'family', name, version, spec: spec as unknown as ApiObject['spec'],
    updated_at: '2026-11-20T15:10:00Z', updated_by: PERSON,
  };
}

// estimate is a prediction of the monthly change from 20 calls over a day; null is unknown.
export function estimate(delta: number | null, from = 'swift-2', to = 'large-1'): Estimate {
  return {
    from, to, delta_monthly_usd: delta, delta_percent: delta === null ? null : 50,
    old_monthly_usd: 0.0384, new_monthly_usd: delta === null ? 0.0384 : 0.0384 + delta,
    calls: 20, days: 1, operations: 1, tenant_calls: 0, basis: '20 calls over 1 day on 1 operation',
  };
}

// move is a move of swift from swift-2 to large-1, with over on top.
export function move(over: Partial<Move> & Pick<Move, 'id' | 'created_at'>): Move {
  return {
    project: 'demo', family: 'swift', change_id: 30 + over.id, from_model: 'swift-2', to_model: 'large-1',
    to_catalog: 'acme/swift-3', trigger: 'catalog', template_route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-swift-2' }] }],
    predicted: estimate(0.0192), measured: null, measured_at: null, evals: [], status: 'moved', ...over,
  };
}

// notice is a notice that went to no channel.
export function notice(id: number, type: string, subject: string, created_at: string, text: string): Notice {
  return { id, project: 'demo', type, subject, text, created_at, delivery: 'off' };
}

// The texts of swift's notices.
export const MOVED_TEXT = `swift moved from swift-2 to large-1 (acme/swift-3, released 2026-11-20).
Served by fake-a since 2026-11-20 14:05 UTC. fake-b does not serve it yet; it joins the route when it does.
Price per million tokens on fake-a: input $2 -> $3, output $8 -> $12.
Expected monthly change: +$0.0192 (+50%), from 20 calls over 1 day on 1 operation, assuming the same tokens per call.
Moved: support.reply. Pinned, not moved: support.classify (swift-2).
Eval: support.reply has no test set.
Undo: bobr family revert swift --note "<why>"`;

export const MANUAL_TEXT = `swift moved from swift-2 to large-1 (acme/swift-3, released 2026-11-20).
Served by fake-a since 2026-11-20 14:05 UTC, fake-b since 2026-11-20 15:02 UTC.
Price per million tokens on fake-a: input $2 -> $3, output $8 -> $12.
Price per million tokens on fake-b: input $2 -> $3, output $8 -> $12.
Expected monthly change: +$0.0192 (+50%), from 20 calls over 1 day on 1 operation, assuming the same tokens per call.
Moved: support.reply. Pinned, not moved: support.classify (swift-2).
Eval: support.reply has no test set.
Undo: bobr family revert swift --note "<why>"`;

export const REVERTED_TEXT = 'swift moved back from large-1 to swift-2.';
export const WAITING_TEXT = "swift waits for acme/swift-3: no vendor in swift-2's route serves it.";
export const MEASURED_TEXT = `swift on large-1 for 7 days: predicted +$0.0192 a month, measured +$0.0210 a month.
From 140 calls on 1 operation.`;
export const PRICE_TEXT = 'The price of large-1 on fake-a changed: input $3 -> $2.50.';
export const OTHER_TEXT = 'other moved from tiny-1 to tiny-2 (acme/tiny-2).';

// FamilyData is everything the routes answer from; the writes change it.
export interface FamilyData {
  objects: ApiObject[];
  statuses: Record<string, FamilyStatus>;
  moves: Record<string, Move[]>; // newest first
  notices: Notice[]; // newest first, ids falling
}

// familyData is a fresh copy of the families' data.
export function familyData(): FamilyData {
  return {
    objects: [
      familyObject('swift', { catalog_family: 'acme/swift', current: 'large-1', follow: 'latest' }, 4),
      familyObject('locked-swift', { catalog_family: 'acme/swift', current: 'large-1', follow: '', locked: true }, 1),
    ],
    statuses: {
      swift: {
        name: 'swift', catalog_family: 'acme/swift', follow: 'latest', current: 'large-1', newest_served: 'acme/swift-3',
        waiting: { model: 'acme/swift-4', reason: 'acme/swift-4 lacks tools, which large-1 has' }, skipped: [],
      },
      'locked-swift': {
        name: 'locked-swift', catalog_family: 'acme/swift', follow: '', current: 'large-1', newest_served: 'acme/swift-3',
        waiting: null, skipped: [],
      },
    },
    moves: {
      swift: [
        move({
          id: 3, trigger: 'person', created_at: '2026-11-20T15:10:00Z',
          measured: { delta_monthly_usd: 0.021 }, measured_at: '2026-11-27T15:10:00Z',
        }),
        move({ id: 2, status: 'reverted', created_at: '2026-11-20T14:05:00Z' }),
      ],
      'locked-swift': [],
    },
    notices: [
      notice(108, 'family.measured', 'family:swift', '2026-11-27T15:10:00Z', MEASURED_TEXT),
      notice(107, 'price.changed', 'model:large-1', '2026-11-24T09:00:00Z', PRICE_TEXT),
      notice(106, 'family.moved', 'family:other', '2026-11-23T16:00:00Z', OTHER_TEXT),
      notice(105, 'family.moved', 'family:swift', '2026-11-20T15:10:02Z', MANUAL_TEXT),
      notice(104, 'family.reverted', 'family:swift', '2026-11-20T15:00:00Z', REVERTED_TEXT),
      notice(103, 'family.moved', 'family:swift', '2026-11-20T14:05:02Z', MOVED_TEXT),
      notice(102, 'family.waiting', 'family:swift:acme/swift-3', '2026-11-20T09:30:00Z', WAITING_TEXT),
    ],
  };
}

const error = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });
const unknown = (name: string) => error(404, 'not_found', `family ${name} does not exist`);

// LEVEL_WARNINGS are the demo's stand-in for the store's thinking check of a family move, by the model
// it moves to: support.reply follows swift at medium, and small-1 has no thinking control.
const LEVEL_WARNINGS: Record<string, CheckResult[]> = {
  'small-1': [{
    name: 'thinking_level', ok: false, advisory: true,
    message: 'operation support.reply asks for thinking medium, but family swift (now model small-1) has no thinking control: no level is sent',
  }],
};

// write changes the family object name to spec and answers what the server does. A dry run
// writes nothing and answers the unsaved change, id 0.
function write(data: FamilyData, name: string, spec: FamilySpec, reason: string, dry = false) {
  const i = data.objects.findIndex((o) => o.name === name);
  const before = data.objects[i];
  const object = familyObject(name, spec, before.version + 1);
  if (!dry) {
    data.objects[i] = object;
    const status = data.statuses[name];
    if (status) data.statuses[name] = { ...status, current: spec.current, follow: spec.follow ?? '' };
  }
  const change = {
    id: dry ? 0 : 90 + object.version, project: 'demo', kind: 'family', name, version: object.version, before: before.spec, after: object.spec,
    reason, actor: PERSON, actor_kind: 'user', created_at: new Date().toISOString(),
  };
  return { object, change };
}

// create adds the family object name at version 1, with a status that waits for nothing and no moves, as the server's
// first write does. A dry run stores nothing and answers the change it would make, id 0.
function create(data: FamilyData, name: string, spec: FamilySpec, reason: string, dry: boolean) {
  const object = familyObject(name, spec, 1);
  if (!dry) {
    data.objects.push(object);
    data.objects.sort((a, b) => (a.name < b.name ? -1 : 1));
    data.statuses[name] = {
      name, catalog_family: spec.catalog_family, follow: spec.follow ?? '', current: spec.current, newest_served: '', waiting: null, skipped: [],
    };
    data.moves[name] = [];
  }
  const change = {
    id: dry ? 0 : 90 + data.objects.length, project: 'demo', kind: 'family', name, version: 1, before: null, after: object.spec,
    reason, actor: PERSON, actor_kind: 'user', created_at: new Date().toISOString(),
  };
  return { object, change };
}

// addNotice puts a notice about the family name first.
function addNotice(data: FamilyData, type: string, name: string, text: string): Notice {
  const n = notice(Math.max(0, ...data.notices.map((x) => x.id)) + 1, type, `family:${name}`, new Date().toISOString(), text);
  data.notices.unshift(n);
  return n;
}

// familyRoutes answers the families' routes from data. Each write request also goes into writes.
export function familyRoutes(data: FamilyData = familyData(), writes: ApiRequest[] = []): FixtureRoute[] {
  const find = (name: string) => data.objects.find((o) => o.name === name);
  const specOf = (o: ApiObject) => o.spec as unknown as FamilySpec;
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/family$/, reply: () => ({ body: data.objects }) },
    {
      method: 'GET',
      path: new RegExp(`^/admin/v1/objects/family/${NAME}$`),
      reply: (_req, m) => {
        const o = find(m![1]);
        return o ? { body: o } : unknown(m![1]);
      },
    },
    {
      method: 'PUT',
      path: new RegExp(`^/admin/v1/objects/family/${NAME}$`),
      reply: (req, m) => {
        writes.push(req);
        const name = m![1];
        const body = JSON.parse(req.body ?? '{}') as { spec: FamilySpec; expected_version: number };
        const dry = req.query.get('dry_run') === 'true';
        const reason = req.headers['X-Bobr-Reason'] ?? '';
        const o = find(name);
        if (!o) return body.expected_version === 0 ? { body: create(data, name, body.spec, reason, dry) } : unknown(name);
        if (body.expected_version !== o.version) return error(409, 'conflict', `family ${name} is at version ${o.version}, not ${body.expected_version}`);
        if (JSON.stringify(body.spec) === JSON.stringify(o.spec)) {
          return { body: { changed: false, object: o, error: { code: 'no_change', message: 'the spec is the same' } } };
        }
        return { body: write(data, name, body.spec, reason, dry) };
      },
    },
    {
      // A delete takes the family, its status and its moves away, as the server's does. It names the version it
      // deletes: another one is a change made meanwhile, and is refused.
      method: 'DELETE',
      path: new RegExp(`^/admin/v1/objects/family/${NAME}$`),
      reply: (req, m) => {
        writes.push(req);
        const name = m![1];
        const o = find(name);
        if (!o) return unknown(name);
        const expected = req.query.get('expected_version');
        if (expected !== null && Number(expected) !== o.version) return error(409, 'conflict', `family ${name} is at version ${o.version}, not ${expected}`);
        const change = {
          id: 190 + o.version, project: 'demo', kind: 'family', name, version: o.version + 1, before: o.spec, after: null,
          reason: req.headers['X-Bobr-Reason'] ?? '', actor: PERSON, actor_kind: 'user', created_at: new Date().toISOString(),
        };
        if (req.query.get('dry_run') !== 'true') {
          data.objects.splice(data.objects.indexOf(o), 1);
          delete data.statuses[name];
          delete data.moves[name];
        }
        return { body: { object: null, change } };
      },
    },
    {
      method: 'GET',
      path: new RegExp(`^/admin/v1/families/${NAME}/status$`),
      reply: (_req, m) => (data.statuses[m![1]] ? { body: data.statuses[m![1]] } : unknown(m![1])),
    },
    {
      method: 'GET',
      path: new RegExp(`^/admin/v1/families/${NAME}/moves$`),
      reply: (_req, m) => (find(m![1]) ? { body: { moves: data.moves[m![1]] ?? [] } } : unknown(m![1])),
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/notices$/,
      reply: (req) => {
        const limit = Number(req.query.get('limit') ?? 50);
        const cursor = Number(req.query.get('cursor') ?? 0);
        const page = data.notices.filter((n) => !cursor || n.id < cursor).slice(0, limit);
        return { body: { notices: page, next_cursor: page.length === limit ? String(page[page.length - 1].id) : '' } };
      },
    },
    {
      method: 'POST',
      path: new RegExp(`^/admin/v1/families/${NAME}/move$`),
      reply: (req, m) => {
        writes.push(req);
        const name = m![1];
        const o = find(name);
        if (!o) return unknown(name);
        const to = String((JSON.parse(req.body ?? '{}') as { to?: unknown }).to ?? '');
        const dry = req.query.get('dry_run') === 'true';
        const spec = specOf(o);
        const model = to.includes('/') ? to.slice(to.indexOf('/') + 1) : to;
        const { change } = write(data, name, { ...spec, current: model }, req.headers['X-Bobr-Reason'] ?? '', dry);
        const list = data.moves[name] ?? [];
        const made = move({
          id: dry ? 0 : Math.max(0, ...Object.values(data.moves).flat().map((x) => x.id)) + 1, family: name, change_id: change.id,
          from_model: spec.current, to_model: model, to_catalog: to.includes('/') ? to : `${spec.catalog_family.split('/')[0]}/${model}`,
          trigger: 'person', predicted: estimate(null, spec.current, model), created_at: change.created_at,
        });
        const warnings = LEVEL_WARNINGS[model] ?? [];
        if (dry) return { body: { move: made, change, notice: null, would_hold: [], warnings } };
        data.moves[name] = [made, ...list];
        const n = addNotice(data, 'family.moved', name, `${name} moved from ${spec.current} to ${model} (${made.to_catalog}).`);
        return { body: { move: made, change, notice: n, would_hold: [], warnings } };
      },
    },
    {
      method: 'POST',
      path: new RegExp(`^/admin/v1/families/${NAME}/revert$`),
      reply: (req, m) => {
        writes.push(req);
        const name = m![1];
        const o = find(name);
        if (!o) return unknown(name);
        const last = data.moves[name]?.[0];
        if (!last || last.status !== 'moved') return error(409, 'conflict', `family ${name} has no move to revert`);
        const expected = (JSON.parse(req.body ?? '{}') as { expected_move?: number }).expected_move;
        if (expected !== undefined && expected !== last.id) {
          return error(409, 'conflict', `family ${name}'s last move to revert is move ${last.id}, not move ${expected}; read its moves again`);
        }
        const dry = req.query.get('dry_run') === 'true';
        const { change } = write(data, name, { ...specOf(o), current: last.from_model }, req.headers['X-Bobr-Reason'] ?? '', dry);
        const warnings = LEVEL_WARNINGS[last.from_model] ?? [];
        if (dry) return { body: { move: last, change, notice: null, would_hold: [], warnings } };
        const reverted: Move = { ...last, status: 'reverted' };
        data.moves[name] = [reverted, ...data.moves[name].slice(1)];
        const n = addNotice(data, 'family.reverted', name, `${name} moved back from ${last.to_model} to ${last.from_model}.`);
        return { body: { move: reverted, change, notice: n, would_hold: [], warnings } };
      },
    },
  ];
}

// demoFamilies is the demo's own family data; a change set (a replace that moves a family's current model) writes
// it through the store below, so the families' pages show the write.
const demoFamilies = familyData();
export const fixtures: FixtureRoute[] = familyRoutes(demoFamilies);
registerSetKind('family', {
  get: (name) => {
    const o = demoFamilies.objects.find((x) => x.name === name);
    return o && { version: o.version, spec: o.spec };
  },
  write: (name, spec, meta) => {
    const i = demoFamilies.objects.findIndex((x) => x.name === name);
    if (spec === null) {
      const gone = demoFamilies.objects.splice(i, 1)[0];
      return { id: 900 + gone.version, project: 'demo', kind: 'family', name, version: gone.version + 1, before: gone.spec, after: null,
        reason: meta.reason, actor: PERSON, actor_kind: 'user', created_at: new Date().toISOString(),
        ...(meta.changeSet ? { change_set: meta.changeSet } : {}) } as Change;
    }
    if (i < 0) demoFamilies.objects.push(familyObject(name, spec as FamilySpec, 0));
    const { change } = write(demoFamilies, name, spec as FamilySpec, meta.reason);
    return { ...change, ...(meta.changeSet ? { change_set: meta.changeSet } : {}), ...(meta.revertOf ? { revert_of: meta.revertOf } : {}) } as Change;
  },
});
