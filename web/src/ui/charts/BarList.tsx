// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// BarList is ranked keys as bars: a row per key with its name, a bar as wide as its value's share of the
// largest value, and the value. The caller orders the rows and words the values.
import type { ReactElement } from 'react';
import { NONE } from '../../lib/format';
import { Icon } from '../Icon';
import '../../styles/charts.css';

// label names the list. A row with href is one link, name, bar and value, with a chevron that shows on
// hover: it leads to what is behind the number (the calls). A value of 0 or less has no bar; any value over 0 has one, 2px wide at least
// (styles/charts.css), so a row with a small share is not a row with nothing. A value of null
// is no value (a key the measure cannot be read for): no bar, and the faint dash in place of a number, never
// format's word for 0. title is the link's tooltip, for a list behind it that is not what the number counts. tone
// fail draws the bar in the failing red, and tall gives the rows more height, for a card with a few rows beside a
// plot.
// A row's name is written as a name, in the text face: a model, an operation, a vendor, an agent, a group, in
// every bar list ("large-1" as "support.reply"). mono is only for a row whose label is a raw id (a trace's, a
// session's, a run's, a vendor's own id for a model), which is set in the code font as an id is everywhere.
export function BarList({ rows, format, label, tall }: {
  rows: { key: string; label: string; value: number | null; href?: string; title?: string; tone?: 'fail'; mono?: boolean }[];
  format(v: number): string;
  label: string;
  tall?: boolean;
}): ReactElement {
  const max = Math.max(0, ...rows.map((r) => r.value ?? 0));
  return (
    <ul className={tall ? 'hbars tall' : 'hbars'} aria-label={label}>
      {rows.map((r) => {
        const cells = (
          <>
            <span className={r.mono ? 'hb-l mono' : 'hb-l'}>{r.label}</span>
            {max > 0 && r.value !== null && r.value > 0
              ? <span className={r.tone ? `hb-t ${r.tone}` : 'hb-t'} style={{ width: `${Number(((r.value / max) * 100).toFixed(2))}%` }} />
              : <span />}
            {r.value === null ? <span className="hb-v hb-none">{NONE}</span> : <span className="hb-v">{format(r.value)}</span>}
          </>
        );
        return (
          <li key={r.key}>
            {r.href
              ? <a className="hb-row" href={r.href} title={r.title} aria-label={`${r.label}, ${r.value === null ? 'no value' : format(r.value)}`}>{cells}<Icon name="chevr" size={12} className="go" /></a>
              : <div className="hb-row">{cells}</div>}
          </li>
        );
      })}
    </ul>
  );
}
