// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An item's actions, in the order the item lists them (the first is the main one). ACTIONS has one line
// per action the API names; a line that is undefined draws nothing yet. Every row also gets Open when
// nothing else it draws leads anywhere.
import { type ReactNode, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { SendOptions } from '../../lib/changeSets';
import { reloadKinds } from '../../lib/objects';
import { Button } from '../../ui/kit';
import { ActButton, type ActName } from './ActAction';
import { FixLevelsAction } from './FixLevels';
import { openHref, openLabel, replaceHref } from './links';
import { ReleaseAction } from './Release';
import type { InboxActManyResult, InboxItem } from './types';

export interface ActionProps {
  item: InboxItem;
  canChange: boolean; // the person has the change role
  notify(text: string, undo?: () => Promise<void>, link?: { href: string; label: string }): void; // the status line over the table; its Undo runs undo, then reads again; link is a button beside it
  done(): void; // the item moved on: read the list and the count again
}
export type ActionButton = (p: ActionProps) => ReactNode;

// dismissItems is POST /admin/v1/inbox/dismiss: all of ids or none. undo restores dismissed items.
export function dismissItems(ids: string[], undo?: boolean): Promise<InboxItem[]> {
  return api.send<{ items: InboxItem[] }>('POST', '/admin/v1/inbox/dismiss', undo ? { ids, undo: true } : { ids }).then((r) => r.items);
}

// failed is what the status line says when a request is refused.
export function failed(e: unknown): string {
  return e instanceof ApiError ? e.message : 'Something went wrong. Nothing changed.';
}

// BULK_ACTIONS are the actions Apply carries out on many items at once: each writes one object on the server.
export const BULK_ACTIONS: readonly ActName[] = ['apply_price', 'follow_price', 'add_model', 'apply_limits'];

// firstWrite is the item's first action when Apply carries it out; an item whose first action opens a page or is
// the web app's own write has none, and Apply leaves it out.
export function firstWrite(it: InboxItem): ActName | undefined {
  const a = it.actions[0];
  return BULK_ACTIONS.find((b) => b === a);
}

// actMany is POST /admin/v1/inbox/act-many: every act as one change set, all or none. A dry run writes nothing;
// a real write reads again every shared list of a kind it wrote.
export async function actMany(acts: { id: string; action: ActName }[], o: SendOptions): Promise<InboxActManyResult> {
  const res = await api.send<InboxActManyResult>('POST', '/admin/v1/inbox/act-many', { acts }, { dryRun: o.dryRun, reason: o.reason, onBehalfOf: o.onBehalfOf });
  if (!o.dryRun) reloadKinds(res.changes.map((c) => c.kind));
  return res;
}

function OpenAction({ item }: ActionProps) {
  const to = openHref(item);
  return to ? <a className="btn out sm" href={to}>{openLabel(item)}</a> : null;
}

function ReviewSwitch({ item }: ActionProps) {
  return <a className="btn out sm" href={replaceHref(item)}>Review switch</a>;
}

// DismissAction is held while its request runs, so a second click sends nothing.
function DismissAction({ item, canChange, notify, done }: ActionProps) {
  const [busy, setBusy] = useState(false);
  if (!canChange) return null;
  const run = async () => {
    setBusy(true);
    try {
      await dismissItems([item.id]);
    } catch (e) {
      notify(failed(e));
      return;
    } finally {
      setBusy(false);
    }
    notify('1 dismissed. It is under Dismissed.', () => dismissItems([item.id], true).then(() => undefined));
    done();
  };
  return <Button size="sm" variant="ghost" disabled={busy} onClick={() => void run()}>Dismiss</Button>;
}

export const ACTIONS: Record<string, ActionButton | undefined> = {
  apply_price: ActButton('apply_price'),
  follow_price: ActButton('follow_price'),
  add_model: ActButton('add_model'),
  apply_limits: ActButton('apply_limits'),
  undo: ActButton('undo'),
  open: OpenAction,
  review_switch: ReviewSwitch,
  dismiss: DismissAction,
  fix_levels: FixLevelsAction,
  release_source: ReleaseAction,
};

// WRITES are the actions only a person with the change role is drawn: the writes, and Review switch, whose
// Replace page needs that role too. For anyone else they draw nothing, so they do not count as leading
// anywhere: a read person still gets Open.
const WRITES = new Set(['apply_price', 'follow_price', 'add_model', 'apply_limits', 'undo', 'dismiss', 'fix_levels', 'review_switch']);

export function ItemActions(p: ActionProps) {
  const drawn = p.item.actions.flatMap((a) => {
    const Draw = ACTIONS[a];
    return Draw && (p.canChange || !WRITES.has(a)) ? [[a, Draw] as const] : [];
  });
  // Dismiss comes last, after every action that does something.
  drawn.sort(([a], [b]) => Number(a === 'dismiss') - Number(b === 'dismiss'));
  // Dismiss alone (or nothing) leaves the row a dead end: Open leads to what it is about, first, as the
  // row's main action.
  const leads = drawn.some(([a]) => a !== 'dismiss');
  return (
    <div className="ib-acts">
      {!leads && <OpenAction {...p} />}
      {drawn.map(([a, Draw]) => <Draw key={a} {...p} />)}
    </div>
  );
}
