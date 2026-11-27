// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt cache page: how well each operation uses its vendors' own prompt caches over the last 7 or
// 30 days, grouped by tier. It reads GET /admin/v1/cache/report, /plans and /alerts. Until a route's
// task is merged it answers "is not built yet": the page then says prediction is not on this server, or
// leaves out the chips or badges that route feeds.
import { type ReactNode, useState } from 'react';
import { ago, count, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { EmptyState, ErrorState, PageHeader, Pill, Segmented, Tabs } from '../../ui/kit';
import { CACHE_TABS } from '../cache/Responses';
import { type PcOperation, pcChips, pcDayLabel, pcGroups, pcNotBuilt, pcPts, pcWindow } from './data';
import { Drawer } from './Drawer';
import type { CacheAlertList, CachePlanList, CachePlanRecord, CacheReport, CacheReportRow, CacheTier, PcWindow } from './types';

const WINDOWS: { value: PcWindow; label: string }[] = [
  { value: '7d', label: '7 d' },
  { value: '30d', label: '30 d' },
];

const TIER: Record<CacheTier, { label: string; hint: string }> = {
  hot: { label: 'Hot', hint: 'predicted to read 80% or more' },
  warm: { label: 'Warm', hint: 'from 50%' },
  cold: { label: 'Cold', hint: 'under 50%' },
  none: { label: 'None', hint: 'no prompt cache, or prompts too short' },
  unknown: { label: 'Unknown', hint: 'under 50 calls in 7 days' },
};

// pcLink is the page in window w, with operation's drawer open when it is set.
export function pcLink(w: PcWindow, operation?: string): string {
  return `${operation ? href('prompt-cache', operation) : '#/prompt-cache'}?window=${w}`;
}

const planKey = (operation: string, variant: string) => `${operation}\u0000${variant}`;

export function PromptCache({ open, query }: { open?: string; query: URLSearchParams }) {
  const win: PcWindow = query.get('window') === '30d' ? '30d' : '7d';
  // now is fixed while the page is shown, so the window's query stays the same between renders.
  const [now] = useState(() => new Date());
  const { since, until } = pcWindow(win, now);
  const report = useApi<CacheReport>('/admin/v1/cache/report', { since, until });
  const plans = useApi<CachePlanList>('/admin/v1/cache/plans');
  const alerts = useApi<CacheAlertList>('/admin/v1/cache/alerts', { since });

  const active = new Map<string, CachePlanRecord>();
  for (const p of plans.data?.plans ?? []) if (p.active) active.set(planKey(p.operation, p.variant), p);
  // below is the latest day each operation closed below its prediction.
  const below = new Map<string, string>();
  for (const a of alerts.data?.alerts ?? []) {
    if (a.type !== 'cache.below_prediction') continue;
    const day = below.get(a.operation);
    if (!day || a.day > day) below.set(a.operation, a.day);
  }

  let body: ReactNode = null;
  if (report.error) {
    body = pcNotBuilt(report.error) ? (
      <EmptyState className="pc-empty" title="Prediction is not on this server yet">
        This server does not predict vendor prompt caches yet. The page fills in once it does.
      </EmptyState>
    ) : (
      <ErrorState className="pc-empty" error={report.error} onRetry={report.reload} />
    );
  } else if (report.data) {
    const groups = pcGroups(report.data.rows);
    body = groups.length === 0 ? (
      <EmptyState className="pc-empty" title="No operation has recorded calls in this window." />
    ) : (
      groups.map((g) => (
        <section key={g.tier} className="pc-group" aria-label={TIER[g.tier].label}>
          <h2 className="pc-gh">
            <span className={`pc-tier pc-tier-${g.tier}`} />
            {TIER[g.tier].label}
            <span className="pc-n">{g.operations.length}</span>
            <span className="pc-hint">{TIER[g.tier].hint}</span>
          </h2>
          <div className="pc-grid">
            {g.operations.map((op) => (
              <OpCard key={op.operation} op={op} plans={active} below={below.get(op.operation)} onOpen={() => navigate(pcLink(win, op.operation))} />
            ))}
          </div>
        </section>
      ))
    );
  }

  // A failure of plans or alerts shows here; one that is not built only leaves out its chips or badges.
  const side = [plans, alerts].filter((r) => r.error && !pcNotBuilt(r.error));
  const opRows = report.data?.rows.filter((r) => r.operation === open);

  return (
    <div className="pc">
      <PageHeader
        icon="layers"
        title="Cache"
        tabs={<Tabs className="hide-phone" value="prompt" tabs={CACHE_TABS} />}
        actions={<Segmented<PcWindow> className="pc-win" label="Window" value={win} options={WINDOWS} onChange={(w) => navigate(pcLink(w, open))} />}
      />
      <Tabs className="pc-subtabs" value="prompt" tabs={CACHE_TABS} />
      <div className="scroll">
        <div className="content">
          {side.map((r, i) => <ErrorState key={i} className="pc-side" error={r.error} onRetry={r.reload} />)}
          {body}
        </div>
      </div>
      {open && (
        <Drawer
          key={open}
          operation={open}
          rows={opRows}
          since={since}
          until={until}
          plans={plans}
          onClose={() => navigate(pcLink(win))}
        />
      )}
    </div>
  );
}

function OpCard({ op, plans, below, onOpen }: { op: PcOperation; plans: Map<string, CachePlanRecord>; below?: string; onOpen(): void }) {
  const variants = [...new Set(op.rows.map((r) => r.variant))];
  const many = variants.length > 1;
  return (
    // The whole card opens the drawer; the button inside is its keyboard way in, and its click bubbles here.
    <article className="card pc-card" aria-label={op.operation} onClick={onOpen}>
      <div className="pc-ch">
        <button type="button" className="pc-open mono" aria-label={`Open ${op.operation}`}>{op.operation}</button>
        {below && (
          <Pill tone="amber" className="pc-below" title={`Closed ${pcDayLabel(below)} more than 10 points below its prediction`}>
            Below prediction
          </Pill>
        )}
      </div>
      <div className="pc-line pc-lh" aria-hidden="true">
        <span />
        <span>Calls</span>
        <span>Predicted</span>
        <span>Achieved</span>
        <span>30 d error</span>
      </div>
      {variants.map((v) => {
        const plan = plans.get(planKey(op.operation, v));
        const chips = plan ? pcChips(plan.plan) : [];
        return (
          <div key={v} className="pc-variant">
            {op.rows.filter((r) => r.variant === v).map((r) => (
              <Line key={`${r.vendor}/${r.vendor_model}`} r={r} variant={many ? v : undefined} />
            ))}
            {chips.length > 0 && (
              <div className="pc-chips" title={many ? `The plan in force for variant ${v}` : 'The plan in force'}>
                {chips.map((c) => <Pill key={c} className="pc-chip mono">{c}</Pill>)}
              </div>
            )}
          </div>
        );
      })}
    </article>
  );
}

function Line({ r, variant }: { r: CacheReportRow; variant?: string }) {
  const age = r.computed_at ? `computed ${ago(r.computed_at)}` : 'not computed yet';
  return (
    <div className="pc-line" title={`${r.vendor_model}, ${age}`}>
      <span className="pc-who">
        {variant !== undefined && <span className="pc-var mono">{variant}</span>}
        <span className="mono">{r.vendor}</span>
      </span>
      <span className="pc-calls">{count(r.calls)}</span>
      <Share kind="pred" value={r.predicted_read} />
      <Share kind="ach" value={r.achieved_read} />
      <span className="pc-err">{pcPts(r.error_30d)}</span>
    </div>
  );
}

function Share({ kind, value }: { kind: 'pred' | 'ach'; value: number | null }) {
  return (
    <span className={`pc-share pc-${kind}`}>
      <span className="pc-bar"><i style={value === null ? undefined : { width: `${Math.min(100, Math.max(0, value * 100))}%` }} /></span>
      <span className="pc-pct">{value === null ? '-' : percent(value)}</span>
    </span>
  );
}
