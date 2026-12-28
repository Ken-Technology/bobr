// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Today: the last 24 hours in four tiles, each against the 24 hours before and each a link to its chart. all is
// the link at the right of the heading, where every block of Home has the link to its whole list: here "All
// calls". send is the way to the sheet that sends a call: a quiet link before it, with no chevron on a phone. A
// phone's heading has no room for its links and the muted line both, so it leaves the line out: each tile says what
// it is compared with.
// A window with no call is four dashes, and each tile says why under its own: "No calls yet" in a project the
// caller knows has none (never), else "No calls". There is then nothing to compare, and no muted line.
import type { ReactElement } from 'react';
import { NONE } from '../../lib/format';
import { usePhone } from '../../lib/usePhone';
import { Card, ErrorState, Icon } from '../../ui/kit';
import { StatTile } from '../../ui/StatTile';
import type { QueryResult } from '../analytics/analytics';
import { Block } from './Block';
import type { Read } from './Start';
import { tilesOf } from './summary';

export function Today({ q, send, never, all }: {
  q: Read<QueryResult>; send?: { label: string; href: string }; never?: boolean; all?: { label: string; href: string };
}): ReactElement {
  const tiles = tilesOf(q.data, never ? 'No calls yet' : 'No calls');
  const numbers = !!q.data && tiles.some((t) => t.value !== NONE);
  const phone = usePhone();
  const sub = !numbers || (phone && all) ? undefined : 'against the 24 hours before';
  return (
    <Block id="hm-today" icon="clock" title="Last 24 hours" sub={sub} all={all}
      end={send && <a className="qlink" href={send.href}>{send.label}{!phone && <Icon name="chevr" size={14} />}</a>}>
      {q.error !== undefined && !q.data ? (
        <Card><ErrorState className="sm" error={q.error} onRetry={q.reload} /></Card>
      ) : (
        <div className="tiles">
          {tiles.map((t) => <StatTile key={t.key} label={t.label} value={t.value} delta={t.delta} hint={t.hint} href={t.href} loading={!q.data} />)}
        </div>
      )}
    </Block>
  );
}
