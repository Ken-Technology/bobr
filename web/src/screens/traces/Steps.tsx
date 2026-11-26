// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Steps is the trace's steps as a table: one line per distinct type and name over its spans and
// call nodes, in the order the API sends. Pressing a number column's header sorts by it, highest
// first; pressing it again, lowest first.
import { type ReactNode, useMemo, useState } from 'react';
import type { components } from '../../api/schema';
import { count, duration, money } from '../../lib/format';
import { EmptyState, Icon, Status } from '../../ui/kit';
import { type TraceSpan, TYPE_ICON } from './traces';

type Step = components['schemas']['TraceStep'];
type Col = 'count' | 'errors' | 'p95_ms' | 'total_ms' | 'cost_usd';

// COLS are the sortable columns; hide-phone ones leave a phone's narrow table.
const COLS: { col: Col; label: string; show(s: Step): ReactNode; phone?: boolean }[] = [
  { col: 'count', label: 'Count', show: (s) => count(s.count), phone: true },
  { col: 'errors', label: 'Errors', show: (s) => (s.errors > 0 ? <Status tone="fail">{count(s.errors)}</Status> : count(s.errors)), phone: true },
  { col: 'p95_ms', label: 'p95', show: (s) => duration(s.p95_ms) },
  { col: 'total_ms', label: 'Total', show: (s) => duration(s.total_ms), phone: true },
  { col: 'cost_usd', label: 'Cost', show: (s) => money(s.cost_usd) },
];

export function Steps({ steps }: { steps: Step[] }) {
  const [sort, setSort] = useState<{ col: Col; desc: boolean } | null>(null);
  const rows = useMemo(() => {
    if (!sort) return steps;
    const { col, desc } = sort;
    return [...steps].sort((a, b) => (desc ? b[col] - a[col] : a[col] - b[col]));
  }, [steps, sort]);
  if (!steps.length) return <EmptyState title="This trace has no steps." />;
  const press = (col: Col) => setSort((s) => ({ col, desc: s?.col === col ? !s.desc : true }));
  return (
    <div className="tv-st">
      <table className="tv-st-table" aria-label="Steps">
        <thead>
          <tr>
            <th className="hide-phone">Type</th>
            <th>Name</th>
            {COLS.map((c) => (
              <th key={c.col} className={c.phone ? 'r' : 'r hide-phone'}
                aria-sort={sort?.col === c.col ? (sort.desc ? 'descending' : 'ascending') : undefined}>
                <button type="button" onClick={() => press(c.col)}>{c.label}</button>
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((s) => (
            <tr key={`${s.type}\n${s.name}`}>
              <td className="hide-phone"><span className="tv-type"><Icon name={TYPE_ICON[s.type as TraceSpan['type']] ?? 'hist'} size={14} />{s.type}</span></td>
              <td className="tv-st-name">{s.name}</td>
              {COLS.map((c) => <td key={c.col} className={c.phone ? 'r' : 'r hide-phone'}>{c.show(s)}</td>)}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
