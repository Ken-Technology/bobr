// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The tenants list: every tenant seen in the ledger in the last 30 days, and every tenant with a
// live key or a stored pick, with its spend split by who paid, its keys and its picks.
import { type ReactNode, useState } from 'react';
import type { ApiObject, SpendReport } from '../../api/types';
import { count, money } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Card, EmptyState, ErrorState, Pill, Status } from '../../ui/kit';
import { isNotBuilt, type Pick, refusal, since30, summarize, type TenantKeyItem, type TenantRow, useAll, useStale } from './tenants';

const usd = (n?: number) => (n === undefined ? '-' : money(n));
const counted = (n: number, what: string) => `${count(n)} ${what}${n === 1 ? '' : 's'}`;

function keysText(r: TenantRow, known: boolean): ReactNode {
  if (!known) return '-';
  if (!r.failingKeys) return <span className={r.keys ? undefined : 'muted'}>{count(r.keys)}</span>;
  return <>{count(r.keys)} · <Status tone="warn">{count(r.failingKeys)} failing</Status></>;
}

function picksText(r: TenantRow, known: boolean): ReactNode {
  if (!known) return '-';
  if (!r.stalePicks) return <span className={r.picks ? undefined : 'muted'}>{count(r.picks)}</span>;
  return <>{count(r.picks)} · <Pill tone="amber">{count(r.stalePicks)} stale</Pill></>;
}

export function Tenants() {
  // Computed once, so the queries stay the same and do not read again on each render.
  const [since] = useState(() => since30());
  const spend = useApi<SpendReport>('/admin/v1/spend', { by: 'tenant', since, limit: 1000 });
  const paid = useApi<SpendReport>('/admin/v1/spend', { by: 'tenant', since, limit: 1000, payer: 'tenant' });
  const keys = useAll<TenantKeyItem>('/admin/v1/tenant-keys', 'keys');
  const picks = useAll<Pick>('/admin/v1/picks', 'picks');
  const overrides = useApi<ApiObject[]>('/admin/v1/objects/override');
  const stale = useStale(picks.items);

  const keysStub = isNotBuilt(keys.error);
  const picksStub = isNotBuilt(picks.error);
  const failed = [
    !keysStub && keys.error && { error: keys.error, retry: keys.reload },
    !picksStub && picks.error && { error: picks.error, retry: picks.reload },
    overrides.error && { error: overrides.error, retry: overrides.reload },
  ].filter((f): f is { error: unknown; retry: () => void } => !!f);

  const notes: string[] = [];
  if (spend.error) notes.push(`Spend by tenant could not be read: ${refusal(spend.error)}`);
  else if (paid.error) notes.push(`The payer split could not be read: ${refusal(paid.error)}`);
  if (keysStub) notes.push('Tenant keys are not built yet.');
  if (picksStub) notes.push('Stored picks are not built yet.');
  if (keys.more) notes.push('Showing the first 10,000 keys.');
  if (picks.more) notes.push('Showing the first 10,000 picks.');

  let body: ReactNode = null;
  if (failed.length) {
    body = <ErrorState error={failed[0].error} onRetry={() => failed.forEach((f) => f.retry())} />;
  } else if (!(spend.loading || paid.loading || keys.loading || picks.loading || overrides.loading)) {
    const rows = summarize({
      spend: spend.error ? undefined : (spend.data?.rows ?? []),
      tenantPaid: paid.error ? undefined : (paid.data?.rows ?? []),
      keys: keys.items,
      picks: picks.items,
      overrides: overrides.data ?? [],
      stale,
    });
    body = rows.length ? (
      <Card className="tn-list">
        <div className="tn-tr tn-tenants th">
          <span>Tenant</span>
          <span className="tn-r">Spend, 30 days</span>
          <span className="tn-r">Operator</span>
          <span className="tn-r">Tenant keys</span>
          <span>Keys</span>
          <span>Picks</span>
          <span />
        </div>
        {rows.map((r) => (
          <div
            key={r.tenant}
            className="tn-tr tn-tenants tn-click"
            // The tenant is a link; the rest of the row opens it too.
            onClick={(e) => {
              if (!(e.target as HTMLElement).closest('a,button')) navigate(href('tenants', r.tenant));
            }}
          >
            <a className="mono tn-name" href={href('tenants', r.tenant)}>{r.tenant}</a>
            <span className="tn-r tn-cost">{usd(r.costUSD)}</span>
            <span className="tn-r tn-operator">{usd(r.operatorUSD)}</span>
            <span className="tn-r tn-tenant">{usd(r.tenantUSD)}</span>
            <span className="tn-keys">{keysText(r, !keys.error)}</span>
            <span className="tn-picks">{picksText(r, !picks.error)}</span>
            <span className="tn-flags">
              {r.privacy && <Pill tone="violet" title="An override for this tenant sets a privacy requirement">privacy</Pill>}
              {/* A phone hides the keys and picks columns; there, their problems show here. */}
              {r.failingKeys > 0 && <Status tone="warn" className="only-phone">{counted(r.failingKeys, 'failing key')}</Status>}
              {r.stalePicks > 0 && <Pill tone="amber" className="only-phone">{counted(r.stalePicks, 'stale pick')}</Pill>}
            </span>
          </div>
        ))}
      </Card>
    ) : (
      <EmptyState title="No tenants in the last 30 days.">A call names its tenant in the X-Bobr-Tenant header.</EmptyState>
    );
  }

  return (
    <>
      <SectionHeader tab="tenants" />
      <div className="scroll">
        <div className="content">
          {notes.map((n) => <p key={n} className="tn-note">{n}</p>)}
          {body}
        </div>
      </div>
    </>
  );
}
