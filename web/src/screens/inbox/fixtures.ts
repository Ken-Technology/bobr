// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented inbox items for `pnpm demo` and the tests, built from the pages each one points to where the server builds
// them that way: an alert item per series the alerts page shows firing, an eval gate item per undecided verdict of a
// recent run, a judge labels item per judge short of held-out labels, impact from the spend the model page reads, and
// the budget item from the budgets list and its alerts. The kinds only the catalog makes are typed in, with the
// registry's prices; the two bobr applied by itself are changes 41 and 42 in the registry's history. Two are dismissed:
// one by a person, one by bobr (a price change a newer one replaced). The list also says three unmatched ids no route
// sends wait in the review queue. Next to them, what each demo vendor lists, which the vendor page reads and adds
// models from, and each demo model's upstream state. Applying an item writes the registry through its change sets.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { Change, ChangeSet, ModelSpec, RouteVendor } from '../../api/types';
import { setKindObject, writeSetKind } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { money } from '../../lib/format';
import { formatValue, measureWords, windowWords } from '../alerts/alerts';
import { firingAlerts } from '../alerts/fixtures';
import { budgetAlerts } from '../budget/fixtures';
import { budgetList } from '../budgets/fixtures';
import { RUN_ORDER, runs } from '../evals/fixtures.data';
import { runVerdicts } from '../evals/fixtures.verdicts';
import { familyData } from '../families/fixtures';
import { calibrations, judgeObjects } from '../judges/fixtures.data';
import { changeOf, routedAt, storedModels } from '../registry/fixtures';
import { modelUsage } from '../spend/fixtures';
import type { InboxItem } from './types';

type ModelUpstreamState = components['schemas']['ModelUpstreamState'];
type Price = NonNullable<ModelSpec['price']>;

const H = 3600e3;
const ago = (now: Date, hours: number) => new Date(now.getTime() - hours * H).toISOString();
const dateIn = (now: Date, days: number) => new Date(now.getTime() + days * 24 * H).toISOString().slice(0, 10);
const GROUP: Record<string, string> = {
  price_change: 'models', new_version: 'models', limits_change: 'models', retiring: 'models', gone: 'models',
  catalog_review: 'models', family_move: 'models', new_model: 'vendors', source_failing: 'vendors', vendor_key: 'vendors',
  price_drift: 'spend', budget: 'spend', alert: 'quality', eval_gate: 'quality', judge_labels: 'quality', thinking_level: 'config',
};

// A seed is dated hours before now, or at a time another fixture gives.
type Seed = Partial<InboxItem> & Pick<InboxItem, 'id' | 'kind' | 'title' | 'subject' | 'actions'> & ({ hours: number } | { at: string });
const item = (now: Date, s: Seed): InboxItem => {
  const { hours, at: when, ...rest } = s as Seed & { hours?: number; at?: string };
  const at = when ?? ago(now, hours ?? 0);
  return { state: 'open', touches: [], created_at: at, updated_at: at, ...rest, group: GROUP[s.kind] as InboxItem['group'] };
};

// rate writes a price per 1M tokens as the server's titles do: at least two decimals, at most four.
const rate = (v: number) => {
  const [whole, frac = ''] = v.toFixed(4).replace(/0+$/, '').split('.');
  return `$${whole}.${frac.padEnd(2, '0')}`;
};

// priceTitle is the server's price change title (factsPriceTitle): each amount that moved, in the price's order.
function priceTitle(vendor: string, model: string, before: Price, after: Price, hand = false): string {
  const fields = (['input', 'output', 'cache_read', 'cache_write'] as const).filter((f) => before[f] !== after[f]);
  const down = fields.every((f) => (after[f] ?? 0) < (before[f] ?? 0));
  const up = fields.every((f) => (after[f] ?? 0) > (before[f] ?? 0));
  const what = fields.map((f) => `${f.replace('_', ' ')} ${rate(before[f] ?? 0)} -> ${rate(after[f] ?? 0)}`).join(', ');
  return `${vendor} ${down ? 'lowered' : up ? 'raised' : 'changed'} the price of ${model}: ${what} per 1M tokens.${hand ? ' You set this price by hand.' : ''}`;
}

// impact is what an item's model ran over the days its model page reads (the spend the page shows), and what it would
// have cost with the new price at the item's vendor alone (internal/inbox/impact.go); null for a model not added yet.
function impact(model: string, operations: number, vendor?: string, ratio?: number): InboxItem['impact'] {
  const all = modelUsage(model);
  const at = vendor && ratio !== undefined ? modelUsage(model, vendor) : undefined;
  return {
    operations, calls_7d: all.calls, cost_usd_7d: all.cost_usd,
    new_cost_usd_7d: at ? all.cost_usd - at.cost_usd + at.cost_usd * ratio! : null,
  };
}

// opsClock is when an alert started firing as the server writes it: the time on the same UTC day, else the date too.
const opsClock = (t: string, now: Date) => {
  const iso = new Date(t).toISOString();
  return `${iso.slice(0, 10) === now.toISOString().slice(0, 10) ? iso.slice(11, 16) : `${iso.slice(0, 10)} ${iso.slice(11, 16)}`} UTC`;
};
const OPS: Record<string, string> = { '>': 'above', '>=': 'at or above', '<': 'below', '<=': 'at or below' };

// alertItems is one item per series the alerts page shows firing, as the server's inbox words it (opsAlertTitle).
function alertItems(now: Date): InboxItem[] {
  return firingAlerts().map((a) => {
    const { spec } = a;
    const of = a.series ? ` for ${spec.by} ${a.series}` : '';
    const head = `The alert ${a.alert} is firing since ${opsClock(a.since, now)}: ${measureWords(spec.measure)}${of}`;
    const op = OPS[spec.condition.op];
    const window = windowWords(spec.window);
    const change = Math.round(a.value * 10) / 10;
    const title = !spec.compare
      ? `${head} is ${formatValue(a.value, spec.measure)} over ${window}, ${op} ${formatValue(spec.condition.value, spec.measure)}.`
      : `${head} changed ${change >= 0 ? '+' : ''}${change}% against ${spec.compare === 'week' ? `the same ${window} last week` : `the previous ${window}`}, ${op} ${spec.condition.value}%.`;
    const ref = { kind: 'alert', name: a.alert };
    const by = a.series && ['operation', 'model', 'vendor'].includes(spec.by ?? '') ? [{ kind: spec.by!, name: a.series }] : [];
    return item(now, {
      id: `alert:${a.alert}:${a.series}:${Math.floor(Date.parse(a.since) / 1000)}`, kind: 'alert', at: a.since, title,
      subject: ref, touches: [ref, ...by], actions: ['open', 'dismiss'],
    });
  });
}

// evalGateItems is one item per candidate a run of the last 30 days could not decide on, from the run's verdicts, as the
// server words it (internal/inbox/eval_kinds.go): what would settle it, else the verdict's first reason that is not the
// code checks line, nor a judge's line when the gate read the code checks.
function evalGateItems(now: Date): InboxItem[] {
  const out: InboxItem[] = [];
  for (const id of RUN_ORDER) {
    const run = runs[id];
    const finished = run.finished_at ?? run.created_at;
    if (run.kind !== 'run' || run.status !== 'done' || now.getTime() - Date.parse(finished) > 30 * 24 * H || !run.candidates.length) continue;
    const base = run.baseline || run.candidates[0].raw;
    const operation = run.specs.suite?.operation;
    for (const c of run.candidates) {
      const v = runVerdicts[id]?.find((x) => x.candidate === c.raw);
      if (c.raw === base || v?.result !== 'undecided') continue;
      const codeChecks = v.reasons.some((r) => r.code === 'code_checks');
      const reason = v.reasons.find((r) => r.code !== 'code_checks' && !(codeChecks && r.judge));
      const why = v.need_more === 1 ? 'about 1 more case would settle it' : v.need_more ? `about ${v.need_more} more cases would settle it`
        : reason ? reason.text.replace(/\.$/, '') : 'the gate has no answer yet';
      out.push(item(now, {
        id: `eval_gate:${id}:${c.raw}`, kind: 'eval_gate', at: finished,
        title: `The eval run ${id} could not decide on ${c.raw.replace(/^model:/, '')}: ${why}.`,
        subject: { kind: 'eval_run', name: id }, touches: operation ? [{ kind: 'operation', name: operation }] : [], actions: ['open', 'dismiss'],
      }));
    }
  }
  return out;
}

// judgeLabelItems is one item per classify judge whose latest calibration of its version is short of the 30 held-out
// labels a criterion needs, counted as the judge's page counts them (internal/inbox/eval_kinds.go).
function judgeLabelItems(now: Date): InboxItem[] {
  const BAR = 30;
  return judgeObjects.filter((j) => j.spec.kind === 'classify').flatMap((j) => {
    const cal = (calibrations as Record<string, { calibration: { judge_version: number; created_at: string; metrics: { criteria: { held_out: number }[] } } | null }>)[j.name]?.calibration;
    const ref = { kind: 'judge', name: j.name };
    const base: Pick<InboxItem, 'id' | 'kind' | 'subject' | 'touches' | 'actions'> = {
      id: `judge_labels:${j.name}:${j.version}`, kind: 'judge_labels', subject: ref, touches: [ref], actions: ['open', 'dismiss'],
    };
    if (!cal || cal.judge_version !== j.version) {
      return [item(now, { ...base, at: j.updated_at,
        title: `The judge ${j.name} has no calibration yet: it needs ${BAR} held-out labels for each criterion before it can gate.` })];
    }
    const need = Math.max(0, ...cal.metrics.criteria.map((c) => BAR - c.held_out));
    if (!need) return [];
    return [item(now, { ...base, at: cal.created_at, title: `The judge ${j.name} needs ${need} more ${need === 1 ? 'label' : 'labels'} before it can gate.` })];
  });
}

// budgetItem is the item of fake-a-monthly, at its alert level, worded from its row of the budgets list and dated by its
// first threshold, exhausted or over alert in its window, as the server dates it (budgetSince).
function budgetItem(now: Date): InboxItem {
  const name = 'fake-a-monthly';
  const row = budgetList(now).find((b) => b.name === name)!;
  const fired = budgetAlerts(now).filter((a) => a.budget === name && ['threshold', 'exhausted', 'over'].includes(a.kind) && a.window_start === row.window_start)
    .map((a) => a.fired_at).sort()[0];
  const ref = { kind: 'budget', name };
  return item(now, {
    id: `budget:${name}:${row.def_hash}:${Math.floor(Date.parse(row.window_start) / 1000)}`, kind: 'budget',
    ...(fired ? { at: fired } : { hours: 4 }),
    title: `The budget ${name} has used ${Math.floor(row.used * 100 + 1e-9)}% of ${money(row.limit)} this month.`,
    subject: ref, touches: [ref], actions: ['open', 'dismiss'],
  });
}

const LARGE_1_BEFORE: Price = { input: 3, output: 15 };
const LARGE_1_AFTER: Price = { input: 2.4, output: 12, source: 'catalog' };
const SMALL_2_BEFORE: Price = { input: 0.4, output: 1.6 };
const SMALL_2_AFTER: Price = { input: 0.4, output: 1.2, source: 'catalog' };
const SMALL_1_BEFORE: Price = { input: 0.2, output: 0.8 };
const SMALL_1_AFTER: Price = { input: 0.18, output: 0.8, source: 'catalog' };

export function inboxItems(now: Date): InboxItem[] {
  const op = (name: string) => ({ kind: 'operation', name });
  return [
    item(now, {
      id: 'new_version:fake-b/small-1-1214:small-1', kind: 'new_version', hours: 0.7,
      title: 'fake-b lists small-1-1214, which looks like a newer version of small-1 (a guess from its name).',
      subject: { kind: 'model', name: 'small-1' },
      touches: [op('support.classify'), op('lead.fit'), op('support.draft'), { kind: 'group', name: 'support' }],
      actions: ['review_switch', 'add_model', 'dismiss'], guess: true, vendor: 'fake-b', model: 'small-1', vendor_model: 'small-1-1214',
      price_confirmed: false,
      // support.classify, lead.fit and support.draft follow group support's small-1.
      impact: impact('small-1', 3),
    }),
    item(now, {
      id: 'price_change:large-1:fake-a:3f9a0c1b2d4e', kind: 'price_change', hours: 5,
      title: priceTitle('fake-a', 'large-1', LARGE_1_BEFORE, LARGE_1_AFTER, true),
      subject: { kind: 'model', name: 'large-1' }, touches: [op('support.reply'), op('agents.plan')],
      actions: ['apply_price', 'dismiss', 'follow_price'], vendor: 'fake-a', model: 'large-1', vendor_model: 'fake-a/large-1',
      price_before: LARGE_1_BEFORE, price_after: LARGE_1_AFTER, set_by_hand: true,
      // Both amounts drop by a fifth: the fake-a calls cost 0.8 of what they did, the fake-c calls the same.
      impact: impact('large-1', 2, 'fake-a', 0.8),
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
      title: 'fake-a lists fake-a/nimbus-2, a model this project does not use yet.',
      subject: { kind: 'vendor', name: 'fake-a' }, actions: ['add_model', 'dismiss'], vendor: 'fake-a', vendor_model: 'fake-a/nimbus-2',
      price_confirmed: true, price_after: { input: 1, output: 4, source: 'catalog' },
    }),
    item(now, {
      id: 'vendor_key:fake-c:1765800000', kind: 'vendor_key', hours: 3,
      title: "fake-c has refused bobr's key since 14:02 UTC (HTTP 401, 12 calls).",
      subject: { kind: 'vendor', name: 'fake-c' }, touches: [{ kind: 'vendor', name: 'fake-c' }], actions: ['open', 'dismiss'], vendor: 'fake-c',
    }),
    budgetItem(now),
    item(now, {
      id: 'thinking_level:support.classify:small-1:low', kind: 'thinking_level', hours: 6,
      title: 'support.classify takes thinking level low from the project defaults, which small-1 does not take. Calls are sent no thinking level instead.',
      subject: op('support.classify'), touches: [op('support.classify'), { kind: 'model', name: 'small-1' }],
      actions: ['fix_levels', 'dismiss'], model: 'small-1',
    }),
    ...alertItems(now),
    ...evalGateItems(now),
    ...judgeLabelItems(now),
    // bobr's changes 41 and 42 in the registry's history (src/screens/registry/fixtures.ts).
    item(now, {
      id: 'price_change:small-2:fake-b:7c1d2e3f4a5b', kind: 'price_change', hours: 3, state: 'auto_applied',
      title: priceTitle('fake-b', 'small-2', SMALL_2_BEFORE, SMALL_2_AFTER),
      subject: { kind: 'model', name: 'small-2' }, actions: ['undo'], vendor: 'fake-b', model: 'small-2', change_ids: [41],
      price_before: SMALL_2_BEFORE, price_after: SMALL_2_AFTER,
    }),
    item(now, {
      id: 'new_model:fake-b/embed-2', kind: 'new_model', hours: 4, state: 'auto_applied',
      title: 'fake-b lists embed-2, a model this project does not use yet.',
      subject: { kind: 'vendor', name: 'fake-b' }, actions: ['undo'], vendor: 'fake-b', vendor_model: 'embed-2', new_model: 'embed-2',
      price_confirmed: false, change_ids: [42],
    }),
    item(now, {
      id: 'price_drift:fake-a/mid-1:3', kind: 'price_drift', hours: 80, state: 'dismissed', resolved_by: 'ana@example.com',
      title: "fake-a reports charging 14% more than bobr's price for mid-1 over the last 7 days.",
      subject: { kind: 'model', name: 'mid-1' }, actions: [],
    }),
    // No resolved_by: bobr dismissed it when a newer price replaced it.
    item(now, {
      id: 'price_change:small-1:fake-a:1a2b3c4d5e6f', kind: 'price_change', hours: 30, state: 'dismissed',
      title: priceTitle('fake-a', 'small-1', SMALL_1_BEFORE, SMALL_1_AFTER),
      subject: { kind: 'model', name: 'small-1' }, actions: [], vendor: 'fake-a', model: 'small-1', vendor_model: 'fake-a/small-1',
      price_before: SMALL_1_BEFORE, price_after: SMALL_1_AFTER,
    }),
  ];
}

const err = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });
const WEEK = 7 * 24 * H;
const STORED = new Set(['price_change', 'new_version', 'new_model', 'limits_change']); // the kinds the server stores
const BULK = ['apply_price', 'follow_price', 'add_model', 'apply_limits'];
const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

type Listed = components['schemas']['VendorListedModel'];
type Listings = Record<string, Listed[]>;

// ownRate is an entry that bills a rate of its own the vendor's standard price does not give (modelcat.OwnRate).
const ownRate = (v: RouteVendor) => Boolean(v.price) && ((v.lane && v.lane !== 'sync') || Boolean(v.service_tier) || Boolean(v.speed));
const entries = (spec: ModelSpec) => (spec.route ?? []).flatMap((t) => t.vendors ?? []);

// priceAt is what calls at the first entry at vendor bill: its own price, else the model's; undefined when none is there.
function priceAt(spec: ModelSpec, vendor: string): Price | undefined {
  const v = entries(spec).find((e) => e.vendor === vendor);
  return v && (v.price ?? spec.price ?? {});
}

// withPrice is spec with p as what calls at vendor bill, as the server's modelcat.WithPrice writes it: an entry at
// vendor with a price of its own takes p, and so does each entry at vendor that bills the model's price while another
// vendor still bills it too; else the model's own price takes p. Other vendors' bills never change.
function withPrice(spec: ModelSpec, vendor: string, p: Price): ModelSpec {
  const shared = entries(spec).some((v) => !v.price && v.vendor !== vendor);
  const atVendor = entries(spec).some((v) => !v.price && v.vendor === vendor);
  const out = clone(spec);
  for (const v of entries(out)) if (v.vendor === vendor && !ownRate(v) && (v.price || shared)) v.price = { ...p };
  if (atVendor && !shared) out.price = { ...p };
  return out;
}

// buildModel is the model a vendor's listed id becomes, as the server's ModelFromListing builds it, cut down for the
// demo: copied from the model from (its price at vendor carried, not confirmed), else a chat model routed to the vendor
// at the listing's price, or with none. price_confirmed says whether calls bill a price a catalog or list gives.
function buildModel(vendor: string, id: string, listed: Listed, from?: string): { spec: ModelSpec; price_confirmed: boolean } | ReturnType<typeof err> {
  if (from) {
    const was = setKindObject('model', from)?.spec as ModelSpec | undefined;
    if (!was) return err(409, 'conflict', `from names model ${from}, which does not exist`);
    const at = entries(was).find((v) => v.vendor === vendor);
    if (!at) return err(400, 'invalid', `model ${from} has no route entry at ${vendor}: leave from empty to build the model from the catalog`);
    const { family: _family, aliases: _aliases, catalog: _catalog, price: _price, route: _route, ...rest } = was as ModelSpec & { aliases?: unknown };
    const price: Price = { ...(at.price ?? was.price ?? {}), source: 'carried' };
    return { spec: { ...rest, route: [{ vendors: [{ ...at, vendor_model: id, price }] }] }, price_confirmed: false };
  }
  const price: Price | undefined = listed.price ? { ...listed.price, source: 'listing' } : undefined;
  return { spec: { types: ['chat'], route: [{ vendors: [{ vendor, vendor_model: id, ...(price ? { price } : {}) }] }] }, price_confirmed: Boolean(price) };
}

// FAMILIES are the demo's family names: a new model cannot take one.
const FAMILIES = familyData().objects.map((o) => o.name);
const taken = () => new Set([...storedModels().map((m) => m.name), ...FAMILIES]);

// A Plan is the model write one inbox action makes, as the server's action writes it (internal/inbox/actions.go), and
// what the item records after: the new model's name and whether its price is confirmed.
interface Plan { name: string; before?: { version: number; spec: unknown }; after: ModelSpec; reason: string; added?: string; confirmed?: boolean }

// plan is the write of action on it, or the server's refusal: nothing is written.
function plan(it: InboxItem, action: string, listings: Listings): Plan | ReturnType<typeof err> {
  if (action === 'add_model') {
    if (!it.vendor || !it.vendor_model) return err(409, 'conflict', `inbox item "${it.id}" names no vendor and vendor model`);
    const at = routedAt(it.vendor, it.vendor_model);
    if (at) return err(409, 'conflict', `model ${at} already sends ${it.vendor_model} at ${it.vendor}: dismiss this item`);
    const listed = (listings[it.vendor] ?? []).find((l) => l.id === it.vendor_model && l.status !== 'gone');
    if (!listed) return err(409, 'conflict', `${it.vendor} does not list ${it.vendor_model} now: bobr catalog listings --vendor ${it.vendor} shows what it lists`);
    const name = nameOf(it.vendor_model, undefined, it.vendor, taken());
    if (typeof name !== 'string') return { ...name, status: 409 };
    const built = buildModel(it.vendor, it.vendor_model, listed, it.kind === 'new_version' ? it.model : undefined);
    if ('status' in built) return { ...built, status: 409 };
    return { name, after: built.spec, reason: `add ${name} from ${it.vendor} (from the inbox)`, added: name, confirmed: built.price_confirmed };
  }
  const model = it.model ?? '';
  const before = setKindObject('model', model);
  if (!before) return err(409, 'conflict', `model ${model} no longer exists; dismiss the item instead`);
  const spec = before.spec as ModelSpec;
  if (action === 'apply_limits') {
    const value = (v: string) => (v === 'true' || v === 'false' ? v === 'true' : Number(v));
    const caps = Object.fromEntries((it.changes ?? []).filter((c) => c.after !== '').map((c) => [c.field, value(c.after)]));
    return { name: model, before, after: { ...spec, capabilities: { ...spec.capabilities, ...caps } }, reason: `apply the new limits of ${model} (from the inbox)` };
  }
  const vendor = it.vendor ?? '';
  const current = priceAt(spec, vendor);
  if (!current) return err(409, 'conflict', `model ${model} no longer routes to ${vendor}; dismiss the item instead`);
  const follow = action === 'follow_price';
  const { source: _source, ...amounts } = it.price_after ?? {};
  const source = follow ? 'catalog' : current.source;
  return {
    name: model, before, after: withPrice(spec, vendor, { ...amounts, ...(source ? { source } : {}) }),
    reason: follow ? `follow the ${vendor} price of ${model} (from the inbox)` : `apply the new ${vendor} price to ${model} (from the inbox)`,
  };
}

// preview is the change a plan would make, with id 0, as a dry run answers it.
const preview = (p: Plan, note: string, now: string): Change => ({
  id: 0, project: 'demo', kind: 'model', name: p.name, version: (p.before?.version ?? 0) + 1,
  before: (p.before?.spec ?? null) as Change['before'], after: p.after as unknown as Change['after'], reason: note || p.reason,
  actor: 'ana@example.com', actor_kind: 'user', created_at: now,
});

// applied is an item after its action: its change, the model it added, and Undo (beside Review switch when it had it).
function applied(it: InboxItem, p: Plan, change: Change | undefined, now: string): InboxItem {
  return {
    ...it, state: 'applied', updated_at: now, resolved_by: 'ana@example.com', change_ids: change ? [...(it.change_ids ?? []), change.id] : it.change_ids,
    new_model: p.added ?? it.new_model, ...(p.added ? { price_confirmed: p.confirmed } : {}),
    actions: it.actions.includes('review_switch') ? ['review_switch', 'undo'] : ['undo'],
  };
}

// undoItem writes back what each of the item's changes replaced, newest first, as the server's undo does: a model the
// item added goes. A change of an object something changed after it refuses the whole undo, and nothing is written.
function undoItem(it: InboxItem): Change[] | ReturnType<typeof err> {
  const ids = [...(it.change_ids ?? [])].sort((a, b) => b - a);
  const writes = [];
  for (const id of ids) {
    const c = changeOf(id);
    if (!c) return err(404, 'not_found', `change ${id} does not exist`);
    const live = setKindObject(c.kind, c.name);
    if ((live?.version ?? 0) !== (c.after === null ? 0 : c.version)) {
      return err(409, 'conflict', `${c.kind} ${c.name} changed after change ${id}: undoing inbox item "${it.id}" would undo that too; revert change ${id} from History to undo both`);
    }
    writes.push({ kind: c.kind, name: c.name, spec: c.before ?? null, revertOf: id });
  }
  const note = `undo ${it.title.replace(/\.$/, '')} (from the inbox)`;
  return writeSetKind(`Undo ${it.id}`, note, writes).changes;
}

// inboxRoutes answers the list, dismiss, act and act-many from one store of its own, so each test starts fresh. A dismissed
// item offers no actions; a restored one gets back the actions it had, as on the server. One that was
// dismissed before the store saw it comes back with Open and Dismiss, as the server's derived kinds do. Act and act-many
// write the registry's models through its change sets, so an applied item's change is in History and undoes from there.
// An add reads the vendor's list, listings, whose ids a model added from it routes from then on (listedNow).
export function inboxRoutes(seed?: InboxItem[], listings: Listings = listedBy(new Date())): FixtureRoute[] {
  const store = { items: seed ?? inboxItems(new Date()) };
  const kept = new Map<string, InboxItem['actions']>(); // the actions of each dismissed item
  const OPEN_ACTIONS: InboxItem['actions'] = ['open', 'dismiss'];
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
        const note = req.headers['X-Bobr-Reason'] ?? '';
        if (action === 'undo') {
          const changes = undoItem(it);
          if (!Array.isArray(changes)) return changes;
          Object.assign(it, { state: 'undone', actions: [], updated_at: now, resolved_by: 'ana@example.com' });
          return { body: { item: it, changes, warnings: [] } };
        }
        if (action === 'release_source') {
          // A release writes no registry change, so the applied item has nothing to undo.
          Object.assign(it, { state: 'applied', updated_at: now, resolved_by: 'ana@example.com', actions: [] });
          return { body: { item: it, changes: [], warnings: [] } };
        }
        const p = plan(it, action, listings);
        if ('status' in p) return p;
        // A model that bills the new price already makes no change: the item is applied with none.
        const changes = p.before && same(p.before.spec, p.after) ? [] : writeSetKind('', '', [{ kind: 'model', name: p.name, spec: p.after, reason: note || p.reason }]).changes;
        Object.assign(it, applied(it, p, changes[0], now));
        return { body: { item: it, changes, warnings: [] } };
      },
    },
    {
      // act-many applies each pick's action as one change set, as the server does: every pick checked first, all
      // or none, refused when two picks change one model. A dry run answers the same with ids 0 and writes nothing.
      method: 'POST', path: '/admin/v1/inbox/act-many',
      reply: (req: ApiRequest) => {
        const { acts = [] } = JSON.parse(req.body ?? '{}') as { acts?: { id: string; action: string }[] };
        if (!acts.length || acts.length > 200) return err(400, 'invalid', 'acts must list 1 to 200 items');
        if (acts.some((a) => !BULK.includes(a.action))) return err(400, 'invalid', `action must be one of ${BULK.join(', ')}`);
        const dry = req.query.get('dry_run') === 'true';
        const note = req.headers['X-Bobr-Reason'] ?? '';
        const owner = new Map<string, string>(); // model -> the item that writes it
        const planned: { it: InboxItem; p: Plan }[] = [];
        for (const a of acts) {
          const it = store.items.find((i) => i.id === a.id);
          if (!it) return err(404, 'not_found', `no inbox item "${a.id}"`);
          if (it.state !== 'open') return err(409, 'conflict', `inbox item "${a.id}" is ${it.state}: ${a.action} takes an item that is open`);
          if (!(it.actions as string[]).includes(a.action)) {
            return err(409, 'conflict', `inbox item "${a.id}" does not offer ${a.action}; it offers ${it.actions.join(', ') || 'nothing'}`);
          }
          const p = plan(it, a.action, listings);
          if ('status' in p) return p;
          const other = owner.get(p.name);
          if (other) return err(400, 'invalid', `inbox items "${other}" and "${a.id}" both change model ${p.name}; tick one of them`);
          owner.set(p.name, a.id);
          planned.push({ it, p });
        }
        const now = new Date().toISOString();
        const title = `Apply ${acts.length} inbox items`;
        if (dry) {
          const changes = planned.map(({ p }) => preview(p, note, now));
          const set: ChangeSet | null = acts.length >= 2
            ? { id: 0, project: 'demo', title, note, actor: 'ana@example.com', actor_kind: 'user', size: acts.length, created_at: now } : null;
          return { body: { items: planned.map(({ it, p }, i) => applied(it, p, changes[i], now)), changes, change_set: set, warnings: [] } };
        }
        const { set, changes } = writeSetKind(title, note, planned.map(({ p }) => ({ kind: 'model', name: p.name, spec: p.after, reason: note || p.reason })));
        const items = planned.map(({ it, p }, i) => Object.assign(it, applied(it, p, changes[i], now)));
        return { body: { items, changes, change_set: set, warnings: [] } };
      },
    },
  ];
}

// upstreamModels is GET /admin/v1/upstream/models: each registry model, by name, with its upstream state from items, as
// the server reads it (internal/api/upstream_state.go). Retiring comes first, then a newer version: the newest open
// new_version item, or one a person or bobr applied, or bobr closed, while another model sends the newer id (the demo's
// new_version items are about small-1, which group support names). Then an open price change, else up to date. price
// says how the price at the model's first route entry is kept: following a vendor, not confirmed, none, or set by hand.
export function upstreamModels(items: InboxItem[]): ModelUpstreamState[] {
  const newest = [...items].sort((x, y) => y.updated_at.localeCompare(x.updated_at));
  const first = (pick: (i: InboxItem) => boolean, model: string) => newest.find((i) => i.model === model && pick(i));
  return storedModels().map(({ name, spec }) => {
    const row: ModelUpstreamState = {
      model: name, state: 'up_to_date', item_id: '', retires_at: '', newer: '', vendor: '', new_model: '', ...upstreamPrice(spec),
    };
    const retiring = first((i) => i.kind === 'retiring', name);
    const newer = first((i) => i.kind === 'new_version' && i.state === 'open', name)
      ?? first((i) => i.kind === 'new_version' && (i.state === 'applied' || i.state === 'auto_applied' || (i.state === 'dismissed' && !i.resolved_by))
        && routedAt(i.vendor ?? '', i.vendor_model ?? '', name) !== '', name);
    const priced = first((i) => i.kind === 'price_change' && i.state === 'open', name);
    if (retiring) Object.assign(row, { state: 'retiring', retires_at: retiring.due ?? '' });
    else if (newer) {
      Object.assign(row, { state: 'newer_version', newer: newer.vendor_model ?? '', vendor: newer.vendor ?? '', item_id: newer.state === 'open' ? newer.id : '',
        new_model: routedAt(newer.vendor ?? '', newer.vendor_model ?? '', name) });
    } else if (priced) Object.assign(row, { state: 'price_changed', item_id: priced.id });
    return row;
  });
}

// upstreamPrice is how the price calls at a model's first route entry bill is kept (the server's upstreamPrice).
function upstreamPrice(spec: ModelSpec): Pick<ModelUpstreamState, 'price' | 'price_vendor'> {
  const vendor = entries(spec)[0]?.vendor;
  const p = vendor ? priceAt(spec, vendor) ?? {} : {};
  const { source, source_url: _url, as_of: _asOf, ...amounts } = p as Price & { source_url?: string; as_of?: string };
  if (!vendor || !Object.values(amounts).some((v) => v !== undefined && v !== null && v !== 0 && v !== false && !(Array.isArray(v) && !v.length))) {
    return { price: 'none', price_vendor: '' };
  }
  if (source === 'catalog' || source === 'listing') return { price: 'follows', price_vendor: vendor };
  if (source === 'carried') return { price: 'not_confirmed', price_vendor: vendor };
  return { price: 'set_by_hand', price_vendor: '' };
}

// upstreamModelRoutes answers each model's upstream state from the items items gives: the demo's inbox store.
export function upstreamModelRoutes(items: () => InboxItem[] = () => inboxItems(new Date())): FixtureRoute[] {
  return [{ method: 'GET', path: '/admin/v1/upstream/models', reply: () => ({ body: { models: upstreamModels(items()) } }) }];
}

type AddRequest = components['schemas']['AddVendorModelsRequest'];
type AddResult = components['schemas']['AddVendorModelsResult'];

// listedBy is what each demo vendor lists, as the server would answer it: consistent with the demo's routes
// (fake-a/large-1, large-1-b, ...), their prices, and the inbox items (fake-a/nimbus-2 new, small-1-1214 new at
// fake-b, large-1's lower price at fake-a, mid-1 retiring, small-2's lower price at fake-b and embed-2, which bobr
// added).
function listedBy(now: Date): Listings {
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
      l('embed-2', 'embed-2', 'in_use', 4),
      l('large-1-b', 'large-1', 'in_use', 24 * 90),
      l('mid-1-b', 'mid-1', 'in_use', 24 * 90),
      l('small-1-1214', '', 'new', 0.7, { input: 0.2, output: 0.8 }, 128000),
      l('small-1-b', 'small-1', 'in_use', 24 * 90),
      l('small-2-b', 'small-2', 'in_use', 24 * 90, { input: 0.4, output: 1.2 }),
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

// NEW_FOR is how long an id counts as new after the vendor first lists it (modelcat.listedNewFor).
const NEW_FOR = 7 * 24 * H;

// listedNow is a listed id as the server reads it (modelcat.VendorListedModels): the model whose route sends it now,
// and its state from that. A gone id stays gone. One a model routes is retiring as its listing says, waits on a price
// while an open price change of that model at the vendor does (as the listing says when items is not given), else is
// in use; one nothing routes is new for 7 days after the vendor first listed it, else available. So an id whose add
// was undone is free again.
function listedNow(vendor: string, l: Listed, now: Date, items?: () => InboxItem[]): Listed {
  if (l.status === 'gone') return l;
  const model = routedAt(vendor, l.id);
  const waits = items
    ? items().some((i) => i.kind === 'price_change' && i.state === 'open' && i.vendor === vendor && i.model === model)
    : l.status === 'price_changed' && l.model === model;
  const status: Listed['status'] = !model ? (now.getTime() - Date.parse(l.first_seen) < NEW_FOR ? 'new' : 'available')
    : l.status === 'retiring' && l.model === model ? 'retiring' : waits ? 'price_changed' : 'in_use';
  return { ...l, model, status };
}

// vendorModelRoutes answers GET and POST /admin/v1/upstream/vendors/<name>/models from store: a real add writes each
// model into the registry as the server builds it (from a model of the project, or from the listing), as one change set
// titled "Add <N> models from <vendor>" for two or more. A list reads each id's model and state from the registry then
// (listedNow), so an added id is "in_use" by its new model, as the server's next list would say, until the add is
// undone; items are the inbox items an open price change waits in.
export function vendorModelRoutes(now = new Date(), store: Listings = listedBy(now), items?: () => InboxItem[]): FixtureRoute[] {
  const path = /^\/admin\/v1\/upstream\/vendors\/([^/]+)\/models$/;
  return [
    {
      method: 'GET', path,
      reply: (_req, m) => {
        const vendor = decodeURIComponent(m![1]);
        const models = (store[vendor] ?? []).map((l) => listedNow(vendor, l, now, items));
        const why = NOT_LISTED[vendor];
        return { body: { vendor, listed_at: models.length ? ago(now, LISTED_HOURS[vendor] ?? 0.2) : null, models, ...(why ? { not_listed: why } : {}) } };
      },
    },
    {
      method: 'POST', path,
      reply: (req, m) => {
        const vendor = decodeURIComponent(m![1]);
        const list = (store[vendor] ?? []).map((l) => listedNow(vendor, l, now, items));
        const wanted = (JSON.parse(req.body ?? '{}') as AddRequest).models ?? [];
        if (!wanted.length || wanted.length > 50) return err(400, 'invalid', `models holds ${wanted.length} ids; send 1 to 50`);
        const names = taken();
        const built: { name: string; listed: Listed; spec: ModelSpec; confirmed: boolean }[] = [];
        for (const e of wanted) {
          const l = list.find((x) => x.id === e.id && x.status !== 'gone');
          if (!l) return err(404, 'not_found', `${vendor} does not list ${e.id} now: bobr catalog listings --vendor ${vendor} shows what it lists`);
          const name = nameOf(e.id, e.name, vendor, names);
          if (typeof name !== 'string') return name;
          if (e.from && !list.some((x) => x.model === e.from)) {
            return err(400, 'invalid', `model ${e.from} has no route entry at ${vendor}: leave from empty to build the model from the catalog`);
          }
          if (built.some((c) => c.name === name)) return err(400, 'invalid', `two of the models would be named ${name}: give one a name`);
          const b = buildModel(vendor, e.id, l, e.from);
          if ('status' in b) return b;
          // A price copied from another model is not confirmed; one from the list is, and no price is not.
          built.push({ name, listed: l, spec: b.spec, confirmed: b.price_confirmed });
        }
        const created: AddResult['created'] = built.map((c) => ({ name: c.name, vendor_model: c.listed.id, price_confirmed: c.confirmed }));
        const reason = req.headers['X-Bobr-Reason'] ?? '';
        const title = `Add ${built.length} models from ${vendor}`;
        const writes = built.map((c) => ({ kind: 'model', name: c.name, spec: c.spec, reason: reason || `add ${c.name} from ${vendor}` }));
        if (req.query.get('dry_run') === 'true') {
          const at = new Date().toISOString();
          const changes = writes.map((w): Change => ({
            id: 0, project: 'demo', kind: 'model', name: w.name, version: 1, before: null, after: w.spec as unknown as Change['after'], reason: w.reason,
            actor: 'ana@example.com', actor_kind: 'user', created_at: at,
          }));
          const set: ChangeSet | null = built.length >= 2
            ? { id: 0, project: 'demo', title, note: reason, actor: 'ana@example.com', actor_kind: 'user', size: built.length, created_at: at } : null;
          return { body: { created, change_set: set, changes } satisfies AddResult };
        }
        const { set, changes } = writeSetKind(title, reason, writes);
        return { body: { created, change_set: set, changes } satisfies AddResult };
      },
    },
  ];
}

// listedCount is how many ids vendor lists now, gone ones left out: what the vendors source says it listed.
export function listedCount(vendor: string): number {
  return (listedBy(new Date())[vendor] ?? []).filter((l) => l.status !== 'gone').length;
}

// The settings whose model does not take their thinking level, as GET /admin/v1/thinking/mismatches
// answers them: support.classify takes the project's low on small-1, which has no thinking control, and
// agents.plan's max is sent high on large-1. lead.fit (on small-1 from group support, sent to fake-b alone as its
// vendors say) and search.embed (on embed-1) take the project's low on a model with no thinking control too.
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
      sent: [{ vendor: 'fake-b', vendor_model: 'small-1-b', tier: 0, level: '' }],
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

// levelItems are the demo's inbox items for the operations the mismatches list names beside support.classify, added
// to the demo only (the tests count the others): agents.plan, whose max large-1 sends high, and lead.fit and
// search.embed, which take the project's low on a model with no thinking control. The server raises one item for each.
export function levelItems(now: Date): InboxItem[] {
  const runs = [
    { name: 'agents.plan', model: 'large-1', hours: 7, level: 'max',
      title: 'agents.plan asks for thinking level max, which large-1 does not take. Calls are sent high instead.' },
    ...[{ name: 'lead.fit', model: 'small-1', hours: 8 }, { name: 'search.embed', model: 'embed-1', hours: 9 }].map((r) => ({
      ...r, level: 'low',
      title: `${r.name} takes thinking level low from the project defaults, which ${r.model} does not take. Calls are sent no thinking level instead.`,
    })),
  ];
  return runs.map(({ name, model, hours, level, title }) => {
    const at = ago(now, hours);
    return {
      id: `thinking_level:${name}:${model}:${level}`, kind: 'thinking_level', group: 'config', state: 'open', title,
      subject: { kind: 'operation', name }, touches: [{ kind: 'operation', name }, { kind: 'model', name: model }],
      actions: ['fix_levels', 'dismiss'], model, created_at: at, updated_at: at,
    };
  });
}

// heldItem is the demo's held catalog source: demo, whose run 7 the review queue's guard items 31 (a price) and 32
// (its size) hold. Added to the demo only, as levelItems are (the tests count the others).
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

// demoItems is the one array of items the demo's inbox serves and changes: the upstream states and each vendor's last
// change seen read it too, so they follow what a person applies or dismisses.
export const demoItems: InboxItem[] = [...inboxItems(new Date()), ...levelItems(new Date()), heldItem(new Date())];

// LISTINGS are the demo vendors' lists, shared by the vendor page and the inbox: a model added from either takes its id.
const LISTINGS = listedBy(new Date());

export const fixtures: FixtureRoute[] = [
  ...inboxRoutes(demoItems, LISTINGS), ...vendorModelRoutes(new Date(), LISTINGS, () => demoItems), ...upstreamModelRoutes(() => demoItems),
  ...levelRoutes(),
];
