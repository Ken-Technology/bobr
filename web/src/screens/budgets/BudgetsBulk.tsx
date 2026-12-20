// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budgets list's bulk actions: Edit (the fields budgets share, each left as it is until changed),
// Rename (one, or many at once; a quota keeps its name) and Delete. A list row has its defaults filled and no
// version, so each write is a merge patch of only the top-level fields that change, with no expected
// version: whatever else a budget holds stays as stored, and a budget the edit does not change gets an
// empty patch, which the server lists as already as asked.
import { type ReactElement, useState } from 'react';
import type { ChangeSetWriteItem } from '../../api/types';
import { howMany, sendWrites } from '../../lib/changeSets';
import { count } from '../../lib/format';
import { patch, specKey, useObjects } from '../../lib/objects';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { NumberField, Select } from '../../ui/form';
import { Field } from '../../ui/kit';
import { renameAction } from '../../ui/RenameDrawer';
import { type Badge, badge, type BudgetSpec, type BudgetStatus, setWhenSpent, switchAllowed, ticks } from './budgets';

export interface BudgetEdit { limit?: number; window?: 'day' | 'week' | 'month'; alertAt?: number[]; whenSpent?: Badge; cheaper?: string | null }

// editBudget is spec with the edit's fields set. A field the edit leaves out, or sets to what the budget
// already has, stays as it is. A total window that starts over drops its start day.
export function editBudget(spec: BudgetSpec, e: BudgetEdit): BudgetSpec {
  let s = spec;
  if (e.limit !== undefined && e.limit !== s.limit) s = patch(s, { limit: e.limit });
  if (e.window && e.window !== (s.window || 'month')) s = patch(s, { window: e.window, starts_at: undefined });
  if (e.alertAt && specKey(e.alertAt) !== specKey(ticks(s))) s = patch(s, { alert_at: e.alertAt });
  if (e.whenSpent && e.whenSpent !== badge(s)) s = setWhenSpent(s, e.whenSpent);
  if (e.cheaper !== undefined && e.cheaper !== (s.switch_to ?? null)) s = patch(s, { switch_to: e.cheaper ?? undefined });
  return s;
}

const SHARES_PROBLEM = 'Enter whole percents from 1 to 100, such as 50, 80.';

// parseShares reads "50, 80" as the alert points [0.5, 0.8]: whole percents from 1 to 100, by commas or
// spaces, a % allowed, sorted and none twice, at most 5. A string answer is what is wrong.
export function parseShares(text: string): number[] | string {
  const parts = text.split(/[\s,]+/).filter(Boolean).map((p) => p.replace(/%$/, ''));
  if (!parts.length || parts.some((p) => !/^\d+$/.test(p) || Number(p) < 1 || Number(p) > 100)) return SHARES_PROBLEM;
  const all = [...new Set(parts.map(Number))].sort((a, b) => a - b);
  return all.length > 5 ? 'At most 5 alerts.' : all.map((n) => n / 100);
}

// topPatch is the merge patch that turns before into after, one top-level field at a time: a field after
// drops is null, a field both hold the same is left out.
function topPatch(before: object, after: object): Record<string, unknown> {
  const b = before as Record<string, unknown>;
  const a = after as Record<string, unknown>;
  const out: Record<string, unknown> = {};
  for (const k of new Set([...Object.keys(b), ...Object.keys(a)])) {
    if (specKey(a[k]) !== specKey(b[k])) out[k] = a[k] === undefined ? null : a[k];
  }
  return out;
}

// The server keeps every budget name that starts with "quota." for quotas.
const isQuota = (name: string) => name.startsWith('quota.');
const LEAVE = 'Leave as is';
const NO_MODEL = '-'; // no model name can be "-"
const UNIT: Record<string, string> = { usd: 'USD', tokens: 'tokens', calls: 'calls' };

function EditDrawer({ picked, onClose, onApplied }: ActionProps<BudgetStatus>): ReactElement {
  const models = useObjects('model');
  const [limit, setLimit] = useState<number | null>(null);
  const [win, setWin] = useState<'' | 'day' | 'week' | 'month'>('');
  const [alertText, setAlertText] = useState('');
  const [spent, setSpent] = useState<'' | Badge>('');
  const [cheaper, setCheaper] = useState('');
  const metrics = [...new Set(picked.map((b) => b.spec.metric || 'usd'))];
  const oneUnit = metrics.length === 1;
  const shares = alertText.trim() ? parseShares(alertText) : undefined;
  const edit: BudgetEdit = {
    ...(limit !== null && oneUnit ? { limit } : {}),
    ...(win ? { window: win } : {}),
    ...(Array.isArray(shares) ? { alertAt: shares } : {}),
    ...(spent ? { whenSpent: spent } : {}),
    ...(cheaper ? { cheaper: cheaper === NO_MODEL ? null : cheaper } : {}),
  };
  const after = picked.map((b) => ({ b, spec: editBudget(b.spec, edit) }));
  // noSwitch is the first budget that would hold a cheaper model the server refuses, in words.
  const noSwitch = after.flatMap((x) => {
    const r = x.spec.switch_to ? switchAllowed(x.spec) : { ok: true as const };
    return r.ok ? [] : [`${x.b.name} cannot run calls on a cheaper model. ${r.why}`];
  })[0];
  // A quota keeps a quota's shape (the server refuses any other), so here it takes only a new limit.
  const quotaEdit = after.some((x) => isQuota(x.b.name) && Object.keys(topPatch(x.b.spec, x.spec)).some((k) => k !== 'limit'));
  const problem = edit.limit !== undefined && edit.limit <= 0 ? 'The limit must be above 0.'
    : typeof shares === 'string' ? shares
      : noSwitch ? noSwitch
        : quotaEdit ? 'A quota takes only a new limit here. Change its window, alert or action on Keys or Tenants.'
          : Object.keys(edit).length === 0 ? 'Change at least one field.'
            : undefined;
  const n = howMany(picked.length, 'budget');
  const writes = after.map(({ b, spec }): ChangeSetWriteItem => ({ kind: 'budget', name: b.name, patch: topPatch(b.spec, spec) as ChangeSetWriteItem['patch'] }));
  return (
    <BulkDrawer title="Edit settings" noun={n} problem={problem} send={sendWrites(writes, `Edit ${n}`)} onClose={onClose}
      onApplied={(res) => onApplied(res, `Edited ${howMany(res.changes.length, 'budget')}.`)}>
      <p className="bud-bulk-hint">Each field is left as it is until you change it.</p>
      <Field label="Limit" hint={oneUnit ? 'Each budget gets this limit. A split budget holds it per bucket.' : 'These budgets count in different units, so set their limits one at a time.'}>
        <NumberField value={limit} onChange={setLimit} unit={oneUnit ? UNIT[metrics[0]] : undefined} above={0} placeholder={LEAVE} disabled={!oneUnit} />
      </Field>
      <Field label="Starts over">
        <Select value={win} onChange={setWin} options={[
          { value: '', label: LEAVE }, { value: 'day', label: 'Every day' }, { value: 'week', label: 'Every week' }, { value: 'month', label: 'Every month' },
        ]} />
      </Field>
      <Field label="Alert at" hint="Shares of the limit in percent, such as 50, 80. Up to 5.">
        <input className="input" value={alertText} placeholder={LEAVE} autoComplete="off" onChange={(e) => setAlertText(e.target.value)} />
      </Field>
      <Field label="When it is spent">
        <Select value={spent} onChange={setSpent} options={[
          { value: '', label: LEAVE }, { value: 'observe', label: 'Watch only' }, { value: 'soft', label: 'Reroute' }, { value: 'hard', label: 'Block' },
        ]} />
      </Field>
      <Field label="Cheaper model" hint="Calls past the limit run on this model instead.">
        <Select value={cheaper} onChange={setCheaper} options={[
          { value: '', label: LEAVE }, { value: NO_MODEL, label: 'No cheaper model' },
          ...(models.data ?? []).map((m) => ({ value: m.name, label: m.name })),
        ]} />
      </Field>
    </BulkDrawer>
  );
}

function DeleteDrawer({ picked, onClose, onApplied }: ActionProps<BudgetStatus>): ReactElement {
  const n = howMany(picked.length, 'budget');
  const quotas = picked.filter((b) => isQuota(b.name)).length;
  const writes = picked.map((b): ChangeSetWriteItem => ({ kind: 'budget', name: b.name, delete: true }));
  return (
    <BulkDrawer title="Delete" noun={n} danger send={sendWrites(writes, `Delete ${n}`)} onClose={onClose}
      applyLabel={(k) => `Delete ${howMany(k, 'budget')}`}
      onApplied={(res) => onApplied(res, `Deleted ${howMany(res.changes.length, 'budget')}.`)}>
      <p className="bud-bulk-hint">Each budget stops counting and stops acting on calls as soon as this applies. Its history stays.</p>
      {quotas > 0 && (
        <p className="bud-bulk-hint">
          {quotas === 1 ? 'One of them is a quota: its caller or tenant has no quota after this.' : `${count(quotas)} of them are quotas: their callers or tenants have no quota after this.`}
        </p>
      )}
      <ul className="bud-bulk-names" aria-label="Budgets to delete">{picked.map((b) => <li key={b.name} className="mono">{b.name}</li>)}</ul>
    </BulkDrawer>
  );
}

// budgetActions are the bar's actions on ticked budgets, in its order.
export function budgetActions(): ListAction<BudgetStatus>[] {
  const rename = renameAction<BudgetStatus>({ target: (b) => ({ kind: 'budget', name: b.name }) });
  return [
    { key: 'edit', label: 'Edit settings', Drawer: EditDrawer },
    { ...rename, why: (picked) => rename.why?.(picked) ?? (picked.some((b) => isQuota(b.name)) ? 'A quota keeps its name' : undefined) },
    { key: 'delete', label: 'Delete', icon: 'trash', danger: true, Drawer: DeleteDrawer },
  ];
}
