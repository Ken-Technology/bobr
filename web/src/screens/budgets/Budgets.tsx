// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budgets screen: every budget, how far along its window it is, and for an admin the budget form that
// creates, edits and deletes one. The state filter lives in the address, #/budgets?state=over, so a link
// keeps it. The rows are a grid that becomes one card per budget on a phone.
import { useState } from 'react';
import { count, dateShort, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { can, useSession } from '../../session/session';
import { Button, Card, EmptyState, ErrorState, Pill, Segmented, Status } from '../../ui/kit';
import {
  badge, type BudgetLevel, type BudgetList, type BudgetStatus, fillTone, LEVEL_LABEL, scopeWords, sortBudgets, stateTone, ticks, usedText,
  windowWords,
} from './budgets';
import { BudgetEditor } from './BudgetForm';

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
          {shown.length ? (
            <Card className={admin ? 'bud-table admin' : 'bud-table'} role="table" aria-label="Budgets">
              <div className="bud-tr bud-th" role="row">
                <span role="columnheader">Name</span>
                <span role="columnheader">Scope</span>
                <span role="columnheader">Window</span>
                <span role="columnheader">Used</span>
                <span role="columnheader">State</span>
                <span role="columnheader">Type</span>
                <span role="columnheader">Runs out</span>
                {admin && <span role="columnheader" aria-label="Actions" />}
              </div>
              {shown.map((b) => <Row key={b.name} b={b} admin={admin} onEdit={() => setEditing({ name: b.name })} />)}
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
    </div>
  );
}

function Row({ b, admin, onEdit }: { b: BudgetStatus; admin: boolean; onEdit(): void }) {
  const kind = badge(b.spec);
  const runsOut = b.forecast?.runs_out_at;
  return (
    <div className="bud-tr" role="row">
      <span className="bud-name" role="cell"><a className="mono" href={href('budget', b.name)} title={b.name}>{b.name}</a></span>
      <span className="bud-scope" role="cell">{scopeWords(b.spec)}</span>
      <span className="bud-window" role="cell">{windowWords(b.spec)}</span>
      <span className="bud-used" role="cell">
        <Meter b={b} />
        <span className="bud-amt">{usedText(b)}</span>
      </span>
      <span className="bud-state" role="cell"><Status tone={stateTone(b.state)}>{b.state}</Status></span>
      <span className="bud-kind" role="cell"><Pill tone={BADGE_TONE[kind]}>{kind}</Pill></span>
      <span className="bud-out" role="cell" data-k={runsOut ? 'Runs out' : undefined}>{runsOut ? dateShort(runsOut) : '-'}</span>
      {admin && (
        <span className="bud-acts" role="cell">
          <Button size="xs" aria-label={`Edit ${b.name}`} onClick={onEdit}>Edit</Button>
        </span>
      )}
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
