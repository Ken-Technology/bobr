// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Quotas: a quota is a budget limited to one caller (a key, an agent's key, a person) or one tenant. The
// server lists them with what each has spent in its current window (GET /admin/v1/quotas). QuotaCell is a
// list row's quota: the kit's Meter, thin, over "$412.06 of $1,000.00 a month", past the limit with what that
// does to the calls (red only when it blocks them), or "No quota".
import { type ReactElement, type ReactNode, useCallback } from 'react';
import type { Quota, QuotaList } from '../../api/types';
import { money, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { EntityLink } from '../../ui/EntityLink';
import { Meter } from '../../ui/Meter';
import './quota.css';

export type { Quota } from '../../api/types';

// useQuotas reads every quota of the project; of finds the quota of one caller or tenant by its name.
export function useQuotas(): { data?: Quota[]; error?: unknown; loading: boolean; reload(): void; of(field: 'caller' | 'tenant', name: string): Quota | undefined } {
  const r = useApi<QuotaList>('/admin/v1/quotas');
  const data = r.data?.quotas;
  const of = useCallback((field: 'caller' | 'tenant', name: string) => data?.find((q) => q[field] === name), [data]);
  return { data, error: r.error, loading: r.loading, reload: r.reload, of };
}

// limitText is a quota's limit, as money writes it: "$1,000.00".
export const limitText = (usd: number): string => money(usd);
export const perWindow = (w: string): string => (w === 'day' ? 'a day' : 'a month');

// quotaParts are a quota's text in the two pieces a narrow cell wraps between: "$412.06 of", "$1,000.00 a month".
const quotaParts = (q: Quota): [string, string] => [`${money(q.spent_usd)} of`, `${limitText(q.limit_usd)} ${perWindow(q.window)}`];

// quotaText is "$412.06 of $1,000.00 a month".
export function quotaText(q: Quota): string {
  return quotaParts(q).join(' ');
}

// atLimitWords is what a quota does once used up; mono puts the model in backticks, for a review sentence.
export function atLimitWords(q: Pick<Quota, 'at_limit' | 'switch_to'>, mono = false): string {
  if (q.at_limit === 'block') return 'block calls';
  if (q.at_limit === 'alert') return 'only alert';
  const model = q.switch_to ?? '';
  return `switch to ${mono ? `\`${model}\`` : model}`;
}

// overWords is what a quota past its limit does to its holder's calls now, for its cell. One that blocks is
// "Blocking", the word of a budget that blocks (ui/status.ts): it still does.
export function overWords(q: Pick<Quota, 'at_limit' | 'switch_to'>): ReactNode {
  if (q.at_limit === 'block') return 'Blocking';
  if (q.at_limit === 'alert') return 'Over, alerting only';
  return <>Switched to <span className="mono">{q.switch_to ?? ''}</span></>;
}

// quotaTone is a quota's color, the one mapping every bar and line of a quota reads, and Home's for a budget
// (budgets/budgets.ts, fillTone): none under its alert, amber from the alert on, and once used up red only when it
// blocks calls. A used-up quota that only alerts, or moves its calls to another model, lets them through: amber.
export function quotaTone(q: Pick<Quota, 'share' | 'alert_at' | 'at_limit'>): 'fail' | 'warn' | undefined {
  if (q.share >= 1) return q.at_limit === 'block' ? 'fail' : 'warn';
  return q.share >= q.alert_at ? 'warn' : undefined;
}

// quotaClass is the class of a quota's cell by that color: "qt over" in red, "qt warn" in amber, else "qt".
export function quotaClass(q: Pick<Quota, 'share' | 'alert_at' | 'at_limit'>): string {
  const tone = quotaTone(q);
  return tone === 'fail' ? 'qt over' : tone === 'warn' ? 'qt warn' : 'qt';
}

// QuotaBar is a quota's used share as the kit's Meter in its small size: grey, amber from the quota's alert on and
// red once it is used up and blocks (quotaTone). It is named by whose quota it is ("ci-bot quota used"), and the
// text beside it says the amounts.
export function QuotaBar({ q }: { q: Quota }): ReactElement {
  return <Meter className="qt-bar" size="sm" value={q.share} tone={quotaTone(q)} label={`${q.caller ?? q.tenant ?? q.budget} quota used`} />;
}

// QuotaCell is a row's quota: its bar amber from the quota's alert on, and past the limit a line that says what that
// does to the calls, red when it blocks them and amber when it lets them through. With linkBudget, a quota that blocks names its budget as a link: "Blocked by quota.caller.ci-bot". Its text
// keeps to one line where the table has room, else wraps after "of", so the column takes little of a full table.
export function QuotaCell({ q, linkBudget = false }: { q?: Quota; linkBudget?: boolean }): ReactElement {
  if (!q) return <span className="qt-none">No quota</span>;
  const over = q.share >= 1;
  const [spent, limit] = quotaParts(q);
  return (
    <span className={quotaClass(q)} title={`${percent(q.share)} used; at the limit: ${atLimitWords(q)}`}>
      <QuotaBar q={q} />
      <span className="qt-t"><span className="qt-nw">{spent}</span> <span className="qt-nw">{limit}</span></span>
      {over && (linkBudget && q.at_limit === 'block'
        ? <span className="qt-over">{'Blocked by '}<EntityLink kind="budget" name={q.budget} preview={false} className="qt-bud" title={q.budget} /></span>
        : <span className="qt-over">{overWords(q)}</span>)}
    </span>
  );
}
