// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budgets screen: every budget, how far along its window it is, and for an admin the budget form that
// creates, edits and deletes one. The state filter lives in the address, #/budgets?state=over, so a link
// keeps it. The rows are the shared table; an admin ticks rows to edit, rename or delete them together.
// The state filter is the selection's scope: a new filter starts the selection from nothing.
import { useState } from 'react';
import { count, dateShort, percent } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { can, useSession } from '../../session/session';
import { useBulk } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import { Button, Card, EmptyState, ErrorState, Pill, Segmented, Status } from '../../ui/kit';
import {
  badge, type BudgetLevel, type BudgetList, type BudgetStatus, fillTone, LEVEL_LABEL, scopeWords, sortBudgets, stateTone, ticks, usedText,
  windowWords,
} from './budgets';
import { BudgetEditor } from './BudgetForm';
import { budgetActions } from './BudgetsBulk';

type Filter = 'all' | BudgetLevel;
const FILTERS: Filter[] = ['all', 'ok', 'alert', 'exhausted', 'over', 'counting'];
const BADGE_TONE = { hard: 'amber', soft: 'outline', observe: 'neutral' } as const;

// Editing is the drawer that is open: a budget's name, or none for a new one.
interface Editing { name?: string }

export function Budgets({ query }: { query: URLSearchParams }) {
  const session = useSession();
  const admin = can(session, 'admin');
  const list = useApi<BudgetList>('/admin/v1/budgets');
  const [editing, setEditing] = useState<Editing | null>(null);

  const param = query.get('state');
  const filter: Filter = FILTERS.includes(param as Filter) ? (param as Filter) : 'all';
  const setFilter = (f: Filter) => {
    const q = new URLSearchParams(query);
    if (f === 'all') q.delete('state');
    else q.set('state', f);
    const s = q.toString();
    navigate('#/budgets' + (s ? `?${s}` : ''));
  };

  const all = sortBudgets(list.data?.budgets ?? []);
  const shown = filter === 'all' ? all : all.filter((b) => b.state === filter);
  const n = (f: Filter) => (f === 'all' ? all.length : all.filter((b) => b.state === f).length);
  const newButton = admin && <Button size="sm" onClick={() => setEditing({})}>New budget</Button>;
  const sel = useSelection(filter, shown.map((b) => b.name));
  const picked = shown.filter((b) => sel.selected.has(b.name));
  const bulk = useBulk({ noun: 'budgets', actions: budgetActions(), picked, onClear: sel.clear, reload: list.reload });
  const columns: Column<BudgetStatus>[] = [
    { key: 'name', header: 'Name', cell: (b) => <a className="ent mono bud-link" href={href('budget', b.name)} title={b.name}>{b.name}</a> },
    { key: 'scope', header: 'Scope', cell: (b) => scopeWords(b.spec) },
    { key: 'window', header: 'Window', cell: (b) => windowWords(b.spec) },
    { key: 'used', header: 'Used', cell: (b) => <span className="bud-used"><Meter b={b} /><span className="bud-amt">{usedText(b)}</span></span> },
    { key: 'state', header: 'State', phoneAside: true, cell: (b) => <Status tone={stateTone(b.state)}>{b.state}</Status> },
    { key: 'type', header: 'Type', cell: (b) => <Pill tone={BADGE_TONE[badge(b.spec)]}>{badge(b.spec)}</Pill> },
    { key: 'out', header: 'Runs out', align: 'right', cell: (b) => (b.forecast?.runs_out_at ? dateShort(b.forecast.runs_out_at) : '') },
    ...(admin ? [{
      key: 'edit', header: '', align: 'right' as const,
      cell: (b: BudgetStatus) => <Button size="xs" aria-label={`Edit ${b.name}`} onClick={() => setEditing({ name: b.name })}>Edit</Button>,
    }] : []),
  ];

  let body = null;
  if (list.error) {
    body = <ErrorState error={list.error} onRetry={list.reload} />;
  } else if (list.data && !all.length) {
    body = (
      <EmptyState title="No budgets yet" action={newButton}>
        A budget caps spend on a vendor, model, group, operation or tenant.
      </EmptyState>
    );
  } else if (list.data) {
    body = (
      <div className="scroll">
        <div className="content">
          <Segmented<Filter>
            className="bud-filter"
            label="Filter by state"
            value={filter}
            onChange={setFilter}
            options={FILTERS.map((f) => ({
              value: f,
              label: <>{f === 'all' ? 'All' : LEVEL_LABEL[f]} <span className="bud-n">{count(n(f))}</span></>,
            }))}
          />
          {bulk.banner}
          {shown.length ? (
            <Card className="bud-list">
              {admin && bulk.bar}
              <DataTable rows={shown} columns={columns} rowKey={(b) => b.name} label="Budgets"
                {...(admin ? { selected: sel.selected, onSelect: sel.onSelect } : {})} />
            </Card>
          ) : (
            <EmptyState className="bud-none" title="No budgets in this state." />
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="bud">
      <SectionHeader tab="budgets" actions={newButton} />
      {body}
      {editing && (
        <BudgetEditor
          key={editing.name ?? '\u0000new'}
          name={editing.name}
          onClose={() => setEditing(null)}
          onSaved={() => list.reload()}
          onDeleted={() => list.reload()}
        />
      )}
      {bulk.drawer}
    </div>
  );
}

// Meter is the used share as a bar, with a tick at each alert_at.
function Meter({ b }: { b: BudgetStatus }) {
  const at = ticks(b.spec);
  const pct = Math.round(b.used * 100);
  return (
    <span
      className="bud-bar"
      role="meter"
      aria-label={`${b.name} used`}
      aria-valuenow={pct}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuetext={`${percent(b.used)} used`}
    >
      <i className={`bud-fill ${fillTone(b.used, at)}`.trim()} style={{ width: `${Math.min(b.used, 1) * 100}%` }} />
      {at.map((f) => <b key={f} className="bud-tick" style={{ left: `${f * 100}%` }} />)}
    </span>
  );
}
