// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Needs you: the three most urgent open inbox items with the mark and the actions the Inbox gives them, by how bad
// they are (byUrgency): what fails now leads what only waits. useNeedsYou picks them, from the sidebar's read and,
// when that leaves out something that fails, one more. What an action says goes to a toast, the Inbox's own
// (notifyToast): its words, its Undo, and one toast at a time. On a phone an item's Dismiss is the x at its top
// right (DismissX), so the words do not take a line of their own under the item's other buttons, and the block
// lists two items, so the day's numbers under it are on the first screen too.
import { type ReactElement, useEffect, useMemo, useRef, useState } from 'react';
import { api } from '../../api/client';
import { ago, count } from '../../lib/format';
import { usePhone } from '../../lib/usePhone';
import { href } from '../../shell/route';
import { Card, Icon, IconButton } from '../../ui/kit';
import { StatusIcon } from '../../ui/StatusIcon';
import { type ActionProps, dismissedText, dismissItems, ItemActions, notDone, notifyToast } from '../inbox/actions';
import { INBOX, useInboxFirst } from '../inbox/count';
import { FAILING_KINDS, itemStatus } from '../inbox/ItemDetails';
import { Sentence } from '../inbox/Sentence';
import { GROUP_LABEL, type InboxItem, type InboxList } from '../inbox/types';
import { Block, SEE_ALL } from './Block';

// SHOWN is how many items the block lists, and ON_PHONE how many of them a phone shows.
const SHOWN = 3;
const ON_PHONE = 2;

// RANK is a mark's place in the list: red first, then amber, then anything else.
const RANK: Partial<Record<string, number>> = { fail: 0, warn: 1 };
const rank = (it: InboxItem) => RANK[itemStatus(it).tone] ?? 2;

// byUrgency is items in the order Needs you lists them: by their mark (itemStatus), red, then amber, then the
// rest, and the newest first inside each. A firing alert so stands above a suggestion that came in after it.
export function byUrgency(items: InboxItem[]): InboxItem[] {
  return [...items].sort((a, b) => rank(a) - rank(b) || Date.parse(b.created_at) - Date.parse(a.created_at));
}

// leftOut is the kinds that fail now with an open item the sidebar's read does not hold: its counts are the whole
// inbox's, its items the newest three. None when all three fail: they are then the newest of what fails.
function leftOut({ items, counts }: InboxList): string[] {
  const held = (kind: string) => items.filter((it) => it.kind === kind).length;
  if (FAILING_KINDS.reduce((n, k) => n + held(k), 0) >= SHOWN) return [];
  return FAILING_KINDS.filter((k) => (counts.by_kind[k] ?? 0) > held(k));
}

// useNeedsYou is what the block lists: the three most urgent open items of the whole inbox, and how many are open.
// It asks for the newest items of each kind leftOut names, again after each answer of the sidebar's read, and keeps
// the list it has until they are in, so the list changes once. A read that is refused leaves the sidebar's items.
export function useNeedsYou(): { items: InboxItem[]; open: number; reload(): void } {
  const { data, reload } = useInboxFirst();
  const [asked, setAsked] = useState<{ of: InboxList; items: InboxItem[] }>();
  useEffect(() => {
    const kinds = data ? leftOut(data) : [];
    if (!data || !kinds.length) return;
    let live = true;
    const read = (kind: string) => api.get<InboxList>(INBOX, { kind, limit: SHOWN }).then((l) => l.items, () => []);
    void Promise.all(kinds.map(read)).then((lists) => live && setAsked({ of: data, items: lists.flat() }));
    return () => {
      live = false;
    };
  }, [data]);

  const shown = useRef<{ items: InboxItem[]; open: number }>({ items: [], open: 0 });
  const more = asked?.of === data ? asked?.items : undefined;
  if (data && (more || !leftOut(data).length)) {
    const all = new Map([...data.items, ...(more ?? [])].map((it) => [it.id, it]));
    shown.current = { items: byUrgency([...all.values()]).slice(0, SHOWN), open: data.counts.open };
  }
  return { ...shown.current, reload };
}

// DismissX is an item's Dismiss on a phone: the kit's icon button with the x, named "Dismiss". It does what the
// Inbox's Dismiss does (inbox/actions): the same request, the same toast with its Undo, the same sentence for a
// refusal, and it is held while its request runs, so a second press sends nothing.
function DismissX({ item, notify, done }: Pick<ActionProps, 'item' | 'notify' | 'done'>): ReactElement {
  const [busy, setBusy] = useState(false);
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
  return <IconButton className="hm-it-x" icon="x" label="Dismiss" disabled={busy} onClick={() => void run()} />;
}

// withoutDismiss is an item whose actions leave out Dismiss, for the box of its other actions on a phone: the same
// object for the same item at every draw.
const others = new WeakMap<InboxItem, InboxItem>();
function withoutDismiss(it: InboxItem): InboxItem {
  const kept = others.get(it) ?? { ...it, actions: it.actions.filter((a) => a !== 'dismiss') };
  others.set(it, kept);
  return kept;
}

export function NeedsYou({ items, open, canChange, reload }: { items: InboxItem[]; open: number; canChange: boolean; reload(): void }): ReactElement {
  const now = new Date();
  const notify = useMemo(() => notifyToast(reload), [reload]);
  const phone = usePhone();
  // Only a person who may dismiss, and only an item that can be: the Inbox draws Dismiss by the same rule.
  const x = (it: InboxItem) => phone && canChange && it.actions.includes('dismiss');
  const shown = byUrgency(items).slice(0, phone ? ON_PHONE : SHOWN);
  // On a phone the way to the rest is the card's last line, which says how many they are: "1 more in the Inbox". The
  // heading then has no second link to the same list.
  const more = phone ? open - shown.length : 0;
  return (
    <Block id="hm-needs" icon="inbox" title="Needs you" sub={`${count(shown.length)} of ${count(open)}`}
      all={more > 0 ? undefined : { label: SEE_ALL, href: href('inbox') }}>
      <Card>
        <ul className="hm-items" role="list">
          {shown.map((it) => (
            <li key={it.id} className="hm-it">
              <span className="hm-it-i">
                <StatusIcon {...itemStatus(it)} />
              </span>
              <div className="hm-it-t">
                <p className="hm-it-s"><Sentence text={it.title} item={it} /></p>
                <small>{`${GROUP_LABEL[it.group]} · ${ago(it.created_at, now)}`}</small>
              </div>
              {/* Home's one filled button is the next step of Get started: an item's actions are outlines. */}
              <div className="hm-it-a"><ItemActions item={x(it) ? withoutDismiss(it) : it} canChange={canChange} notify={notify} done={reload} outline /></div>
              {/* Last, as Dismiss is in the box: a phone draws it in the item's first line (home.css). */}
              {x(it) && <DismissX item={it} notify={notify} done={reload} />}
            </li>
          ))}
        </ul>
        {more > 0 && <p className="hm-more"><a className="qlink" href={href('inbox')}>{count(more)} more in the Inbox<Icon name="chevr" size={14} /></a></p>}
      </Card>
    </Block>
  );
}
