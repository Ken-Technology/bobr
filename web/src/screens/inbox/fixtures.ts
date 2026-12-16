// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented inbox items for `pnpm demo` and the tests: twelve that need a decision (at least one of most
// kinds), three bobr applied by itself and two dismissed: one by a person, one by bobr (a price change a newer one
// replaced). The list also says three unmatched ids no route sends wait in the review queue. Names are the demo
// registry's. Next to them, what each demo vendor lists, which the vendor page reads and adds models from, and each
// demo model's upstream state.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { Change, ChangeSet } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import type { InboxItem } from './types';

type ModelUpstreamState = components['schemas']['ModelUpstreamState'];

const H = 3600e3;
const ago = (now: Date, hours: number) => new Date(now.getTime() - hours * H).toISOString();
const dateIn = (now: Date, days: number) => new Date(now.getTime() + days * 24 * H).toISOString().slice(0, 10);
const GROUP: Record<string, string> = {
  price_change: 'models', new_version: 'models', limits_change: 'models', retiring: 'models', gone: 'models',
  catalog_review: 'models', family_move: 'models', new_model: 'vendors', source_failing: 'vendors', vendor_key: 'vendors',
  price_drift: 'spend', budget: 'spend', alert: 'quality', eval_gate: 'quality', judge_labels: 'quality', thinking_level: 'config',
};

type Seed = Partial<InboxItem> & Pick<InboxItem, 'id' | 'kind' | 'title' | 'subject' | 'actions'> & { hours: number };
const item = (now: Date, s: Seed): InboxItem => {
  const { hours, ...rest } = s;
  const at = ago(now, hours);
  return { state: 'open', touches: [], created_at: at, updated_at: at, ...rest, group: GROUP[s.kind] as InboxItem['group'] };
};

export function inboxItems(now: Date): InboxItem[] {
  const op = (name: string) => ({ kind: 'operation', name });
  return [
    item(now, {
      id: 'new_version:fake-b/small-1-1214:small-1', kind: 'new_version', hours: 0.7,
      title: 'fake-b lists small-1-1214, which looks like a newer version of small-1 (a guess from its name).',
      subject: { kind: 'model', name: 'small-1' }, touches: [op('support.classify'), op('lead.fit'), { kind: 'group', name: 'support' }],
      actions: ['review_switch', 'add_model', 'dismiss'], guess: true, vendor: 'fake-b', model: 'small-1', vendor_model: 'small-1-1214',
      price_confirmed: false,
      impact: { operations: 2, calls_7d: 1840, cost_usd_7d: 3.12, new_cost_usd_7d: null },
    }),
    item(now, {
      id: 'price_change:large-1:fake-a:3f9a0c1b2d4e', kind: 'price_change', hours: 5,
      title: 'fake-a lowered the price of large-1: input $3.00 -> $2.40 per 1M tokens. You set this price by hand.',
      subject: { kind: 'model', name: 'large-1' }, touches: [op('support.reply'), op('agents.plan')],
      actions: ['apply_price', 'dismiss', 'follow_price'], vendor: 'fake-a', model: 'large-1', vendor_model: 'fake-a/large-1',
      price_before: { input: 3, output: 15 }, price_after: { input: 2.4, output: 12, source: 'catalog' }, set_by_hand: true,
      impact: { operations: 2, calls_7d: 2904, cost_usd_7d: 61.2, new_cost_usd_7d: 48.96 },
    }),
    item(now, {
      id: `retiring:mid-1:${dateIn(now, 31)}`, kind: 'retiring', hours: 24,
      title: `mid-1 retires on ${dateIn(now, 31)}, in 31 days. The newest version its vendors serve is large-1.`,
      subject: { kind: 'model', name: 'mid-1' }, actions: ['review_switch', 'dismiss'], model: 'mid-1', due: dateIn(now, 31),
    }),
    item(now, {
      id: 'limits_change:large-1:9b1c2d3e4f5a', kind: 'limits_change', hours: 9,
      title: "The catalog raised large-1's max output from 32,000 to 64,000 tokens.",
      subject: { kind: 'model', name: 'large-1' }, actions: ['apply_limits', 'dismiss'], model: 'large-1',
      changes: [{ field: 'max_output_tokens', before: '32000', after: '64000' }],
    }),
    item(now, {
      // An unmatched id is listed only when a route sends it: mid-1 routes to mid-1-b at fake-b.
      id: 'catalog_review:14', kind: 'catalog_review', hours: 30,
      title: 'fake-b lists mid-1-b, and no catalog model matches it.',
      subject: { kind: 'vendor', name: 'fake-b' }, actions: ['open', 'dismiss'], vendor: 'fake-b', vendor_model: 'mid-1-b',
    }),
    item(now, {
      id: 'new_model:fake-a/nimbus-2', kind: 'new_model', hours: 2,
      title: 'fake-a lists nimbus-2, a model this project does not use yet.',
      subject: { kind: 'vendor', name: 'fake-a' }, actions: ['add_model', 'dismiss'], vendor: 'fake-a', vendor_model: 'nimbus-2',
      price_confirmed: true, price_after: { input: 1, output: 4, source: 'catalog' },
    }),
    item(now, {
      id: 'vendor_key:fake-c:1765800000', kind: 'vendor_key', hours: 3,
      title: "fake-c has refused bobr's key since 14:02 UTC (HTTP 401, 12 calls).",
      subject: { kind: 'vendor', name: 'fake-c' }, touches: [{ kind: 'vendor', name: 'fake-c' }], actions: ['open', 'dismiss'], vendor: 'fake-c',
    }),
    item(now, {
      id: 'budget:fake-a-monthly:5c2e:1764547200', kind: 'budget', hours: 4,
      title: 'The budget fake-a-monthly is at 82% of its limit with 16 days left.',
      subject: { kind: 'budget', name: 'fake-a-monthly' }, touches: [{ kind: 'budget', name: 'fake-a-monthly' }], actions: ['open', 'dismiss'],
    }),
    item(now, {
      id: 'thinking_level:support.classify:small-1:low', kind: 'thinking_level', hours: 6,
      title: 'support.classify takes thinking level low from the project defaults, which small-1 does not take. Calls are sent no thinking level instead.',
      subject: op('support.classify'), touches: [op('support.classify'), { kind: 'model', name: 'small-1' }],
      actions: ['fix_levels', 'dismiss'], model: 'small-1',
    }),
    item(now, {
      id: 'alert:support-errors:all:1765810000', kind: 'alert', hours: 1.5,
      title: 'The alert support-errors is firing since 14:05 UTC: error rate for operation support.reply is 18% over 5 minutes, above 5%.',
      subject: { kind: 'alert', name: 'support-errors' }, touches: [op('support.reply')], actions: ['open', 'dismiss'],
    }),
    item(now, {
      id: 'eval_gate:run-q2:small-2', kind: 'eval_gate', hours: 26,
      title: 'The eval run run-q2 could not decide on small-2: about 40 more scored cases would settle it.',
      subject: { kind: 'eval_run', name: 'run-q2' }, touches: [op('support.reply')], actions: ['open', 'dismiss'],
    }),
    item(now, {
      id: 'judge_labels:tone:3', kind: 'judge_labels', hours: 50,
      title: 'The judge tone needs 18 more labels before it can gate.',
      subject: { kind: 'judge', name: 'tone' }, touches: [{ kind: 'judge', name: 'tone' }], actions: ['open', 'dismiss'],
    }),
    item(now, {
      id: 'price_change:small-2:fake-b:7c1d2e3f4a5b', kind: 'price_change', hours: 48, state: 'auto_applied',
      title: 'fake-b lowered the price of small-2: output $1.60 -> $1.20 per 1M tokens.',
      subject: { kind: 'model', name: 'small-2' }, actions: ['undo'], vendor: 'fake-b', model: 'small-2', change_ids: [41],
      price_before: { input: 0.4, output: 1.6 }, price_after: { input: 0.4, output: 1.2, source: 'catalog' },
    }),
    item(now, {
      id: 'new_model:fake-b/embed-2', kind: 'new_model', hours: 72, state: 'auto_applied',
      title: 'fake-b lists embed-2, a model this project does not use yet.',
      subject: { kind: 'vendor', name: 'fake-b' }, actions: ['undo'], vendor: 'fake-b', vendor_model: 'embed-2', new_model: 'embed-2',
      price_confirmed: false, change_ids: [42],
    }),
    item(now, {
      id: 'family_move:4', kind: 'family_move', hours: 120, state: 'auto_applied',
      title: 'swift moved from swift-2 to large-1 on its own.',
      subject: { kind: 'family', name: 'swift' }, touches: [op('support.reply')], actions: ['undo'], change_ids: [43],
    }),
    item(now, {
      id: 'price_drift:fake-a/mid-1:3', kind: 'price_drift', hours: 80, state: 'dismissed', resolved_by: 'ana@example.com',
      title: "fake-a reports charging 14% more than bobr's price for mid-1 over the last 7 days.",
      subject: { kind: 'model', name: 'mid-1' }, actions: [],
    }),
    // No resolved_by: bobr dismissed it when a newer price replaced it.
    item(now, {
      id: 'price_change:small-1:fake-a:1a2b3c4d5e6f', kind: 'price_change', hours: 30, state: 'dismissed',
      title: 'fake-a lowered the price of small-1: input $1.00 -> $0.90 per 1M tokens.',
      subject: { kind: 'model', name: 'small-1' }, actions: [], vendor: 'fake-a', model: 'small-1', vendor_model: 'fake-a/small-1',
      price_before: { input: 1, output: 4 }, price_after: { input: 0.9, output: 4, source: 'catalog' },
    }),
  ];
}

const err = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });
const WEEK = 7 * 24 * H;
const STORED = new Set(['price_change', 'new_version', 'new_model', 'limits_change']); // the kinds the server stores
const BULK = ['apply_price', 'follow_price', 'add_model', 'apply_limits'];

// specs sketch the model a bulk action writes, before and after, as far as the review reads them: a price at the
// item's vendor, a new model routed to its vendor, or its new limits. reason is the sentence the server writes
// when the request has no note.
function specs(it: InboxItem, action: string): { name: string; before: unknown; after: unknown; reason: string } {
  const at = (price: unknown) => ({ route: [{ vendors: [{ vendor: it.vendor, price }] }] });
  const value = (v: string) => (v === 'true' || v === 'false' ? v === 'true' : v === '' ? undefined : Number(v));
  switch (action) {
    case 'add_model':
      return { name: it.vendor_model ?? it.subject.name, before: null, reason: `add ${it.vendor_model} from ${it.vendor} (from the inbox)`,
        after: { route: [{ vendors: [{ vendor: it.vendor, vendor_model: it.vendor_model }] }], price: it.price_after } };
    case 'apply_limits': {
      const pick = (side: 'before' | 'after') => Object.fromEntries((it.changes ?? []).map((c) => [c.field, value(c[side])]));
      return { name: it.model ?? it.subject.name, before: { capabilities: pick('before') }, after: { capabilities: pick('after') },
        reason: `apply the new limits of ${it.model} (from the inbox)` };
    }
    default: {
      const follow = action === 'follow_price';
      const source = follow ? 'catalog' : it.price_before?.source;
      return { name: it.model ?? it.subject.name, before: at(it.price_before), after: at({ ...it.price_after, source }),
        reason: follow ? `follow the ${it.vendor} price of ${it.model} (from the inbox)` : `apply the new ${it.vendor} price to ${it.model} (from the inbox)` };
    }
  }
}

// inboxRoutes answers the list, dismiss, act and act-many from one store of its own, so each test starts fresh. A dismissed
// item offers no actions; a restored one gets back the actions it had, as on the server. One that was
// dismissed before the store saw it comes back with Open and Dismiss, as the server's derived kinds do.
export function inboxRoutes(seed?: InboxItem[]): FixtureRoute[] {
  const store = { items: seed ?? inboxItems(new Date()) };
  const kept = new Map<string, InboxItem['actions']>(); // the actions of each dismissed item
  const OPEN_ACTIONS: InboxItem['actions'] = ['open', 'dismiss'];
  let nextSet = 9001; // the change sets act-many writes
  let nextChange = 9100;
  const counts = () => {
    const open = store.items.filter((i) => i.state === 'open');
    const tally = (key: (i: InboxItem) => string) =>
      open.reduce<Record<string, number>>((m, i) => ({ ...m, [key(i)]: (m[key(i)] ?? 0) + 1 }), {});
    return {
      open: open.length,
      auto_applied: store.items.filter((i) => i.state === 'auto_applied' && Date.now() - Date.parse(i.updated_at) < WEEK).length,
      dismissed: store.items.filter((i) => i.state === 'dismissed').length,
      by_kind: tally((i) => i.kind), by_group: tally((i) => i.group),
    };
  };
  return [
    {
      method: 'GET', path: '/admin/v1/inbox',
      reply: (req: ApiRequest) => {
        const state = req.query.get('state') ?? 'open';
        const kinds = req.query.getAll('kind');
        const limit = Number(req.query.get('limit') ?? 50);
        const from = Number(req.query.get('cursor') ?? 0);
        const all = store.items.filter((i) => i.state === state && (!kinds.length || kinds.includes(i.kind)))
          .sort((a, b) => b.updated_at.localeCompare(a.updated_at));
        const items = all.slice(from, from + limit);
        return { body: {
          items, counts: counts(), next_cursor: from + limit < all.length ? String(from + limit) : '', unavailable: [], truncated: false,
          review_unrouted: 3,
          review_unrouted_prices: 2,
        } };
      },
    },
    {
      method: 'POST', path: '/admin/v1/inbox/dismiss',
      reply: (req: ApiRequest) => {
        const { ids, undo } = JSON.parse(req.body ?? '{}') as { ids: string[]; undo?: boolean };
        const [from, to] = undo ? ['dismissed', 'open'] as const : ['open', 'dismissed'] as const;
        for (const id of ids) {
          const it = store.items.find((i) => i.id === id);
          if (!it) return err(404, 'not_found', `no inbox item "${id}"`);
          if (it.state !== from) return err(409, 'conflict', `inbox item "${id}" is ${it.state}, not ${from}`);
          if (undo && !it.resolved_by && STORED.has(it.kind)) {
            return err(409, 'conflict', `inbox item "${id}" was closed by bobr, not dismissed by a person: it no longer applies, such as a price change a newer one replaced, so it cannot be restored`);
          }
        }
        const now = new Date().toISOString();
        const items = ids.map((id) => {
          const it = store.items.find((i) => i.id === id)!;
          if (undo) {
            Object.assign(it, { state: to, updated_at: now, resolved_by: undefined, actions: kept.get(id) ?? OPEN_ACTIONS });
          } else {
            kept.set(id, it.actions);
            Object.assign(it, { state: to, updated_at: now, resolved_by: 'ana@example.com', actions: [] });
          }
          return it;
        });
        return { body: { items } };
      },
    },
    {
      // act applies an open item's action, or undoes an applied one, as the server does: an applied item lists
      // undo (beside Review switch when it had it); an undone one lists nothing and never opens again.
      method: 'POST', path: '/admin/v1/inbox/act',
      reply: (req: ApiRequest) => {
        const { id, action } = JSON.parse(req.body ?? '{}') as { id: string; action: string };
        const it = store.items.find((i) => i.id === id);
        if (!it) return err(404, 'not_found', `no inbox item "${id}"`);
        const from = action === 'undo' ? ['applied', 'auto_applied'] : ['open'];
        if (!(it.actions as string[]).includes(action) || !from.includes(it.state)) {
          return err(409, 'conflict', `inbox item "${id}" is ${it.state} and does not offer ${action}`);
        }
        const now = new Date().toISOString();
        if (action === 'undo') {
          Object.assign(it, { state: 'undone', actions: [], updated_at: now, resolved_by: 'ana@example.com' });
        } else if (action === 'release_source') {
          // A release writes no registry change, so the applied item has nothing to undo.
          Object.assign(it, { state: 'applied', updated_at: now, resolved_by: 'ana@example.com', actions: [] });
        } else {
          const added = action === 'add_model' ? it.vendor_model : undefined;
          Object.assign(it, {
            state: 'applied', updated_at: now, resolved_by: 'ana@example.com', change_ids: [900 + store.items.indexOf(it)],
            new_model: added ?? it.new_model,
            actions: it.actions.includes('review_switch') ? ['review_switch', 'undo'] : ['undo'],
          });
        }
        return { body: { item: it, changes: [], warnings: [] } };
      },
    },
    {
      // act-many applies each pick's action as one change set, as the server does: every pick checked first, all
      // or none, refused when two picks change one model. The changes sketch the model writes.
      method: 'POST', path: '/admin/v1/inbox/act-many',
      reply: (req: ApiRequest) => {
        const { acts = [] } = JSON.parse(req.body ?? '{}') as { acts?: { id: string; action: string }[] };
        if (!acts.length || acts.length > 200) return err(400, 'invalid', 'acts must list 1 to 200 items');
        if (acts.some((a) => !BULK.includes(a.action))) return err(400, 'invalid', `action must be one of ${BULK.join(', ')}`);
        const dry = req.query.get('dry_run') === 'true';
        const note = req.headers['X-Bobr-Reason'] ?? '';
        const owner = new Map<string, string>(); // model -> the item that writes it
        const planned: ({ it: InboxItem } & ReturnType<typeof specs>)[] = [];
        for (const a of acts) {
          const it = store.items.find((i) => i.id === a.id);
          if (!it) return err(404, 'not_found', `no inbox item "${a.id}"`);
          if (it.state !== 'open') return err(409, 'conflict', `inbox item "${a.id}" is ${it.state}: ${a.action} takes an item that is open`);
          if (!(it.actions as string[]).includes(a.action)) {
            return err(409, 'conflict', `inbox item "${a.id}" does not offer ${a.action}; it offers ${it.actions.join(', ') || 'nothing'}`);
          }
          const plan = specs(it, a.action);
          const other = owner.get(plan.name);
          if (other) return err(400, 'invalid', `inbox items "${other}" and "${a.id}" both change model ${plan.name}; tick one of them`);
          owner.set(plan.name, a.id);
          planned.push({ it, ...plan });
        }
        const now = new Date().toISOString();
        const sid = acts.length >= 2 && !dry ? nextSet++ : 0;
        const changes = planned.map((p): Change => ({
          id: dry ? 0 : nextChange++, project: 'demo', kind: 'model', name: p.name, version: p.before === null ? 1 : 2,
          before: p.before as Change['before'], after: p.after as Change['after'],
          reason: note || p.reason, actor: 'ana@example.com', actor_kind: 'user', created_at: now,
          ...(sid ? { change_set: sid } : {}),
        }));
        const set: ChangeSet | null = acts.length >= 2 ? {
          id: sid, project: 'demo', title: `Apply ${acts.length} inbox items`, note, actor: 'ana@example.com', actor_kind: 'user',
          size: acts.length, created_at: now,
        } : null;
        const items = planned.map(({ it }, i) => {
          const added = acts[i].action === 'add_model' ? it.vendor_model : undefined;
          const next = {
            ...it, state: 'applied', updated_at: now, resolved_by: 'ana@example.com', change_ids: dry ? it.change_ids : [...(it.change_ids ?? []), changes[i].id],
            new_model: added ?? it.new_model, actions: it.actions.includes('review_switch') ? ['review_switch', 'undo'] : ['undo'],
          } as InboxItem;
          if (!dry) Object.assign(it, next);
          return next;
        });
        return { body: { items, changes, change_set: set, warnings: [] } };
      },
    },
  ];
}

// upstreamModels is GET /admin/v1/upstream/models for the demo's models, matching the open inbox items above.
// Every demo model's price was typed in (none names a catalog or listing source), so each reads set_by_hand,
// as large-1's price change says.
export function upstreamModels(now: Date): ModelUpstreamState[] {
  const row = (model: string, over: Partial<ModelUpstreamState> = {}): ModelUpstreamState => ({
    model, state: 'up_to_date', item_id: '', retires_at: '', newer: '', vendor: '', new_model: '', price: 'set_by_hand', price_vendor: '',
    ...over,
  });
  return [
    row('embed-1'),
    row('included-1'),
    row('large-1', { state: 'price_changed', item_id: 'price_change:large-1:fake-a:3f9a0c1b2d4e' }),
    row('mid-1', { state: 'retiring', retires_at: dateIn(now, 31) }),
    row('small-1', { state: 'newer_version', item_id: 'new_version:fake-b/small-1-1214:small-1', newer: 'small-1-1214', vendor: 'fake-b' }),
    row('small-2'),
  ];
}

export function upstreamModelRoutes(): FixtureRoute[] {
  return [{ method: 'GET', path: '/admin/v1/upstream/models', reply: () => ({ body: { models: upstreamModels(new Date()) } }) }];
}

type Listed = components['schemas']['VendorListedModel'];
type AddRequest = components['schemas']['AddVendorModelsRequest'];
type AddResult = components['schemas']['AddVendorModelsResult'];

// TAKEN is the demo registry's models and families: a new model cannot take one of their names.
const TAKEN = ['embed-1', 'included-1', 'large-1', 'locked-swift', 'mid-1', 'small-1', 'small-2', 'swift'];

// listedBy is what each demo vendor lists, as the server would answer it: consistent with the demo's routes
// (fake-a/large-1, large-1-b, ...), their prices, and the open inbox items (fake-a/nimbus-2 new, small-1-1214
// new at fake-b, large-1's lower price at fake-a, mid-1 retiring).
function listedBy(now: Date): Record<string, Listed[]> {
  const l = (id: string, model: string, status: Listed['status'], hours: number, price: Listed['price'] = null, context_window = 0): Listed =>
    ({ id, model, status, first_seen: ago(now, hours), price, context_window });
  return {
    'fake-a': [
      l('fake-a/embed-1', 'embed-1', 'in_use', 24 * 90, { input: 0.02 }, 8192),
      l('fake-a/large-0', '', 'gone', 24 * 400),
      l('fake-a/large-1', 'large-1', 'price_changed', 24 * 90, { input: 2.4, output: 12 }, 200000),
      l('fake-a/mid-1', 'mid-1', 'retiring', 24 * 200, { input: 0.1113, output: 0.4451 }, 32000),
      l('fake-a/nimbus-2', '', 'new', 2, { input: 1, output: 4 }, 128000),
      l('fake-a/small-1', 'small-1', 'in_use', 24 * 60, { input: 0.2, output: 0.8 }, 128000),
      l('fake-a/small-2', 'small-2', 'in_use', 24 * 60, { input: 0.4, output: 1.6 }, 64000),
      l('fake-a/small-3', '', 'available', 24 * 40),
    ],
    'fake-b': [
      l('large-1-b', 'large-1', 'in_use', 24 * 90),
      l('mid-1-b', 'mid-1', 'in_use', 24 * 90),
      l('small-1-1214', '', 'new', 0.7, { input: 0.2, output: 0.8 }, 128000),
      l('small-1-b', 'small-1', 'in_use', 24 * 90),
      l('small-2-b', 'small-2', 'in_use', 24 * 90),
    ],
    'fake-c': [
      l('c-included', 'included-1', 'in_use', 24 * 30),
      l('c-large-1', 'large-1', 'in_use', 24 * 30),
      l('c-mid-1', 'mid-1', 'in_use', 24 * 30),
    ],
  };
}

// nameOf is the name the server gives a new model of id at vendor: the name asked for, else the id lower-cased
// with each byte a name refuses made "-", else "<that>-<vendor>" when it is taken.
function nameOf(id: string, asked: string | undefined, vendor: string, taken: Set<string>): string | ReturnType<typeof err> {
  if (asked) return taken.has(asked) ? err(409, 'exists', `a model or a family is named ${asked}: pick another name`) : asked;
  const name = id.toLowerCase().replace(/[^a-z0-9._-]/g, '-').replace(/^[-._]+/, '');
  if (!taken.has(name)) return name;
  if (!taken.has(`${name}-${vendor}`)) return `${name}-${vendor}`;
  return err(409, 'exists', `models ${name} and ${name}-${vendor} exist: give the new model a name`);
}

// NOT_LISTED is why the server does not list a demo vendor (modelcat.NotListedReason): fake-j is on the mapped
// adapter, which no lister serves.
const NOT_LISTED: Record<string, string> = {
  'fake-j': "this vendor's adapter cannot list models; set catalog.list to a lister it serves, such as openai, to list it",
};

// LISTED_HOURS is how long ago a demo vendor's list last worked when that is not minutes ago: fake-c's checks fail
// (web/src/screens/upstream/fixtures.ts, last good 26 hours ago), so its ids were last seen then.
const LISTED_HOURS: Record<string, number> = { 'fake-c': 26 };

// vendorModelRoutes answers GET and POST /admin/v1/upstream/vendors/<name>/models from one store of its own: a
// real add turns each id "in_use" by its new model, as the server's next list would, and takes its name.
export function vendorModelRoutes(now = new Date()): FixtureRoute[] {
  const store = listedBy(now);
  const taken = new Set(TAKEN);
  const path = /^\/admin\/v1\/upstream\/vendors\/([^/]+)\/models$/;
  return [
    {
      method: 'GET', path,
      reply: (_req, m) => {
        const vendor = decodeURIComponent(m![1]);
        const models = store[vendor] ?? [];
        const why = NOT_LISTED[vendor];
        return { body: { vendor, listed_at: models.length ? ago(now, LISTED_HOURS[vendor] ?? 0.2) : null, models, ...(why ? { not_listed: why } : {}) } };
      },
    },
    {
      method: 'POST', path,
      reply: (req, m) => {
        const vendor = decodeURIComponent(m![1]);
        const list = store[vendor] ?? [];
        const wanted = (JSON.parse(req.body ?? '{}') as AddRequest).models ?? [];
        if (!wanted.length || wanted.length > 50) return err(400, 'invalid', `models holds ${wanted.length} ids; send 1 to 50`);
        const created: AddResult['created'] = [];
        for (const e of wanted) {
          const l = list.find((x) => x.id === e.id && x.status !== 'gone');
          if (!l) return err(404, 'not_found', `${vendor} does not list ${e.id} now: bobr catalog listings --vendor ${vendor} shows what it lists`);
          const name = nameOf(e.id, e.name, vendor, taken);
          if (typeof name !== 'string') return name;
          if (e.from && !list.some((x) => x.model === e.from)) {
            return err(400, 'invalid', `model ${e.from} has no route entry at ${vendor}: leave from empty to build the model from the catalog`);
          }
          if (created.some((c) => c.name === name)) return err(400, 'invalid', `two of the models would be named ${name}: give one a name`);
          // A price copied from another model is not confirmed; one from the catalog is, and no price is not.
          created.push({ name, vendor_model: e.id, price_confirmed: !e.from && l.price !== null });
        }
        if (req.query.get('dry_run') !== 'true') {
          for (const c of created) {
            Object.assign(list.find((x) => x.id === c.vendor_model)!, { model: c.name, status: 'in_use' });
            taken.add(c.name);
          }
        }
        // The demo writes no change, so it has no set to undo: change_set stays null, and the line after Add has no Undo all.
        return { body: { created, change_set: null, changes: [] } satisfies AddResult };
      },
    },
  ];
}

// The settings whose model does not take their thinking level, as GET /admin/v1/thinking/mismatches
// answers them: support.classify takes the project's low on small-1, which has no thinking control, and
// agents.plan's max is sent high on large-1. lead.fit (on small-1 from group support) and search.embed (on
// embed-1) take the project's low on a model with no thinking control too.
export function mismatches(): unknown[] {
  return [
    {
      kind: 'operation', name: 'support.classify', variant: '', level: 'low', level_from: 'the project defaults', model: 'small-1',
      family: '', model_from: 'group support', own_level: false, own_model: false, levels: [], nearest: '',
      sent: [{ vendor: 'fake-b', vendor_model: 'small-1-b', tier: 0, level: '' }, { vendor: 'fake-a', vendor_model: 'fake-a/small-1', tier: 1, level: '' }],
      message: 'operation support.classify takes thinking low from the project defaults, but model small-1 has no thinking control: no level is sent',
    },
    {
      kind: 'operation', name: 'agents.plan', variant: '', level: 'max', level_from: 'operation agents.plan', model: 'large-1',
      family: '', model_from: 'operation agents.plan', own_level: true, own_model: true, levels: ['low', 'medium', 'high'], nearest: 'high',
      sent: [{ vendor: 'fake-c', vendor_model: 'c-large-1', tier: 0, level: 'high' }],
      message: 'operation agents.plan asks for thinking max, but model large-1 has only low, medium and high: it is sent high',
    },
    {
      kind: 'operation', name: 'lead.fit', variant: '', level: 'low', level_from: 'the project defaults', model: 'small-1',
      family: '', model_from: 'group support', own_level: false, own_model: false, levels: [], nearest: '',
      sent: [{ vendor: 'fake-b', vendor_model: 'small-1-b', tier: 0, level: '' }, { vendor: 'fake-a', vendor_model: 'fake-a/small-1', tier: 1, level: '' }],
      message: 'operation lead.fit takes thinking low from the project defaults, but model small-1 has no thinking control: no level is sent',
    },
    {
      kind: 'operation', name: 'search.embed', variant: '', level: 'low', level_from: 'the project defaults', model: 'embed-1',
      family: '', model_from: 'operation search.embed', own_level: false, own_model: true, levels: [], nearest: '',
      sent: [{ vendor: 'fake-a', vendor_model: 'fake-a/embed-1', tier: 0, level: '' }],
      message: 'operation search.embed takes thinking low from the project defaults, but model embed-1 has no thinking control: no level is sent',
    },
  ];
}

// levelItem is the demo's inbox item for agents.plan, added to the demo only (the tests count the others).
export function levelItem(now: Date): InboxItem {
  const at = ago(now, 7);
  return {
    id: 'thinking_level:agents.plan:large-1:max', kind: 'thinking_level', group: 'config', state: 'open',
    title: 'agents.plan asks for thinking level max, which large-1 does not take. Calls are sent high instead.',
    subject: { kind: 'operation', name: 'agents.plan' }, touches: [{ kind: 'operation', name: 'agents.plan' }, { kind: 'model', name: 'large-1' }],
    actions: ['fix_levels', 'dismiss'], model: 'large-1', created_at: at, updated_at: at,
  };
}

// inheritedItems are the demo's inbox items for the other operations that take the project's low on a model with no
// thinking control, added to the demo only, as levelItem is: the server raises one item for each.
export function inheritedItems(now: Date): InboxItem[] {
  const runs = [{ name: 'lead.fit', model: 'small-1', hours: 8 }, { name: 'search.embed', model: 'embed-1', hours: 9 }];
  return runs.map(({ name, model, hours }) => {
    const at = ago(now, hours);
    return {
      id: `thinking_level:${name}:${model}:low`, kind: 'thinking_level', group: 'config', state: 'open',
      title: `${name} takes thinking level low from the project defaults, which ${model} does not take. Calls are sent no thinking level instead.`,
      subject: { kind: 'operation', name }, touches: [{ kind: 'operation', name }, { kind: 'model', name: model }],
      actions: ['fix_levels', 'dismiss'], model, created_at: at, updated_at: at,
    };
  });
}

// heldItem is the demo's held catalog source: demo, whose run 7 the review queue's guard items 31 (a price) and 32
// (its size) hold. Added to the demo only, as levelItem is (the tests count the others).
export function heldItem(now: Date): InboxItem {
  const at = ago(now, 26);
  return {
    id: 'catalog_review:source:demo:1795507200', kind: 'catalog_review', group: 'models', state: 'open',
    title: 'The demo source has written nothing since 2026-11-24 because 2 problems hold it: 1 about the size of the run and ' +
      '1 about prices out of range or moved more than 3x.',
    lines: [
      'Its run 7 would have changed 1 offer, and it left out 2 of the models and offers its last good run had.',
      'Release runs it once without its guards, writes what it reads then, and accepts all 2 open guard items of this source.',
    ],
    subject: { kind: 'source', name: 'demo' }, touches: [{ kind: 'source', name: 'demo' }],
    actions: ['release_source', 'open', 'dismiss'], created_at: at, updated_at: at,
  };
}

export function levelRoutes(rows: unknown[] = mismatches()): FixtureRoute[] {
  return [{ method: 'GET', path: '/admin/v1/thinking/mismatches', reply: () => ({ body: { mismatches: rows } }) }];
}

export const fixtures: FixtureRoute[] = [
  ...inboxRoutes([...inboxItems(new Date()), levelItem(new Date()), ...inheritedItems(new Date()), heldItem(new Date())]), ...vendorModelRoutes(), ...upstreamModelRoutes(), ...levelRoutes(),
];
