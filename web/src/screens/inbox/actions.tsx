// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An item's actions, in the order the item lists them (the first is the main one). ACTIONS has one line
// per action the API names; a line that is undefined draws nothing yet. Every row also gets Open when
// nothing else it draws leads anywhere.
import { type ReactNode, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { SendOptions } from '../../lib/changeSets';
import { count } from '../../lib/format';
import { reloadKinds } from '../../lib/objects';
import { navigate } from '../../shell/route';
import { Button } from '../../ui/kit';
import { dismissToast, toast } from '../../ui/Toast';
import { ActButton, type ActName } from './ActAction';
import { FixLevelsAction } from './FixLevels';
import { openHref, openLabel, replaceHref } from './links';
import { ReleaseAction } from './Release';
import type { InboxActManyResult, InboxItem } from './types';

export interface ActionProps {
  item: InboxItem;
  canChange: boolean; // the person has the change role
  // What the action did, which the page says in a toast: undo is the toast's Undo, link the page the change leads
  // on to, and tone 'fail' a refusal, worded by notDone. A page builds it with notifyToast.
  notify(text: string, undo?: () => Promise<void>, link?: { href: string; label: string }, tone?: 'fail'): void;
  done(): void; // the item moved on: read the list and the count again
  // outline: the box asks for outlines (ItemActions outline), so the item's first action, which its own file
  // draws filled, is an outline button too.
  outline?: boolean;
}
export type ActionButton = (p: ActionProps) => ReactNode;

// dismissItems is POST /admin/v1/inbox/dismiss: all of ids or none. undo restores dismissed items.
export function dismissItems(ids: string[], undo?: boolean): Promise<InboxItem[]> {
  return api.send<{ items: InboxItem[] }>('POST', '/admin/v1/inbox/dismiss', undo ? { ids, undo: true } : { ids }).then((r) => r.items);
}

// failed is a refused request's own message, alone. A toast says a refusal with notDone.
export function failed(e: unknown): string {
  return e instanceof ApiError ? e.message : 'Something went wrong. Nothing changed.';
}

// notDone is what a failing toast says: what did not happen, then the server's own message, as one sentence with
// one period ("The item was not dismissed: inbox item "a" is dismissed, not open."). A message that ends in a
// period of its own gets no second one. A request the server never answered has no message: the sentence is then
// what did not happen alone.
export function notDone(what: string, e: unknown): string {
  const why = e instanceof ApiError ? e.message.trim().replace(/\.+$/, '') : '';
  return why ? `${what}: ${why}.` : `${what}.`;
}

// dismissedText is what a dismiss says: how many items, and where they are now.
export const dismissedText = (n: number): string =>
  (n === 1 ? 'Dismissed 1 item. It is under Dismissed.' : `Dismissed ${count(n)} items. They are under Dismissed.`);

// shown is the toast of the last notice. The next one takes its place, so two Undo buttons never stand together.
let shown: string | undefined;

// notifyToast is a page's notify: each notice is a toast. With an undo the toast has Undo, which runs it and then
// calls done (read the list and the count again); a refused undo is said in a failing toast, whatever it would
// have undone. A link alone is the toast's button; beside an undo it is in the sentence. A toast with a button, and
// one that says a refusal, stays until the person dismisses it or leaves the screen (ui/Toast.tsx).
export function notifyToast(done: () => void): ActionProps['notify'] {
  const notify: ActionProps['notify'] = (text, undo, link, tone) => {
    if (shown !== undefined) dismissToast(shown);
    const action = undo
      ? { label: 'Undo', run: () => void undo().then(done, (e: unknown) => notify(notDone('Nothing was undone', e), undefined, undefined, 'fail')) }
      : link ? { label: link.label, run: () => navigate(link.href) } : undefined;
    const message = undo && link ? <>{text} <a className="ib-next" href={link.href}>{link.label}</a></> : text;
    shown = toast({ message, action, tone });
  };
  return notify;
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
  return to ? <Button size="sm" href={to}>{openLabel(item)}</Button> : null;
}

function ReviewSwitch({ item }: ActionProps) {
  return <Button size="sm" href={replaceHref(item)}>Review switch</Button>;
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
      notify(notDone('The item was not dismissed', e), undefined, undefined, 'fail');
      return;
    } finally {
      setBusy(false);
    }
    notify(dismissedText(1), () => dismissItems([item.id], true).then(() => undefined));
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

// outline draws every action as an outline button, on any page: an item's first action is drawn filled by its own
// file, and a page whose one filled button is another's (Home), or that has none (the Inbox), asks for outlines.
// Each action gets the word and draws the kit's outline button itself; the box keeps its mark, ib-outline.
export function ItemActions(p: ActionProps & { outline?: boolean }) {
  const { outline } = p;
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
    <div className={outline ? 'ib-acts ib-outline' : 'ib-acts'}>
      {!leads && <OpenAction {...p} />}
      {drawn.map(([a, Draw]) => <Draw key={a} {...p} />)}
    </div>
  );
}
