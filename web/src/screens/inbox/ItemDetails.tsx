// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The line under an item's title: what acting on it would change, as a sentence: "Touches a, b and c", or
// "Touches a, b, c, d and 2 more" past four names.
import { Fragment } from 'react';
import { count } from '../../lib/format';
import type { InboxItem } from './types';

const SHOWN = 4;

export function ItemDetails({ item }: { item: InboxItem }) {
  const t = item.touches;
  if (!t.length) return null;
  const names = t.slice(0, SHOWN);
  const rest = t.length - names.length;
  return (
    <div className="ib-meta">
      <span className="ib-k">Touches</span>
      {names.map((r, i) => (
        <Fragment key={`${r.kind}/${r.name}`}>
          {i > 0 && (i === names.length - 1 && !rest ? ' and ' : ', ')}
          <span className="mono">{r.name}</span>
        </Fragment>
      ))}
      {rest > 0 && ` and ${count(rest)} more`}
    </div>
  );
}
