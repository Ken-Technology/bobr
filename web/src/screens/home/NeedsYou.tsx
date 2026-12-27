// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Needs you: the first open inbox items with the actions the Inbox gives them. It reads nothing itself: the
// items come from the sidebar's read. What an action says goes to a toast, in the Inbox's own words.
import type { ReactElement } from 'react';
import { ago, count } from '../../lib/format';
import { href, navigate } from '../../shell/route';
import { Card } from '../../ui/kit';
import { StatusIcon } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { failed, ItemActions } from '../inbox/actions';
import { Sentence } from '../inbox/Sentence';
import { GROUP_LABEL, type InboxItem } from '../inbox/types';
import { Block } from './Block';

// The kinds whose calls fail now, as the Inbox marks them red (inbox/ItemDetails.tsx, FAILING, which it does not
// export). Any other open item waits for a decision: amber.
const FAILING = new Set(['vendor_key', 'alert']);

export function NeedsYou({ items, open, canChange, reload }: { items: InboxItem[]; open: number; canChange: boolean; reload(): void }): ReactElement {
  const now = new Date();
  const notify = (text: string, undo?: () => Promise<void>, link?: { href: string; label: string }) => {
    if (undo) toast({ message: text, action: { label: 'Undo', run: () => void undo().then(reload, (e: unknown) => toast({ message: failed(e), tone: 'fail' })) } });
    else if (link) toast({ message: text, action: { label: link.label, run: () => navigate(link.href) } });
    else toast(text);
  };
  return (
    <Block id="hm-needs" icon="inbox" title="Needs you" sub={`${count(items.length)} of ${count(open)}`}
      all={{ label: `See all ${count(open)}`, href: href('inbox') }}>
      <Card>
        <ul className="hm-items" role="list">
          {items.map((it) => (
            <li key={it.id} className="hm-it">
              <span className="hm-it-i">
                <StatusIcon tone={FAILING.has(it.kind) ? 'fail' : 'warn'} label={FAILING.has(it.kind) ? 'Failing' : 'Waiting'} />
              </span>
              <div className="hm-it-t">
                <p className="hm-it-s"><Sentence text={it.title} item={it} /></p>
                <small>{`${GROUP_LABEL[it.group]} · ${ago(it.created_at, now)}`}</small>
              </div>
              <div className="hm-it-a"><ItemActions item={it} canChange={canChange} notify={notify} done={reload} /></div>
            </li>
          ))}
        </ul>
      </Card>
    </Block>
  );
}
