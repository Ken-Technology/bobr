// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Needs you: the first open inbox items with the mark and the actions the Inbox gives them. It reads nothing
// itself: the items come from the sidebar's read. What an action says goes to a toast, the Inbox's own
// (notifyToast): its words, its Undo, and one toast at a time.
import { type ReactElement, useMemo } from 'react';
import { ago, count } from '../../lib/format';
import { href } from '../../shell/route';
import { Card } from '../../ui/kit';
import { StatusIcon } from '../../ui/StatusIcon';
import { ItemActions, notifyToast } from '../inbox/actions';
import { itemStatus } from '../inbox/ItemDetails';
import { Sentence } from '../inbox/Sentence';
import { GROUP_LABEL, type InboxItem } from '../inbox/types';
import { Block } from './Block';

export function NeedsYou({ items, open, canChange, reload }: { items: InboxItem[]; open: number; canChange: boolean; reload(): void }): ReactElement {
  const now = new Date();
  const notify = useMemo(() => notifyToast(reload), [reload]);
  return (
    <Block id="hm-needs" icon="inbox" title="Needs you" sub={`${count(items.length)} of ${count(open)}`}
      all={{ label: `See all ${count(open)}`, href: href('inbox') }}>
      <Card>
        <ul className="hm-items" role="list">
          {items.map((it) => (
            <li key={it.id} className="hm-it">
              <span className="hm-it-i">
                <StatusIcon {...itemStatus(it)} />
              </span>
              <div className="hm-it-t">
                <p className="hm-it-s"><Sentence text={it.title} item={it} /></p>
                <small>{`${GROUP_LABEL[it.group]} · ${ago(it.created_at, now)}`}</small>
              </div>
              {/* Home's one filled button is the next step of Get started: an item's actions are outlines. */}
              <div className="hm-it-a"><ItemActions item={it} canChange={canChange} notify={notify} done={reload} outline /></div>
            </li>
          ))}
        </ul>
      </Card>
    </Block>
  );
}
