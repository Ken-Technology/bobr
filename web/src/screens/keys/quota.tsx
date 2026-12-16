// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Quotas: a quota is a budget limited to one caller (a key, an agent's key, a person) or one tenant. The
// server lists them with what each has spent in its current window (GET /admin/v1/quotas). QuotaCell is a
// list row's quota: a thin bar over "$412.06 of $1,000 a month", or "No quota".
import { type ReactElement, useCallback } from 'react';
import type { Quota, QuotaList } from '../../api/types';
import { count, money, moneyShort, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import './quota.css';

export type { Quota } from '../../api/types';

// useQuotas reads every quota of the project; of finds the quota of one caller or tenant by its name.
export function useQuotas(): { data?: Quota[]; error?: unknown; loading: boolean; reload(): void; of(field: 'caller' | 'tenant', name: string): Quota | undefined } {
  const r = useApi<QuotaList>('/admin/v1/quotas');
  const data = r.data?.quotas;
  const of = useCallback((field: 'caller' | 'tenant', name: string) => data?.find((q) => q[field] === name), [data]);
  return { data, error: r.error, loading: r.loading, reload: r.reload, of };
}

// limitText is a quota's limit: "$1,000" when whole, else to the cent.
export const limitText = (usd: number): string => (Number.isInteger(usd) ? `$${count(usd)}` : money(usd));
export const perWindow = (w: string): string => (w === 'day' ? 'a day' : 'a month');

// quotaParts are a quota's text in the two pieces a narrow cell wraps between: "$412.06 of", "$1,000 a month".
const quotaParts = (q: Quota): [string, string] => [`${moneyShort(q.spent_usd)} of`, `${limitText(q.limit_usd)} ${perWindow(q.window)}`];

// quotaText is "$412.06 of $1,000 a month".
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

// QuotaCell is a row's quota: amber from the quota's alert on, the bar full past the limit. Its text keeps
// to one line where the table has room, else wraps after "of", so the column takes little of a full table.
export function QuotaCell({ q }: { q?: Quota }): ReactElement {
  if (!q) return <span className="qt-none">No quota</span>;
  const warn = q.share >= q.alert_at;
  const [spent, limit] = quotaParts(q);
  return (
    <span className={warn ? 'qt warn' : 'qt'} title={`${percent(q.share)} used; at the limit: ${atLimitWords(q)}`}>
      <span className="qt-bar" aria-hidden="true">
        <span className="qt-fill" style={{ width: `${Math.min(100, Math.max(0, q.share * 100))}%` }} />
      </span>
      <span className="qt-t"><span className="qt-nw">{spent}</span> <span className="qt-nw">{limit}</span></span>
    </span>
  );
}
