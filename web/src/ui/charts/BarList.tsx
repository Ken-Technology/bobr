// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// BarList is ranked keys as bars: a row per key with its name, a bar as wide as its value's share of the
// largest value, and the value. The caller orders the rows and words the values.
import type { ReactElement } from 'react';
import { Icon } from '../Icon';
import '../../styles/charts.css';

// label names the list. A row with href is one link, name, bar and value, with a chevron that shows on
// hover: it leads to what is behind the number (the calls). A value of 0 or less has no bar. tone fail draws
// the bar in the failing red, mono writes the name in the code face (a model's id), and tall gives the rows
// more height, for a card with a few rows beside a plot.
export function BarList({ rows, format, label, tall }: {
  rows: { key: string; label: string; value: number; href?: string; tone?: 'fail'; mono?: boolean }[];
  format(v: number): string;
  label: string;
  tall?: boolean;
}): ReactElement {
  const max = Math.max(0, ...rows.map((r) => r.value));
  return (
    <ul className={tall ? 'hbars tall' : 'hbars'} aria-label={label}>
      {rows.map((r) => {
        const cells = (
          <>
            <span className={r.mono ? 'hb-l mono' : 'hb-l'}>{r.label}</span>
            {max > 0 && r.value > 0
              ? <span className={r.tone ? `hb-t ${r.tone}` : 'hb-t'} style={{ width: `${Number(((r.value / max) * 100).toFixed(2))}%` }} />
              : <span />}
            <span className="hb-v">{format(r.value)}</span>
          </>
        );
        return (
          <li key={r.key}>
            {r.href
              ? <a className="hb-row" href={r.href} aria-label={`${r.label}, ${format(r.value)}`}>{cells}<Icon name="chevr" size={12} className="go" /></a>
              : <div className="hb-row">{cells}</div>}
          </li>
        );
      })}
    </ul>
  );
}
