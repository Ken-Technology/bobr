// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The line under an item's title: what acting on it would change.
import { Fragment } from 'react';
import type { InboxItem } from './types';

const SHOWN = 4;

export function ItemDetails({ item }: { item: InboxItem }) {
  const t = item.touches;
  if (!t.length) return null;
  return (
    <div className="ib-meta">
      <span className="ib-k">Touches</span>
      {t.slice(0, SHOWN).map((r, i) => (
        <Fragment key={`${r.kind}/${r.name}`}>{i > 0 && ', '}<span className="mono">{r.name}</span></Fragment>
      ))}
      {t.length > SHOWN && ` and ${t.length - SHOWN} more`}
    </div>
  );
}
