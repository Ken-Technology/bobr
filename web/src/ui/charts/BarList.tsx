// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// BarList is ranked keys as bars: a row per key with its name, a bar as wide as its value's share of the
// largest value, and the value. The caller orders the rows and words the values.
import type { ReactElement } from 'react';
import '../../styles/charts.css';

// label names the list. A row with href links its name. A value of 0 or less has no bar.
export function BarList({ rows, format, label }: {
  rows: { key: string; label: string; value: number; href?: string }[];
  format(v: number): string;
  label: string;
}): ReactElement {
  const max = Math.max(0, ...rows.map((r) => r.value));
  return (
    <ul className="hbars" aria-label={label}>
      {rows.map((r) => (
        <li key={r.key}>
          {r.href ? <a className="hb-l" href={r.href}>{r.label}</a> : <span className="hb-l">{r.label}</span>}
          {max > 0 && r.value > 0 ? <span className="hb-t" style={{ width: `${Number(((r.value / max) * 100).toFixed(2))}%` }} /> : <span />}
          <span className="hb-v">{format(r.value)}</span>
        </li>
      ))}
    </ul>
  );
}
