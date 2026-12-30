// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// QuotaDrawer sets one quota on many callers or tenants at once. Each gets its own budget, limited to it,
// through PUT /admin/v1/quotas, all written as one change set. The review names each caller or tenant with
// its quota before and after, and what it has already spent of the new one once that is past the alert.
import { useState } from 'react';
import { api } from '../../api/client';
import type { ApiObject, Change, ModelSpec, QuotaRequest, QuotaSetResult } from '../../api/types';
import { type BulkResult, howMany, type SendOptions, sendWrites } from '../../lib/changeSets';
import { andList } from '../../lib/describeChange';
import { count, money, percent } from '../../lib/format';
import { reloadKinds, useObjects } from '../../lib/objects';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { ChangeLine } from '../../ui/ChangeLine';
import { Combobox, type Option } from '../../ui/Combobox';
import { NumberField } from '../../ui/form';
import { Field, Segmented } from '../../ui/kit';
import type { BudgetSpec } from '../budgets/budgets';
import { listPrices, priced, priceText } from '../registry/price';
import { atLimitWords, limitText, perWindow, type Quota } from './quota';

type AtLimit = Quota['at_limit'];
type Span = Quota['window'];
// QuotaFields is a quota as the review compares it: the answer's quota after, the stored budget before.
interface QuotaFields { limit_usd: number; window: Span; alert_at: number; at_limit: AtLimit; switch_to?: string; spent_usd?: number; share?: number }

const AT_LIMIT: { value: AtLimit; label: string }[] = [
  { value: 'block', label: 'Block calls' },
  { value: 'switch', label: 'Switch to a cheaper model' },
  { value: 'alert', label: 'Only alert' },
];
const SPANS: { value: Span; label: string }[] = [{ value: 'day', label: 'Day' }, { value: 'month', label: 'Month' }];
const MAX = 1000; // the server takes at most this many callers and tenants in one write
const ALERT = 0.8; // the alert of a quota that names none

// Noun is what a list calls the callers it sets a quota on, one and many: "agent" and "agents" on the Agents tab.
type Noun = readonly [one: string, many: string];
const CALLERS: Noun = ['caller', 'callers'];

// nounOf is "3 callers", "2 tenants", "1 caller and 2 tenants". One caller alone is its name, as the Agents list's
// other drawers name the one row they act on; mark draws the name (in the code font, for a toast). noun is the
// list's own word for its callers ("3 agents").
function nounOf(callers: string[], tenants: number, mark: (name: string) => string = (n) => n, noun: Noun = CALLERS): string {
  if (callers.length === 1 && !tenants) return mark(callers[0]);
  return [callers.length ? howMany(callers.length, noun[0], noun[1]) : '', tenants ? howMany(tenants, 'tenant') : ''].filter(Boolean).join(' and ');
}
const inCode = (name: string) => `\`${name}\``;

// fromSpec reads a stored budget spec as a quota, for the review's "before", as the server reads one.
function fromSpec(spec: unknown): QuotaFields | null {
  if (!spec || typeof spec !== 'object') return null;
  const s = spec as BudgetSpec;
  const atLimit: AtLimit = s.mode === 'observe' ? 'alert' : s.hard ? 'block' : s.switch_to ? 'switch' : 'alert';
  return {
    limit_usd: s.limit, window: s.window === 'day' ? 'day' : 'month', alert_at: s.alert_at?.[0] ?? ALERT, at_limit: atLimit,
    ...(atLimit === 'switch' ? { switch_to: s.switch_to } : {}),
  };
}

// quotaResult reads PUT /admin/v1/quotas as a bulk result: each budget change becomes its caller's or
// tenant's quota before and after, so the review names the caller, not the budget. A quota answered with
// no change is already as asked.
export function quotaResult(r: QuotaSetResult): BulkResult {
  const byBudget = new Map(r.quotas.map((q) => [q.budget, q]));
  const changed = new Set(r.changes.map((c) => c.name));
  const changes = r.changes.map((c): Change => {
    const q = byBudget.get(c.name);
    if (!q) return c;
    const kind = q.caller !== undefined ? 'caller' : 'tenant';
    return {
      ...c, kind: kind as unknown as Change['kind'], name: q.caller ?? q.tenant ?? c.name,
      before: fromSpec(c.before) as unknown as Change['before'], after: { ...q } as unknown as Change['after'],
    };
  });
  const unchanged = r.quotas.filter((q) => !changed.has(q.budget)).map((q) => (q.caller !== undefined ? `caller ${q.caller}` : `tenant ${q.tenant ?? ''}`));
  return { change_set: r.change_set, changes, unchanged, warnings: r.warnings };
}

// describeQuota is a quota change in sentences: what changed, and what is already spent of the new quota
// when that is past its alert; past the quota itself, what starts once it applies.
export function describeQuota(c: Change): string[] | undefined {
  const kind: string = c.kind;
  if (kind !== 'caller' && kind !== 'tenant') return undefined;
  const b = c.before as unknown as QuotaFields | null;
  const a = c.after as unknown as QuotaFields | null;
  const amount = (q: QuotaFields | null) => (q ? `${limitText(q.limit_usd)} ${perWindow(q.window)}` : 'none');
  // A quota removed has no after.
  if (!a) return [`Quota: ${amount(b)} → none.`];
  const lines: string[] = [];
  if (!b || b.limit_usd !== a.limit_usd || b.window !== a.window) lines.push(`Quota: ${amount(b)} → ${amount(a)}.`);
  if (!b || b.at_limit !== a.at_limit || (b.switch_to ?? '') !== (a.switch_to ?? '')) {
    lines.push(`At the limit: ${b ? atLimitWords(b, true) : 'none'} → ${atLimitWords(a, true)}.`);
  }
  if (!b || b.alert_at !== a.alert_at) lines.push(`Alert at: ${b ? percent(b.alert_at) : 'none'} → ${percent(a.alert_at)}.`);
  if (a.spent_usd !== undefined && a.share !== undefined) {
    const when = a.window === 'day' ? 'today' : 'this month';
    const until = `until the ${a.window === 'day' ? 'day' : 'month'} starts over`;
    if (a.share >= 1) {
      const then = a.at_limit === 'block' ? `its calls are refused ${until}`
        : a.at_limit === 'switch' ? `its calls run on \`${a.switch_to ?? ''}\` ${until}`
          : 'it alerts, and its calls go ahead';
      lines.push(`Already spent ${money(a.spent_usd)} ${when}, over the new quota of ${limitText(a.limit_usd)}: once it applies, ${then}.`);
    } else if (a.share >= a.alert_at) {
      lines.push(`Already spent ${money(a.spent_usd)} ${when}, ${percent(a.share)} of the new quota.`);
    }
  }
  return lines;
}

// sendQuota is the drawer's send: the quota route, read as a bulk result. A real write reads the budgets again.
export function sendQuota(req: QuotaRequest): (o: SendOptions) => Promise<BulkResult> {
  return async (o) => {
    const r = await api.send<QuotaSetResult>('PUT', '/admin/v1/quotas', req, { dryRun: o.dryRun, reason: o.reason, onBehalfOf: o.onBehalfOf });
    if (!o.dryRun) reloadKinds(['budget']);
    return quotaResult(r);
  };
}

// removedResult reads a change set that deletes quota budgets as a bulk result: each deleted budget becomes its
// caller's or tenant's quota before, and none after, so the review names the caller, not the budget.
export function removedResult(r: BulkResult, quotas: Quota[]): BulkResult {
  const byBudget = new Map(quotas.map((q) => [q.budget, q]));
  return {
    ...r,
    changes: r.changes.map((c): Change => {
      const q = byBudget.get(c.name);
      if (!q) return c;
      return {
        ...c, kind: (q.caller !== undefined ? 'caller' : 'tenant') as unknown as Change['kind'], name: q.caller ?? q.tenant ?? c.name,
        before: fromSpec(c.before) as unknown as Change['before'], after: null as unknown as Change['after'],
      };
    }),
  };
}

// RemoveQuotaDrawer removes the quota of each caller or tenant: it deletes their quota budgets, as one change set when
// there are two or more. The review names each one with its quota.
export function RemoveQuotaDrawer({ quotas, noun: word, onClose, onApplied }: {
  quotas: Quota[]; noun?: Noun; onClose(): void; onApplied(res: BulkResult, message: string): void;
}) {
  const callers = quotas.flatMap((q) => (q.caller !== undefined ? [q.caller] : []));
  const noun = nounOf(callers, quotas.length - callers.length, undefined, word);
  const write = sendWrites(quotas.map((q) => ({ kind: 'budget' as const, name: q.budget, delete: true })), `Remove the quota of ${noun}`);
  return (
    <BulkDrawer title="Remove quota" noun={noun} danger describe={describeQuota}
      send={async (o) => removedResult(await write(o), quotas)}
      applyLabel={(n) => (n === 1 ? 'Remove 1 quota' : `Remove ${count(n)} quotas`)}
      onClose={onClose} onApplied={(res) => onApplied(res, `Removed the quota of ${nounOf(callers, quotas.length - callers.length, inCode, word)}.`)}>
      <p className="qt-intro">Each one's quota budget is deleted, so a quota no longer counts or limits its calls.</p>
    </BulkDrawer>
  );
}

// sameQuota is the quota every one has when they all have the same one, so the form starts from it.
function sameQuota(qs: (Quota | undefined)[]): Quota | undefined {
  const key = (q?: Quota) => (q ? [q.limit_usd, q.window, q.alert_at, q.at_limit, q.switch_to ?? ''].join('|') : '');
  return qs[0] && qs.every((q) => key(q) === key(qs[0])) ? qs[0] : undefined;
}

// specOf reads a model object's spec.
const specOf = (o: ApiObject): ModelSpec => o.spec as unknown as ModelSpec;
// code is a name in backticks, which ChangeLine draws in mono.
const code = (name: string) => `\`${name}\``;

// modelPrice is a model's line in the Switch to list: its price per 1M tokens.
const modelPrice = (o: ApiObject): string | undefined => {
  const { prices } = listPrices(specOf(o));
  return prices.length ? priceText(prices) : undefined;
};

// switchOptions are the models Switch to offers: those that answer chat calls, the cheapest output first, each with its
// price per 1M tokens; a model with no price comes last. bobr cannot know which models a caller's calls run on, so it
// orders them all rather than leaving out the dearer ones.
export function switchOptions(models: ApiObject[]): Option[] {
  const outOf = (o: ApiObject) => {
    const rates = listPrices(specOf(o)).prices.map((p) => p.output ?? 0).filter((v) => v > 0);
    return rates.length ? Math.min(...rates) : Infinity;
  };
  return models.filter((o) => (specOf(o).types ?? []).includes('chat'))
    .map((o) => ({ o, out: outOf(o) }))
    .sort((a, b) => (a.out === b.out ? a.o.name.localeCompare(b.o.name) : a.out - b.out))
    .map(({ o }) => ({ value: o.name, hint: modelPrice(o) }));
}

const OUT = 4096; // the output tokens a hold counts when nothing sets a maximum (internal/budget/estimator.go)
const SEEN = 5; // the similar tries a hold needs before it is what they cost, not the worst case (internal/budget/estimator.go)
const SHOWN = 3; // the warning names this many models, then "and N more"

// leastHold is the least a call on the model holds before it runs, at its cheapest price: its max output tokens at the
// output price, or one unit of a price by the unit. The input comes on top, so a hold is never less.
function leastHold(spec: ModelSpec): number {
  const out = spec.capabilities?.max_output_tokens || OUT;
  const holds = listPrices(spec).prices.filter(priced)
    .map((p) => (!p.input && !p.output && (p.per_unit ?? 0) > 0 ? p.per_unit! : (out * (p.output ?? 0)) / 1e6));
  return holds.length ? Math.min(...holds) : 0;
}

// holdWarning says when a hard quota of limitUsd refuses calls while bobr has seen fewer than SEEN similar ones: the
// models whose least hold is more than the limit, or undefined when none is.
export function holdWarning(models: ApiObject[], limitUsd: number): string | undefined {
  const withPrice = models.filter((o) => leastHold(specOf(o)) > 0);
  const over = withPrice.filter((o) => leastHold(specOf(o)) > limitUsd).map((o) => o.name);
  if (!over.length) return undefined;
  const lead = `A quota that blocks holds what a call could cost before it runs. Once bobr has seen ${count(SEEN)} similar calls, that is the most 95 in 100 of them cost; until then, it is the call's input plus its max tokens of output, ${count(OUT)} tokens when nothing sets a maximum.`;
  const until = `while bobr has seen fewer than ${count(SEEN)} similar calls. A refused call does not count as one.`;
  const limit = limitText(limitUsd);
  if (over.length === withPrice.length && over.length > 1) {
    return `${lead} On every model with a price that output alone costs more than ${limit}, so every call is refused ${until}`;
  }
  const names = over.length > SHOWN ? [...over.slice(0, SHOWN).map(code), `${count(over.length - SHOWN)} more`] : over.map(code);
  return `${lead} On ${andList(names)} that output alone costs more than ${limit}, so ${over.length === 1 ? 'its' : 'their'} calls are refused ${until}`;
}

export function QuotaDrawer({ callers = [], tenants = [], quotas, noun: word, onClose, onApplied }: {
  callers?: string[]; tenants?: string[]; quotas: Quota[]; noun?: Noun; onClose(): void; onApplied(res: BulkResult, message: string): void;
}) {
  const [start] = useState(() => sameQuota([
    ...callers.map((n) => quotas.find((q) => q.caller === n)),
    ...tenants.map((n) => quotas.find((q) => q.tenant === n)),
  ]));
  const [limit, setLimit] = useState<number | null>(start?.limit_usd ?? null);
  const [span, setSpan] = useState<Span>(start?.window ?? 'month');
  const [alert, setAlert] = useState<number | null>(Math.round((start?.alert_at ?? ALERT) * 100));
  const [atLimit, setAtLimit] = useState<AtLimit>(start?.at_limit ?? 'block');
  const [switchTo, setSwitchTo] = useState<string | null>(start?.switch_to ?? null);
  const models = useObjects('model');
  const warning = holdWarning(models.data ?? [], limit ?? 0);

  const problem = limit === null || limit <= 0 ? 'Enter a quota above $0.'
    : alert === null || alert < 1 || alert > 99 || !Number.isInteger(alert) ? 'Enter an alert from 1% to 99% of the quota.'
      : atLimit === 'switch' && !switchTo ? 'Pick the model to switch to.' : undefined;
  const req: QuotaRequest = {
    ...(callers.length ? { callers } : {}), ...(tenants.length ? { tenants } : {}),
    limit_usd: limit ?? 0, window: span, alert_at: (alert ?? ALERT * 100) / 100, at_limit: atLimit,
    ...(atLimit === 'switch' && switchTo ? { switch_to: switchTo } : {}),
  };
  const noun = nounOf(callers, tenants.length, undefined, word);
  const until = `until the ${span} starts over`;
  const hint = atLimit === 'block' ? `Calls get an error ${until}.`
    : atLimit === 'switch' ? `Calls go on, on the model below, ${until}.` : 'Calls go on as before; the quota only counts and alerts.';
  return (
    <BulkDrawer
      title="Set quota" noun={noun} problem={problem} send={sendQuota(req)} describe={describeQuota}
      onClose={onClose}
      onApplied={(res) => onApplied(res, `Set a quota of ${limitText(limit ?? 0)} ${perWindow(span)} on ${nounOf(callers, tenants.length, inCode, word)}.`)}
    >
      <p className="qt-intro">Each one gets its own quota, a budget limited to it. Remove quota takes it off again.</p>
      <Field label="Quota"><NumberField value={limit} onChange={setLimit} unit="USD" above={0} /></Field>
      <Field label="Per"><Segmented<Span> label="Per" value={span} options={SPANS} onChange={setSpan} /></Field>
      <Field label="Alert at"><NumberField value={alert} onChange={setAlert} unit="% of quota" min={1} max={99} integer /></Field>
      <Field label="At the limit" hint={hint}>
        <Segmented<AtLimit> label="At the limit" value={atLimit} options={AT_LIMIT} onChange={setAtLimit} />
      </Field>
      {atLimit === 'block' && limit !== null && limit > 0 && warning && <p className="qt-hold"><ChangeLine text={warning} /></p>}
      {atLimit === 'switch' && (
        <Field label="Switch to">
          <Combobox value={switchTo} options={switchOptions(models.data ?? [])} onChange={setSwitchTo} placeholder="Pick a model"
            emptyText="No model answers chat calls." loading={models.loading} aria-label="Switch to" />
        </Field>
      )}
    </BulkDrawer>
  );
}

// quotaAction is a list's Set quota: field says whether the rows are callers or tenants, nameOf reads each
// row's name, quotas are the quotas the list read (for the form's start). A person takes a quota too: a
// quota is by caller name. noun is the list's word for its callers, one and many, in the drawer's title and the
// toast; without it they are callers.
export function quotaAction<T>(o: { field: 'caller' | 'tenant'; nameOf(t: T): string; quotas: Quota[]; noun?: Noun }): ListAction<T> {
  return {
    key: 'quota', label: 'Set quota',
    why: (picked) => (picked.length > MAX ? `Set a quota on at most ${count(MAX)} at once` : undefined),
    Drawer: ({ picked, onClose, onApplied }: ActionProps<T>) => {
      const names = picked.map((t) => o.nameOf(t));
      return <QuotaDrawer {...(o.field === 'caller' ? { callers: names } : { tenants: names })} quotas={o.quotas} noun={o.noun} onClose={onClose} onApplied={onApplied} />;
    },
  };
}

// removeQuotaAction is a list's Remove quota: it removes the quota of each ticked row that has one. It sits beside Set
// quota, not with the bar's danger actions: one step in history undoes it.
export function removeQuotaAction<T>(o: { field: 'caller' | 'tenant'; nameOf(t: T): string; quotas: Quota[]; noun?: Noun }): ListAction<T> {
  const of = (picked: T[]) => picked.flatMap((t) => o.quotas.filter((q) => q[o.field] === o.nameOf(t)));
  return {
    key: 'unquota', label: 'Remove quota',
    why: (picked) => {
      const n = of(picked).length;
      if (n > MAX) return `Remove at most ${count(MAX)} quotas at once`;
      return n ? undefined : picked.length === 1 ? 'It has no quota' : 'None of these has a quota';
    },
    Drawer: ({ picked, onClose, onApplied }: ActionProps<T>) => <RemoveQuotaDrawer quotas={of(picked)} noun={o.noun} onClose={onClose} onApplied={onApplied} />,
  };
}
