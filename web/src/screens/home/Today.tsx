// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Today: the last 24 hours in four tiles, each against the 24 hours before and each a link to its chart.
import type { ReactElement } from 'react';
import { NONE } from '../../lib/format';
import { Card, ErrorState } from '../../ui/kit';
import { StatTile } from '../../ui/StatTile';
import type { QueryResult } from '../analytics/analytics';
import { Block } from './Block';
import type { Read } from './Start';
import { tilesOf } from './summary';

export function Today({ q }: { q: Read<QueryResult> }): ReactElement {
  const tiles = tilesOf(q.data);
  const numbers = !!q.data && tiles.some((t) => t.value !== NONE);
  return (
    <Block id="hm-today" icon="clock" title="Last 24 hours" sub={numbers ? 'against the 24 hours before' : undefined}>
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
