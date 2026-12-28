// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Today: the last 24 hours in four tiles, each against the 24 hours before and each a link to its chart. send is
// a quiet link at the right of the heading: the way to the sheet that sends a call. A phone's heading has no room
// for the link and the muted line both, so it leaves the line out: each tile says what it is compared with.
// A window with no call is four dashes, and the heading's muted line says why, once: "No calls yet" in a project
// the caller knows has none (never), else "No calls". That line is short, so a phone keeps it beside the link.
import type { ReactElement } from 'react';
import { NONE } from '../../lib/format';
import { usePhone } from '../../lib/usePhone';
import { Card, ErrorState } from '../../ui/kit';
import { StatTile } from '../../ui/StatTile';
import type { QueryResult } from '../analytics/analytics';
import { Block } from './Block';
import type { Read } from './Start';
import { tilesOf } from './summary';

export function Today({ q, send, never }: { q: Read<QueryResult>; send?: { label: string; href: string }; never?: boolean }): ReactElement {
  const tiles = tilesOf(q.data);
  const numbers = !!q.data && tiles.some((t) => t.value !== NONE);
  const phone = usePhone();
  const none = q.data ? (never ? 'No calls yet' : 'No calls') : undefined;
  const sub = !numbers ? none : phone && send ? undefined : 'against the 24 hours before';
  return (
    <Block id="hm-today" icon="clock" title="Last 24 hours" sub={sub} all={send}>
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
