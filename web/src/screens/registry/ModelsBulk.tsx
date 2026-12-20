// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Models list's bulk actions. Each opens a drawer on the ticked models; its review is the server's own
// dry run of one change set (POST /admin/v1/change-sets), so a bulk edit is one entry in history.
import { type ReactElement, useState } from 'react';
import { type ApiCheck, ApiError } from '../../api/client';
import type { ApiObject, ModelSpec } from '../../api/types';
import { type BulkResult, deleteWrite, howMany, type SendOptions, sendWrites, specWrite } from '../../lib/changeSets';
import { andList, code } from '../../lib/describeChange';
import { count } from '../../lib/format';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { ChangeLine } from '../../ui/ChangeLine';
import { renameAction } from '../../ui/RenameDrawer';
import { replaceAction } from '../replace/links';
import { Choice, type ChoiceOption, PickedNames } from './bulkFields';
import { limitsAction, vendorsAction } from './ModelRouteBulk';
import type { Price } from './price';
import { type Registry, specOf } from './registry';

// A price follows the vendor when the catalog or a vendor's list set it: the server's upstream pass keeps those
// current. A price carried from another model when this one was added is kept current too, but no catalog has
// confirmed it yet: the list marks it (priceKeeping). No source, or manual, is a person's, which bobr never changes
// without asking.
const FOLLOWS = new Set(['catalog', 'listing', 'carried']);
const follows = (p: Price) => FOLLOWS.has(p.source ?? '');

// pricesOf is every price a source belongs to: the model's own, and each route entry's own, in every lane.
function pricesOf(m: ModelSpec): Price[] {
  const own = m.price ? [m.price] : [];
  return [...own, ...(m.route ?? []).flatMap((t) => (t.vendors ?? []).flatMap((rv) => (rv.price ? [rv.price] : [])))];
}

export type Keeping = 'follow' | 'hand' | 'mixed' | 'unconfirmed' | 'none';

// priceKeeping is how a model's prices are kept: one of them copied from another model and not confirmed yet, all
// follow the vendor, all set by hand, some of each, or no price.
export function priceKeeping(m: ModelSpec): Keeping {
  const all = pricesOf(m);
  if (!all.length) return 'none';
  if (all.some((p) => p.source === 'carried')) return 'unconfirmed';
  const n = all.filter(follows).length;
  return n === all.length ? 'follow' : n === 0 ? 'hand' : 'mixed';
}

// KEEPING_WORDS is the line the list shows under a price.
export const KEEPING_WORDS: Record<Exclude<Keeping, 'none'>, string> = {
  follow: 'follows vendor prices', hand: 'set by hand', mixed: 'partly set by hand', unconfirmed: 'price not confirmed',
};

// UNCONFIRMED_TEXT says what a price not confirmed is: the list's pill tip and the line under the model's Price card.
export const UNCONFIRMED_TEXT = 'Copied from another model when this one was added, and not confirmed: no catalog lists a price for it yet.';

// Source is what a bulk edit sets a price's source to: the catalog's, or a person's.
type Source = 'catalog' | 'manual';

// withPriceSource is m with each of its prices kept as asked. To catalog, a price set by hand turns to the
// catalog's and one that follows already stays; to manual, a price that follows turns to a person's. It adds no
// price where there is none: an entry with a price of its own bills it instead of the model's.
export function withPriceSource(m: ModelSpec, to: Source): ModelSpec {
  const keep = (p: Price): Price => ((to === 'catalog') === follows(p) ? p : { ...p, source: to });
  return {
    ...m,
    ...(m.price ? { price: keep(m.price) } : {}),
    route: (m.route ?? []).map((t) => ({ ...t, vendors: (t.vendors ?? []).map((rv) => (rv.price ? { ...rv, price: keep(rv.price) } : rv)) })),
  };
}

// keepingLine says how the picked models keep their prices now: "Now 2 follow vendor prices and 1 has no price."
function keepingLine(picked: ApiObject[]): string {
  const n = (k: Keeping) => picked.filter((o) => priceKeeping(specOf<ModelSpec>(o)) === k).length;
  const say = (k: Keeping, one: string, more: string) => (n(k) ? [`${count(n(k))} ${n(k) === 1 ? one : more}`] : []);
  return `Now ${andList([
    ...say('follow', 'follows vendor prices', 'follow vendor prices'),
    ...say('hand', 'is set by hand', 'are set by hand'),
    ...say('mixed', 'is partly set by hand', 'are partly set by hand'),
    ...say('unconfirmed', 'has a copied price not yet confirmed', 'have copied prices not yet confirmed'),
    ...say('none', 'has no price', 'have no price'),
  ])}.`;
}

// noPrice is the review's line for a model with no price. Nothing is sent for it, so the server's dry run
// cannot name it: the drawer adds the line to the warnings, which the review shows under "bobr warns".
const noPrice = (o: ApiObject): ApiCheck => ({ name: 'no_price', ok: false, advisory: true, message: `model ${code(o.name)} has no price, so nothing changes for it.` });

const SOURCES: ChoiceOption<Source>[] = [
  { value: 'catalog', label: 'Follow vendor prices', hint: "bobr keeps each price up to date with the vendor's, as the upstream settings say." },
  { value: 'manual', label: 'Set by hand', hint: 'bobr never changes these prices without asking.' },
];

function PricesDrawer({ picked, onClose, onApplied }: ActionProps<ApiObject>): ReactElement {
  const [to, setTo] = useState<Source>('catalog');
  const bare = picked.filter((o) => priceKeeping(specOf<ModelSpec>(o)) === 'none');
  const priced = picked.filter((o) => !bare.includes(o));
  const unlinked = priced.filter((o) => !specOf<ModelSpec>(o).catalog);
  const title = to === 'catalog'
    ? `Follow vendor prices on ${howMany(priced.length, 'model')}`
    : `Set the prices of ${howMany(priced.length, 'model')} by hand`;
  const write = sendWrites(priced.map((o) => specWrite(o, withPriceSource(specOf<ModelSpec>(o), to))), title);
  const send = async (o: SendOptions): Promise<BulkResult> => {
    const res = await write(o);
    return bare.length ? { ...res, warnings: [...(res.warnings ?? []), ...bare.map(noPrice)] } : res;
  };
  return (
    <BulkDrawer title="Follow vendor prices" noun={howMany(picked.length, 'model')} send={send} onClose={onClose}
      problem={priced.length ? undefined : "None of these models has a price. Set one on the model's page first."}
      onApplied={(res) => onApplied(res, to === 'catalog'
        ? `Set ${howMany(res.changes.length, 'model')} to follow vendor prices.`
        : `Set the prices of ${howMany(res.changes.length, 'model')} by hand.`)}>
      <PickedNames label="Models" names={picked.map((o) => o.name)} />
      <Choice label="Their prices" value={to} onChange={(v) => setTo(v)} options={SOURCES} />
      <p className="mb-hint">{keepingLine(picked)}</p>
      {to === 'catalog' && unlinked.length > 0 && (
        <p className="mb-hint">
          <ChangeLine text={`${andList(unlinked.map((o) => code(o.name)))} ${unlinked.length === 1 ? 'is' : 'are'} not linked to the catalog, so no vendor price reaches ${unlinked.length === 1 ? 'it' : 'them'} yet.`} />
        </p>
      )}
    </BulkDrawer>
  );
}

// USED is how the server words each model a delete leaves named ("model large-1 is still used by operation
// agents.plan"), one sentence per model, joined by "; ".
const USED = / is still used by /g;

// withAdvice adds what to do to the server's refusal of a delete of a model still used: replace it everywhere
// first. Any other error, a version conflict included, stays as it is.
function withAdvice(e: unknown): unknown {
  if (!(e instanceof ApiError) || e.code !== 'conflict') return e;
  const n = e.message.match(USED)?.length ?? 0;
  if (n === 0) return e;
  const advice = n > 1 ? 'Replace each one everywhere first.' : 'Replace it everywhere first.';
  return new ApiError(e.status, e.code, `${e.message.replace(/\.$/, '')}. ${advice}`, e.kind, e.checks);
}

function DeleteDrawer({ picked, onClose, onApplied }: ActionProps<ApiObject>): ReactElement {
  const noun = howMany(picked.length, 'model');
  const write = sendWrites(picked.map(deleteWrite), `Delete ${noun}`);
  const send = async (o: SendOptions): Promise<BulkResult> => {
    try {
      return await write(o);
    } catch (e) {
      throw withAdvice(e);
    }
  };
  return (
    <BulkDrawer title="Delete" noun={noun} send={send} danger onClose={onClose}
      applyLabel={(n) => `Delete ${howMany(n, 'model')}`}
      onApplied={(res) => onApplied(res, `Deleted ${howMany(res.changes.length, 'model')}.`)}>
      <PickedNames label="Models" names={picked.map((o) => o.name)} />
      <p className="mb-hint">Each model's history stays. bobr refuses to delete a model that an operation, a group, an override, a budget or another object still names, and says which.</p>
    </BulkDrawer>
  );
}

// modelActions are the Models list's bulk actions, in the bar's order. A later action adds its line here and
// its drawer beside it.
export function modelActions(r: Registry): ListAction<ApiObject>[] {
  return [
    replaceAction,
    vendorsAction(r),
    limitsAction,
    { key: 'prices', label: 'Follow vendor prices', icon: 'spend', Drawer: PricesDrawer },
    renameAction<ApiObject>({ target: (o) => ({ kind: 'model', name: o.name }) }),
    { key: 'delete', label: 'Delete', icon: 'trash', danger: true, Drawer: DeleteDrawer },
  ];
}
