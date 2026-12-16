// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ApplyDrawer carries out each ticked item's first action as one change set: a dry run for the review, then the
// write with the person's note (POST /admin/v1/inbox/act-many). Items whose first action Apply does not carry
// out are left out, and named.
import type { ReactElement } from 'react';
import { howMany } from '../../lib/changeSets';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { ActText } from './ActAction';
import { actMany, firstWrite } from './actions';
import type { InboxActManyResult, InboxItem } from './types';

export function ApplyDrawer({ items, onClose, onApplied }: {
  items: InboxItem[]; onClose(): void; onApplied(res: InboxActManyResult): void;
}): ReactElement {
  const acts = items.flatMap((it) => {
    const action = firstWrite(it);
    return action ? [{ it, action }] : [];
  });
  const left = items.filter((it) => !firstWrite(it));
  return (
    <BulkDrawer title="Apply" noun={howMany(acts.length, 'item')} onClose={onClose}
      problem={acts.length ? undefined : 'No ticked item has a first action Apply carries out.'}
      send={(o) => actMany(acts.map((a) => ({ id: a.it.id, action: a.action })), o)}
      // The send above is actMany's, so the result is its answer.
      onApplied={(r) => onApplied(r as InboxActManyResult)}>
      <p className="ib-lead">Each item's first action, as one change in history with one undo.</p>
      <ul className="ib-picks">{acts.map((a) => <li key={a.it.id}><ActText item={a.it} action={a.action} /></li>)}</ul>
      {left.length > 0 && (
        <p className="ib-skip">
          Left out, since their first action is not one Apply carries out:{' '}
          {left.map((it, i) => <span key={it.id}>{i > 0 && ', '}<span className="mono">{it.subject.name}</span></span>)}.
        </p>
      )}
    </BulkDrawer>
  );
}
