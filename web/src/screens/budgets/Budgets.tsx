// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budgets screen: every budget, how far along its window it is, and for an admin the budget form that
// creates, edits and deletes one. The state filter lives in the address, #/budgets?state=over, so a link
// keeps it. The rows are the shared table; an admin ticks rows to edit, rename or delete them together.
// The state filter is the selection's scope: a new filter starts the selection from nothing.
import { Fragment, useState } from 'react';
import { count, dateShort, percent } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { can, useSession } from '../../session/session';
import { useBulk } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink, type EntityKind } from '../../ui/EntityLink';
import { Button, Card, EmptyState, ErrorState, Pill, Segmented, Status } from '../../ui/kit';
import {
  badge, blockedCallers, blocks, type BudgetLevel, type BudgetList, type BudgetScope, type BudgetSpec, type BudgetStatus, fillTone, scopeParts, SHOWN, type ShownState,
  shownState, shownTone, sortBudgets, STATE_LABEL, STATE_SENTENCE, STATE_WORDS, stateFilter, ticks, usedText, windowLine,
} from './budgets';
import { callerLink } from '../spend/data';
import { BudgetEditor } from './BudgetForm';
import { budgetActions } from './BudgetsBulk';

type Filter = 'all' | ShownState;
const FILTERS: Filter[] = ['all', ...SHOWN];

// Editing is the drawer that is open: a budget's name, or none for a new one.
interface Editing { name?: string }

export function Budgets({ query }: { query: URLSearchParams }) {
  const session = useSession();
  const admin = can(session, 'admin');
  const list = useApi<BudgetList>('/admin/v1/budgets');
  const [editing, setEditing] = useState<Editing | null>(null);

  const all = sortBudgets(list.data?.budgets ?? []);
  const filter: Filter = stateFilter(query.get('state'), all);
  const setFilter = (f: Filter) => {
    const q = new URLSearchParams(query);
    if (f === 'all') q.delete('state');
    else q.set('state', f);
    const s = q.toString();
    navigate('#/budgets' + (s ? `?${s}` : ''));
  };

  const shown = filter === 'all' ? all : all.filter((b) => shownState(b.spec, b.state) === filter);
  const n = (f: Filter) => (f === 'all' ? all.length : all.filter((b) => shownState(b.spec, b.state) === f).length);
  const newButton = admin && <Button size="sm" variant="primary" onClick={() => setEditing({})}>New budget</Button>;
  const sel = useSelection(filter, shown.map((b) => b.name));
  const picked = shown.filter((b) => sel.selected.has(b.name));
  const bulk = useBulk({ noun: 'budgets', actions: budgetActions(), picked, onClear: sel.clear, reload: list.reload });
  const columns: Column<BudgetStatus>[] = [
    { key: 'name', header: 'Name', width: '230px', cell: (b) => <a className="ent mono bud-link" href={href('budget', b.name)} title={b.name}>{atDots(b.name)}</a> },
    { key: 'scope', header: 'Scope', cell: (b) => <Scope spec={b.spec} /> },
    { key: 'used', header: 'Used', cell: (b) => <Used b={b} /> },
    { key: 'state', header: 'State', phoneAside: true, cell: (b) => <BudgetState spec={b.spec} state={b.state} /> },
    { key: 'type', header: 'Type', cell: (b) => <Pill tone="neutral">{badge(b.spec)}</Pill> },
    ...(admin ? [{
      key: 'edit', header: '', align: 'right' as const,
      cell: (b: BudgetStatus) => <Button size="xs" className="bud-edit" aria-label={`Edit ${b.name}`} onClick={() => setEditing({ name: b.name })}>Edit</Button>,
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
              label: <>{f === 'all' ? 'All' : STATE_LABEL[f]} <span className="bud-n">{count(n(f))}</span></>,
            }))}
          />
          {bulk.banner}
          {shown.length ? (
            <>
              <Card className="bud-list">
                {admin && bulk.bar}
                <DataTable rows={shown} columns={columns} rowKey={(b) => b.name} label="Budgets"
                  {...(admin ? { selected: sel.selected, onSelect: sel.onSelect } : {})} />
              </Card>
              <details className="bud-states">
                <summary>What the states mean</summary>
                <ul>
                  {SHOWN.filter((s) => shown.some((b) => shownState(b.spec, b.state) === s)).map((s) => <li key={s}>{STATE_SENTENCE[s]}</li>)}
                </ul>
              </details>
              <p className="bud-foot">A tick on a bar marks where the budget alerts.</p>
            </>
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

// BudgetState is a budget's or a bucket's state as the app shows it: red dot and words only when it blocks.
export function BudgetState({ spec, state }: { spec: BudgetSpec; state: BudgetLevel }) {
  const s = shownState(spec, state);
  return <Status tone={shownTone(s)} className={s === 'blocking' ? 'bud-block' : undefined}>{STATE_WORDS[s]}</Status>;
}

// atDots lets a name wrap after each dot: quota.caller.ana-example-com breaks as "quota." "caller." "ana-example-com".
const atDots = (name: string) => name.split('.').flatMap((p, i, all) => (i < all.length - 1 ? [p, '.', <wbr key={i} />] : [p]));

// Used is a budget's bar and amount, when it runs out if the forecast says it does, and for a spent hard budget on
// callers, whose calls it blocks.
function Used({ b }: { b: BudgetStatus }) {
  const who = blockedCallers(b);
  const out = b.forecast?.runs_out_at;
  return (
    <span className="bud-used">
      <Meter b={b} />
      <span className="bud-amt">{usedText(b)}</span>
      {out && <span className="bud-out">Runs out {dateShort(out)}</span>}
      {who.length > 0 && (
        <span className="bud-blocks">
          {'Blocks calls from '}
          {who.map((c, i) => <Fragment key={c}>{i > 0 && ' and '}<span className="mono">{c}</span></Fragment>)}
          {'.'}
        </span>
      )}
    </span>
  );
}

// Meter is the used share as a bar, with a tick at each alert_at, whose title says what it is.
export function Meter({ b }: { b: BudgetStatus }) {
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
      <i className={`bud-fill ${fillTone(b.used, at, blocks(b.spec))}`.trim()} style={{ width: `${Math.min(b.used, 1) * 100}%` }} />
      {at.map((f) => <b key={f} className="bud-tick" title={`Alerts at ${percent(f)} of the limit`} style={{ left: `${f * 100}%` }} />)}
    </span>
  );
}

// SCOPE_PAGE is the kind of page a scope's names open. A caller has none and opens its calls this month instead; a payer opens nothing.
const SCOPE_PAGE: Partial<Record<keyof BudgetScope, EntityKind>> = { vendor: 'vendor', model: 'model', group: 'group', operation: 'operation', tenant: 'tenant' };

// Scope is what a budget counts, each kind in grey words and each name in mono, a link when it has a page,
// with the window on a line under it.
function Scope({ spec }: { spec: BudgetSpec }) {
  return (
    <span className="bud-scope">
      <span className="bud-scope-l">
        {scopeParts(spec).map((p, i) => (
          <Fragment key={i}>
            {i > 0 && ', '}
            <span className="bud-k">{p.kind}</span>
            {p.names.map((n, j) => {
              const kind = p.field && SCOPE_PAGE[p.field];
              return (
                <Fragment key={n}>
                  {j === 0 ? ' ' : ' or '}
                  {kind ? <EntityLink kind={kind} name={n} preview={false} />
                    : p.field === 'caller' ? <a className="ent mono" href={callerLink(n, new Date())}>{n}</a>
                    : <span className="mono">{n}</span>}
                </Fragment>
              );
            })}
          </Fragment>
        ))}
      </span>
      <span className="bud-win">{windowLine(spec)}</span>
    </span>
  );
}
