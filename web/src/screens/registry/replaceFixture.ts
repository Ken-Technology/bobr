// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's POST /admin/v1/models/replace: a small copy of the server's planner (internal/modelops/replace.go)
// over the registry fixtures' objects. It lists each place a model is named as the demo's where-used finds it,
// ticks every place but the operations that follow a default, proposes the thinking level and vendor order each
// changed setting takes, and writes through the demo's change sets, so the change shows on each page and in
// history. An operation left out that a ticked default moves onto a model its own vendor order does not fit blocks
// the replace, and a dry run the plan refuses says why in refusal, as the server's. It plans over the objects its
// caller gives: the registry's, and the budgets, families and judges where used finds. A preview answers a digest of
// its writes; an apply that sends another as expect is refused 409, as the server refuses one whose plan changed.
// Only fixtures mode and tests import this file.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { ChangeSetResult, ModelSpec } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { type FixtureObjects, findReferences } from '../../fixtures/references';
import { andList } from '../../lib/describeChange';
import { levelsOf as modelLevels, nearestLevel } from '../../lib/thinking';
import { MODELS } from '../catalog/fixtures';
import { included, type Price, priced, routePrices } from './price';
import { syncRoute } from './registry';

type S = components['schemas'];
type Ref = S['ReplaceRef'];
type Level = S['ThinkingLevel'];
type Obj = Record<string, unknown>;

export interface FixtureObject { kind: string; name: string; version: number; spec: unknown }

interface Body {
  from?: string[]; to?: string; refs?: string[]; thinking?: Record<string, Level>;
  create?: { catalog?: string; vendor_models?: Record<string, string> }; expect?: string;
}

// ACTIONS is what a replace does at each model role, as the server's: swap the name, or add the new model to a
// list and keep the old one. A role not here (none, for a model) is no place.
const ACTIONS: Record<string, Ref['action']> = {
  model: 'swap', budget_model: 'swap', budget_switch_to: 'swap', family_current: 'swap', judge_model: 'swap',
  budget_match: 'add', budget_exclude: 'add', budget_exempt: 'add', rate_limit_match: 'add', rate_limit_exclude: 'add', pick: 'add',
};
const RANK: Record<string, number> = { settings: 0, group: 1, operation: 2 }; // a block is planned after those it inherits from

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;
const refuse = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });
// JSON pointers: "/settings/model". parent drops the last token; "" is the spec itself.
const parent = (p: string) => p.slice(0, Math.max(p.lastIndexOf('/'), 0));
const at = (v: unknown, p: string): unknown => p.split('/').slice(1).reduce<unknown>((x, k) => (x as Obj | undefined)?.[k], v);
function put(v: unknown, p: string, value: unknown): void {
  const keys = p.split('/').slice(1);
  let x = v as Obj;
  for (const k of keys.slice(0, -1)) x = (x[k] ??= {}) as Obj;
  if (value === undefined) delete x[keys[keys.length - 1]];
  else x[keys[keys.length - 1]] = value;
}
const strs = (v: unknown) => (Array.isArray(v) ? (v as string[]) : []);

type Route = { vendors?: { vendor: string; vendor_model?: string }[] }[];
const routeOf = (spec: unknown) => strs(at(spec, '/route')) as unknown as Route;
// levelsOf is a model's levels as the server counts them: the model's, and each route entry's own.
const levelsOf = (spec: unknown) => modelLevels(spec as ModelSpec) as Level[];
const vendorsOf = (spec: unknown) => [...new Set(routeOf(spec).flatMap((t) => (t.vendors ?? []).map((v) => v.vendor)))];

// billedPrices are the prices a call on the model's sync route bills, each once, in route order, as the server's:
// an entry's own price, else the model's; the model's own when it has no sync entry; one that bills nothing is out.
function billedPrices(model: ModelSpec): Price[] {
  const own = model.price;
  const sync = syncRoute(model.route ?? []).some((t) => (t.vendors ?? []).length > 0);
  const prices = sync ? routePrices(model).map((e) => e.price) : own && (priced(own) || included(own)) ? [own] : [];
  return [...new Map(prices.map((p) => [JSON.stringify(p), p])).values()];
}

// lowest is the lowest rate above 0 among prices, 0 when none sets one.
function lowest(prices: Price[], rate: (p: Price) => number | undefined): number {
  const rates = prices.map(rate).filter((v): v is number => (v ?? 0) > 0);
  return rates.length ? Math.min(...rates) : 0;
}

// facts is a model as the comparison shows it, as the server's: the prices its sync route bills, the lowest in
// price_input and price_output, the context its catalog identity has when it sets none, and its vendors by tier.
function facts(name: string, spec: unknown, exists: boolean): S['ModelFacts'] {
  const model = spec as ModelSpec;
  const prices = billedPrices(model);
  const catalog = model.catalog ?? '';
  const context = model.capabilities?.context_window || (MODELS.find((m) => m.id === catalog)?.context_window ?? 0);
  return {
    name, exists, price_input: lowest(prices, (p) => p.input), price_output: lowest(prices, (p) => p.output), prices,
    context_window: context, thinking_levels: levelsOf(spec), vendors: vendorsOf(spec),
    tiers: syncRoute(model.route ?? []).map((t) => [...new Set((t.vendors ?? []).map((v) => v.vendor))]).filter((t) => t.length > 0),
  };
}

// renamedNote is the server's warning for a copy that asks vendors for its own name: "fake-a and fake-b are asked
// for large-2, the new name, in place of small-1: give their ids for large-2 as the vendor model if they call it
// something else".
export function renamedNote(renamed: string[], from: string, to: string): string {
  const one = renamed.length === 1;
  return `${andList(renamed)} ${one ? 'is' : 'are'} asked for ${to}, the new name, in place of ${from}: give ${one ? 'its id' : 'their ids'} for ${to} ` +
    `as the vendor model if ${one ? `${renamed[0]} calls` : 'they call'} it something else`;
}

// digestOf is a short hash of the writes, as the server's digest names its puts: the same plan, the same digest.
function digestOf(writes: unknown[]): string {
  let h = 0x811c9dc5;
  for (const ch of JSON.stringify(writes)) h = Math.imul(h ^ ch.charCodeAt(0), 0x01000193) >>> 0;
  return h.toString(16);
}

// found lists every place a from model is named, and each operation that follows a default naming one, by id.
function found(objs: FixtureObjects, from: string[]): Ref[] {
  const out: Ref[] = [];
  for (const model of from) {
    for (const r of findReferences(objs, 'model', model)) {
      const action = ACTIONS[r.role];
      if (!action) continue;
      out.push({ id: r.id, kind: r.kind, name: r.name, field: r.field, role: r.role, model, action, ticked: false, ...(r.follows ? { follows: r.follows } : {}) });
      const whence = r.kind === 'group' ? `group ${r.name}` : 'the project default';
      for (const op of r.follows ?? []) {
        const name = op.slice(op.indexOf('/') + 1);
        out.push({ id: `${op}#/settings/model`, kind: 'operation', name, field: `model, from ${whence}`, role: 'follows', model, action: 'set', ticked: false });
      }
    }
  }
  return out.sort((a, b) => (a.id < b.id ? -1 : 1));
}

const takesThinking = (r: Ref) => r.role === 'model' || r.role === 'follows' || (r.role === 'judge_model' && r.id.endsWith('#/model'));

export async function replaceReply(req: ApiRequest, objects: () => FixtureObject[]): Promise<{ status?: number; body?: unknown }> {
  let body: Body;
  try {
    body = JSON.parse(req.body ?? '') as Body;
  } catch {
    return refuse('the body is not JSON');
  }
  const from = [...new Set(body.from ?? [])];
  const to = body.to ?? '';
  const list = objects();
  const byKey = new Map(list.map((o) => [`${o.kind}/${o.name}`, o]));
  const objs: FixtureObjects = new Map();
  for (const o of list) objs.set(o.kind, (objs.get(o.kind) ?? new Map<string, unknown>()).set(o.name, o.spec));
  const model = (n: string) => byKey.get(`model/${n}`);
  if (!from.length) return refuse('from is required: the models to replace');
  if (!to) return refuse('to is required: the model that takes their place');
  for (const f of from) if (!model(f)) return refuse(`model ${f} does not exist`);
  if (from.includes(to)) return refuse(`to must differ from ${to}`);
  const target = model(to);
  if (target && body.create) return refuse(`model ${to} exists: leave out create`);
  for (const v of Object.keys(body.create?.vendor_models ?? {}).sort()) {
    if (!vendorsOf(model(from[0])!.spec).includes(v)) return refuse(`create.vendor_models names ${v}, which is not in the route of ${from[0]}`);
  }

  // A missing to is a copy of from[0], as Duplicate makes it: each vendor at the id given for it, a vendor model
  // named after from[0] renamed, and a note for each other id it keeps.
  const notes: string[] = [];
  let created: Obj | undefined;
  if (!target) {
    created = clone(model(from[0])!.spec) as Obj;
    delete created.aliases;
    if (body.create?.catalog && body.create.catalog !== created.catalog) {
      created.catalog = body.create.catalog;
      notes.push(`the prices and capabilities are ${from[0]}'s: check them for ${body.create.catalog}`);
    }
    const warned = new Set<string>();
    const renamed: string[] = [];
    for (const v of routeOf(created).flatMap((t) => t.vendors ?? [])) {
      const id = body.create?.vendor_models?.[v.vendor];
      if (id) v.vendor_model = id;
      else if (v.vendor_model === from[0]) {
        v.vendor_model = to;
        if (!renamed.includes(v.vendor)) renamed.push(v.vendor);
      } else if (!warned.has(`${v.vendor} ${v.vendor_model}`)) {
        warned.add(`${v.vendor} ${v.vendor_model}`);
        notes.push(`${v.vendor} keeps vendor model ${v.vendor_model} from ${from[0]}: give its id for ${to} as the vendor model`);
      }
    }
    if (renamed.length) notes.push(renamedNote(renamed, from[0], to));
  }
  const toSpec = target?.spec ?? created;
  const levels = levelsOf(toSpec);
  const routed = vendorsOf(toSpec);

  const refs = found(objs, from);
  for (const id of body.refs ?? []) if (!refs.some((r) => r.id === id)) return refuse(`${id} does not name ${from.join(' or ')}`);
  for (const r of refs) r.ticked = body.refs ? body.refs.includes(r.id) : r.role !== 'follows';
  for (const [id, level] of Object.entries(body.thinking ?? {}).sort()) {
    const r = refs.find((x) => x.id === id);
    if (!r || !r.ticked || !takesThinking(r)) return refuse(`thinking for ${id}: it is no ticked place that sets a model and its thinking level`);
    if (!levels.includes(level)) return refuse(`thinking for ${id}: ${to} has no level ${level}; ${levels.length ? `it has ${levels.join(', ')}` : 'it takes none'}`);
  }

  // after holds each object's spec as the replace leaves it. above is the blocks a block inherits from, nearest
  // first: a variant from its operation, an operation from its group, a group from the project defaults.
  const after = new Map<string, Obj>();
  const spec = (key: string) => after.get(key) ?? byKey.get(key)?.spec;
  const edit = (key: string) => {
    if (!after.has(key)) after.set(key, clone(byKey.get(key)!.spec) as Obj);
    return after.get(key)!;
  };
  const above = (key: string, base: string): [string, string][] => {
    const defaults: [string, string] = ['settings/project', '/defaults'];
    if (key.startsWith('group/')) return [defaults];
    if (!key.startsWith('operation/')) return [];
    return [...(base !== '/settings' ? [[key, '/settings'] as [string, string]] : []), [`group/${String(at(spec(key), '/group'))}`, '/settings'], defaults];
  };
  const inherit = (key: string, base: string, field: string, planned: boolean) => {
    for (const [k, b] of above(key, base)) {
      const v = at(planned ? spec(k) : byKey.get(k)?.spec, `${b}/${field}`);
      if (v !== undefined && v !== '' && !(Array.isArray(v) && !v.length)) return v;
    }
    return undefined;
  };
  // inheritedVendors is the order a block takes from above once it runs to: an order belongs to the model it was
  // written for, so it holds only while the model above is to as well.
  const inheritedVendors = (key: string, base: string) => {
    let m = '';
    let order: string[] = [];
    for (const [k, b] of above(key, base).reverse()) {
      const named = at(spec(k), `${b}/model`);
      if (typeof named === 'string' && named) {
        if (named !== m) order = [];
        m = named;
      }
      if (strs(at(spec(k), `${b}/vendors`)).length) order = strs(at(spec(k), `${b}/vendors`));
    }
    return m === to ? order : [];
  };

  for (const r of [...refs].sort((a, b) => (RANK[a.kind] ?? 3) - (RANK[b.kind] ?? 3))) {
    const key = `${r.kind}/${r.name}`;
    const path = r.id.slice(r.id.indexOf('#') + 1);
    let where = path;
    let value: unknown = to;
    if (r.action === 'add') {
      where = r.role === 'pick' ? parent(parent(path)) : parent(path);
      const items = strs(at(spec(key), where)) as unknown[];
      const named = (x: unknown) => (r.role === 'pick' ? (x as Obj).model : x);
      const like = items.find((x) => named(x) === r.model);
      value = items.some((x) => named(x) === to) ? items : [...items, r.role === 'pick' ? { ...(like as Obj), model: to } : to];
    } else if (r.role === 'judge_model' && path !== '/model') {
      where = '/panel';
      const panel = [...new Set(strs(at(spec(key), where)).map((m) => (m === r.model ? to : m)))];
      if (panel.length < 2) r.problem = `the panel would hold ${to} alone: a panel takes 2 to 5 models`;
      value = panel;
    }
    const base = parent(path);
    let fit: string[] | undefined;
    if (r.role === 'model' || r.role === 'follows') {
      const order = strs(at(spec(key), `${base}/vendors`)).length ? strs(at(spec(key), `${base}/vendors`)) : inheritedVendors(key, base);
      const dropped = order.filter((v) => !routed.includes(v));
      if (dropped.length && dropped.length === order.length) r.problem = `${to} is routed to none of the vendors this setting orders: ${order.join(', ')}`;
      else if (dropped.length) {
        r.dropped_vendors = dropped;
        fit = order.filter((v) => routed.includes(v));
      }
    }
    let level: Level | undefined;
    let removeLevel = false;
    if (takesThinking(r)) {
      const own = at(byKey.get(key)!.spec, `${base}/thinking`) as Level | undefined;
      const now = own ?? (inherit(key, base, 'thinking', false) as Level | undefined);
      const asked = body.thinking?.[r.id];
      if (now) r.thinking = now;
      let next = asked ?? (now ? (nearestLevel(levels, now) as Level | undefined) : undefined);
      // An operation's block that would still take a level from above, as the plan leaves the blocks above, gets none:
      // what its calls get. A group and the project defaults reach other models, and the rest inherit nothing here.
      const up = !asked && now && !next && r.kind === 'operation' ? (inherit(key, base, 'thinking', true) as Level | undefined) : undefined;
      const why = levels.length ? `${to} has only none` : `${to} takes no thinking level`; // as internal/modelops/replace.go
      if (up && up !== 'none') {
        next = 'none';
        r.thinking_note = `${why}: thinking is set to none here, where it would take ${up} from above`;
      } else if (!asked && now && !next) r.thinking_note = `${why}: thinking is left out here`;
      else if (!asked && now && next !== now) r.thinking_note = `${now} is not a level of ${to}: it will use ${next}`;
      if (next) r.new_thinking = next;
      if (!next) removeLevel = own !== undefined;
      else if (next !== (own ?? inherit(key, base, 'thinking', true))) level = next;
    }
    if (!r.ticked || r.problem) continue;
    const family = r.role === 'family_current' ? (byKey.get(key)!.spec as { follow?: string; catalog_family?: string }) : undefined;
    if (family?.follow === 'latest') notes.push(`family ${r.name} follows ${family.catalog_family}: the catalog may move its current model again`);
    const s = edit(key);
    put(s, where, value);
    if (fit) {
      put(s, `${base}/vendors`, fit);
      notes.push(`${r.id}: ${to} is not routed to ${r.dropped_vendors!.join(', ')}: the vendor order here is now ${fit.join(', ')}${
        r.kind === 'group' || r.kind === 'settings' ? ', and every operation below it that sets no vendor order takes it' : ''}`);
    }
    if (removeLevel) put(s, `${base}/thinking`, undefined);
    if (level) put(s, `${base}/thinking`, level);
  }

  // Each variant of an operation the replace changes that runs a model of its own other than to and sets no level keeps
  // the level it took from above before the replace, when the replace changes it: it keeps its model, and the level it
  // ran with it (keepVariantLevels on the server).
  for (const [key, s] of [...after].filter(([k]) => k.startsWith('operation/')).sort(([a], [b]) => (a < b ? -1 : 1))) {
    const variants = (at(s, '/variants') as unknown[] | undefined) ?? [];
    variants.forEach((_, i) => {
      const base = `/variants/${i}/settings`;
      const m = at(s, `${base}/model`);
      if (typeof m !== 'string' || !m || m === to || at(s, `${base}/thinking`) !== undefined) return;
      const was = inherit(key, base, 'thinking', false);
      if (was !== undefined && was !== inherit(key, base, 'thinking', true)) put(s, `${base}/thinking`, was);
    });
  }

  // An operation left out that takes its model from a default this replace moves (ticked, with no problem) and
  // orders, itself, a vendor to is not routed to: the write would leave it on to with that order, which the server
  // refuses, so it blocks the replace until it is ticked too or its default is left out. One in group unsorted is
  // left alone, as the server leaves it, and so is one that orders no vendor itself: the order it takes is its
  // group's, which ticking it would not mend.
  const moves = new Set(refs.filter((r) => r.ticked && !r.problem).flatMap((r) => (r.follows ?? []).map((op) => `${op}/${r.model}`)));
  const blocks = new Set<string>();
  for (const r of refs) {
    const own = spec(`operation/${r.name}`);
    const order = strs(at(own, '/settings/vendors'));
    if (r.role !== 'follows' || r.ticked || !moves.has(`operation/${r.name}/${r.model}`) || at(own, '/group') === 'unsorted' || !order.length) continue;
    const words = r.field.replace(/^model, from /, '');
    if (r.problem) {
      r.problem = `it takes its model from ${words}, which moves to ${to}, and ${to} is routed to none of the vendors it orders: ${order.join(', ')}; ` +
        `leave ${words} out, or change its vendor order first`;
    } else if (r.dropped_vendors?.length) {
      r.problem = `it takes its model from ${words}, which moves to ${to}, and its vendor order names ${r.dropped_vendors.join(', ')}, ` +
        `which ${to} is not routed to; change it too, so it keeps only the vendors ${to} is routed to, or leave ${words} out`;
    } else continue;
    blocks.add(r.id);
  }

  const answer = {
    compare: { from: from.map((f) => facts(f, model(f)!.spec, true)), to: facts(to, toSpec, target !== undefined) },
    refs, created: null as unknown, change_set: null as unknown, changes: [] as unknown[],
  };
  const warnings = notes.map((message) => ({ name: 'replace', ok: false, message, advisory: true }));
  const blocked = refs.filter((r) => (r.ticked || blocks.has(r.id)) && r.problem);
  if (blocked.length) {
    const refusal = blocked.map((r) => `${r.id}: ${r.problem}`).join('; ');
    if (req.query.get('dry_run') !== 'true') return refuse(refusal);
    return { body: { ...answer, refusal, ...(warnings.length ? { warnings } : {}) } };
  }
  const writes = [
    ...(created ? [{ kind: 'model', name: to, spec: created, expected_version: 0 }] : []),
    ...[...after]
      .filter(([key, s]) => JSON.stringify(s) !== JSON.stringify(byKey.get(key)!.spec))
      .sort(([a], [b]) => (a < b ? -1 : 1))
      .map(([key, s]) => ({ kind: byKey.get(key)!.kind, name: byKey.get(key)!.name, spec: s, expected_version: byKey.get(key)!.version })),
  ];
  if (!writes.length) return { body: { ...answer, ...(warnings.length ? { warnings } : {}) } };
  // The digest names these writes on the versions read; an apply that sends another one writes nothing.
  const digest = digestOf(writes);
  if (body.expect && req.query.get('dry_run') !== 'true' && body.expect !== digest) {
    return { status: 409, body: { error: { code: 'conflict', message: 'the places changed after the preview: preview again, then apply' } } };
  }
  const post = changeSetFixtures.find((x) => x.method === 'POST' && x.path === '/admin/v1/change-sets')!;
  const out = await post.reply({ ...req, body: JSON.stringify({ title: `Replace ${from.join(', ')} with ${to}`, writes }) }, null);
  if (out.status && out.status !== 200) return out;
  const set = out.body as ChangeSetResult;
  const made = created && set.changes.find((c) => c.kind === 'model' && c.name === to);
  const all = [...warnings, ...(set.warnings ?? [])];
  return {
    body: {
      ...answer,
      created: made ? { project: 'demo', kind: 'model', name: to, version: made.version, spec: made.after, updated_at: made.created_at, updated_by: made.actor } : null,
      change_set: set.change_set, changes: set.changes, digest, ...(all.length ? { warnings: all } : {}),
    },
  };
}
