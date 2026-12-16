// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's POST /admin/v1/renames, as the server answers it (internal/api/rename_many.go): the list's own refusals
// first, in the server's words; then every rename's dry run through the fixture that renames that kind one at a time,
// which each screen registers (registerRenamer), the first refusal answered for the whole list; then, on a real
// write, each rename, their sets folded into one titled as the server titles it, so History shows one entry with one
// Undo. One difference from the server: an object two renames rewrite gets a change from each. Only fixtures mode
// and tests import this file.
import type { ApiRequest } from '../api/client';
import type { Change, ChangeSet } from '../api/types';
import { sets } from './changeSets';
import type { FixtureReply, FixtureRoute } from './transport';

// A Renamer answers POST /admin/v1/objects/{kind}/{name}/rename for the object called name, as the screen's own
// fixture does.
export type Renamer = (req: ApiRequest, name: string) => FixtureReply | Promise<FixtureReply>;
const renamers = new Map<string, Renamer>();

// registerRenamer lets POST /admin/v1/renames rename kind through the fixture that answers its one-at-a-time rename.
// A later renamer for the same kind replaces it.
export function registerRenamer(kind: string, r: Renamer): void {
  renamers.set(kind, r);
}

const MAX = 200;
const invalid = (message: string): FixtureReply => ({ status: 400, body: { error: { code: 'invalid', message } } });
// plural is a kind as plural words, as the server's KindPlural: "rate_limit" "rate limits".
const plural = (kind: string) => `${kind.replace(/_/g, ' ')}s`;
const failed = (r: FixtureReply) => (r.status ?? 200) >= 400;
type Pair = { from: string; to: string };
type Answer = { change_set?: ChangeSet | null; changes: Change[] };

async function renameMany(req: ApiRequest): Promise<FixtureReply> {
  const { kind = '', renames = [] } = JSON.parse(req.body || '{}') as { kind?: string; renames?: Pair[] };
  if (!kind) return invalid('kind is required: the kind of every object renamed');
  const one = renamers.get(kind);
  if (!one) return invalid(`${/^[aeiou]/.test(kind) ? 'an' : 'a'} ${kind.replace(/_/g, ' ')} cannot be renamed yet`);
  if (!renames.length) return invalid('renames is required: one or more {from, to} pairs');
  if (renames.length > MAX) return invalid(`renames holds ${renames.length} pairs; rename at most ${MAX} at once`);
  const froms = new Set<string>();
  for (const p of renames) {
    if (froms.has(p.from)) return invalid(`${kind} ${p.from} is renamed twice`);
    froms.add(p.from);
  }
  const tos = new Map<string, string>();
  // A pair's own refusal comes after these, from the one-at-a-time fixture. The server checks a pair's name in this
  // loop, so a list that breaks both rules may get the other refusal first there.
  for (const p of renames) {
    const other = tos.get(p.to);
    if (other !== undefined) return invalid(`${kind} ${other} and ${kind} ${p.from} would both be named ${p.to}`);
    tos.set(p.to, p.from);
    if (froms.has(p.to)) return invalid(`${kind} ${p.from} would be named ${p.to}, which another rename moves away: rename in two steps`);
  }
  const sub = (p: Pair, dryRun: boolean): ApiRequest => ({
    ...req, path: `/admin/v1/objects/${kind}/${encodeURIComponent(p.from)}/rename`, body: JSON.stringify({ to: p.to }),
    query: new URLSearchParams(dryRun ? { dry_run: 'true' } : {}),
  });
  // Every rename's dry run first: one refused refuses the list, and nothing is written.
  for (const p of renames) {
    const r = await one(sub(p, true), p.from);
    if (!failed(r)) continue;
    if (r.status === 400) {
      const message = (r.body as { error: { message: string } }).error.message;
      return invalid(`renaming ${kind} ${p.from} to ${JSON.stringify(p.to)}: ${message}`);
    }
    return r;
  }
  const dryRun = req.query.get('dry_run') === 'true';
  if (renames.length === 1) return one(sub(renames[0], dryRun), renames[0].from);
  const answers: Answer[] = [];
  for (const p of renames) {
    const r = await one(sub(p, dryRun), p.from);
    if (failed(r)) return r;
    answers.push(r.body as Answer);
  }
  // The renames first, in the order asked, then every other change by kind and name.
  const rest = answers.flatMap((a) => a.changes.slice(1))
    .sort((x, y) => (x.kind !== y.kind ? (x.kind < y.kind ? -1 : 1) : x.name < y.name ? -1 : x.name > y.name ? 1 : 0));
  const changes = [...answers.map((a) => a.changes[0]), ...rest];
  const title = `Rename ${renames.length} ${plural(kind)}`;
  const set = (id: number): ChangeSet => ({
    id, project: 'demo', title, note: req.headers['X-Bobr-Reason'] ?? '',
    actor: 'ana@example.com', actor_kind: 'user', size: changes.length, created_at: new Date().toISOString(),
  });
  if (dryRun) return { body: { change_set: set(0), changes, warnings: [] } };
  // Each rename's own set gives way to the one set; its id is past every set the demo holds.
  for (const a of answers) if (a.change_set) sets.delete(a.change_set.id);
  const id = Math.max(949, ...sets.keys()) + 1;
  // The changes are the objects each kind's history holds, so History links each of them to this set.
  for (const c of changes) c.change_set = id;
  sets.set(id, { set: set(id), changes });
  return { body: { change_set: set(id), changes, warnings: [] } };
}

export const renameFixtures: FixtureRoute[] = [{ method: 'POST', path: '/admin/v1/renames', reply: (req) => renameMany(req) }];
