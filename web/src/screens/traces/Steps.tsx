// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Steps is a trace's step totals: one row per distinct type and name over its steps, with how often it ran,
// how often it failed, its p95 and total time and its calls' cost, in the kit's table. The rows come in the
// API's order, longest total first; a number's header sorts by it, highest first; pressing it again, lowest
// first. They are totals over the trace, so they are plain numbers at the right, not chips.
import { type ReactNode, useState } from 'react';
import type { components } from '../../api/schema';
import { costDecimals, count, duration } from '../../lib/format';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable, type Sort } from '../../ui/DataTable';
import { Button, EmptyState } from '../../ui/kit';
import { CostValue } from '../calls/CallCost';
import { kindIcon, TYPE_WORD } from './TreeRow';

type Step = components['schemas']['TraceStep'];
type Num = 'count' | 'errors' | 'p95_ms' | 'total_ms' | 'cost_usd';

// A type in words, as the tree says it; one the app does not know keeps its own word.
const typeWord = (type: string) => (TYPE_WORD as Record<string, string>)[type] ?? type;

// num is a sortable number column, with where its cell goes in a phone's row.
const num = (key: Num, header: string, cell: (s: Step) => ReactNode, phone?: Column<Step>['phone']): Column<Step> =>
  ({ key, header, align: 'right', phone, sort: (a, b) => a[key] - b[key], cell });

// costDigits is the decimals every cost of the column has: the kit's costDecimals over the steps, so the column
// has one precision.
const columnsAt = (costDigits: number): Column<Step>[] => [
  { key: 'name', header: 'Name', phone: 'title', cell: (s) => s.name },
  // The chip says what it is, so a phone shows no label before it; there it is left off, as the tree has it.
  { key: 'type', header: 'Type', phone: 'hide', phoneLabel: false, cell: (s) => <Chip size="sm" icon={kindIcon(s.type)}>{typeWord(s.type)}</Chip> },
  num('count', 'Count', (s) => count(s.count), 'line'),
  num('errors', 'Errors', (s) => (s.errors > 0 ? <span className="dtbl-bad">{count(s.errors)}</span> : count(s.errors)), 'line'),
  num('p95_ms', 'p95', (s) => duration(s.p95_ms), 'hide'),
  num('total_ms', 'Total', (s) => duration(s.total_ms), 'end'),
  num('cost_usd', 'Cost', (s) => <CostValue usd={s.cost_usd} digits={costDigits} />, 'line'),
];

export function Steps({ steps, onTree }: { steps: Step[]; onTree?(): void }) {
  const [sort, setSort] = useState<Sort>();
  if (!steps.length) {
    return (
      <EmptyState icon="table" title="No step totals yet" action={onTree && <Button size="sm" onClick={onTree}>Show the tree</Button>}>
        Totals are counted from the trace's summary, which is not built yet.
      </EmptyState>
    );
  }
  return (
    <div className="tv-st">
      {/* The table offers a new column lowest first; a number is read highest first, so the first press is turned. */}
      <DataTable label="Step totals" rows={steps} columns={columnsAt(costDecimals(steps.map((s) => s.cost_usd)))} rowKey={(s) => `${s.type}\n${s.name}`} stickyHeader sort={sort}
        onSort={(s) => setSort(s.key === sort?.key ? s : { key: s.key, dir: 'desc' })} />
    </div>
  );
}
