// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One operation beside the list: its read shares day by day, the levers of its plans, their history, the
// fitted vendor caches and its recent misses. Each section reads its own route and says so on its own
// when the route is not built yet or fails.
import { type ReactNode, useCallback, useEffect, useMemo, useState } from 'react';
import { api, type Query } from '../../api/client';
import { ago, count, dateShort, money, percent, tokens } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { ChartCard } from '../../ui/ChartCard';
import { LineChart } from '../../ui/charts/LineChart';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink, entityHref } from '../../ui/EntityLink';
import { Section } from '../../ui/form';
import { EmptyState, ErrorState } from '../../ui/kit';
import { Peek } from '../../ui/Peek';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { type PcFit, type PcShares, pcChips, pcDayLabel, pcDayShares, pcDays, pcFits, pcLever, pcMisses, pcNotBuilt, pcPts } from './data';
import type { CacheCalibrationList, CacheExplanation, CacheLeverResult, CachePlanList, CachePlanRecord, CacheReport, CacheReportRow, CallList } from './types';

interface Read<T> { data?: T; error?: unknown; reload(): void }
interface Ask { path: string; query?: Query }

// useAll reads every request of asks together with GET; null asks nothing. The answers come in the
// order asked, or the first error; each holds every request's own answer or error. A new list of asks
// (compared as JSON) reads again.
function useAll<T>(asks: Ask[] | null): Read<T[]> & { each?: PromiseSettledResult<T>[] } {
  const key = asks === null ? null : JSON.stringify(asks);
  const [answer, setAnswer] = useState<{ key: string; data?: T[]; error?: unknown; each?: PromiseSettledResult<T>[] } | null>(null);
  const [tick, setTick] = useState(0);
  useEffect(() => {
    if (asks === null || key === null) return;
    let live = true;
    setAnswer((a) => (a && a.key === key && a.data ? { key, data: a.data, each: a.each } : null));
    void Promise.allSettled(asks.map((a) => api.get<T>(a.path, a.query))).then((each) => {
      if (!live) return;
      const failed = each.find((r) => r.status === 'rejected');
      setAnswer(failed ? { key, error: failed.reason, each } : { key, data: each.flatMap((r) => (r.status === 'fulfilled' ? [r.value] : [])), each });
    });
    return () => {
      live = false;
    };
    // key holds asks, so the effect runs again only when they change.
  }, [key, tick]);
  const reload = useCallback(() => setTick((t) => t + 1), []);
  const current = answer && answer.key === key ? answer : undefined;
  return { data: current?.data, error: current?.error, each: current?.each, reload };
}

// failure is what a section shows for an error: a note when its route is not built yet, else the
// kit's error with a retry; undefined when there is no error.
function failure(error: unknown, reload: () => void): ReactNode | undefined {
  if (!error) return undefined;
  if (pcNotBuilt(error)) return <p className="pc-none">Not on this server yet</p>;
  return <ErrorState className="pc-fail" error={error} onRetry={reload} />;
}

export interface OperationPeekProps {
  operation: string;
  rows?: CacheReportRow[]; // the page's rows of this operation; undefined while the page's report loads
  since: string;
  until: string;
  plans: Read<CachePlanList>; // the page's active plans
  position?: string; // "2 of 5" among the page's operations; none for one the page does not show
  onPrev?(): void;
  onNext?(): void;
  onClose(): void;
  // The page's range chip: the toolbar's is hidden beside a peek. It heads the chart, which is drawn per day of
  // the range. In the peek's bar it would push the position out of a 452px bar, and cut the name on a phone.
  actions?: ReactNode;
}

export function OperationPeek({ operation, rows, since, until, plans, position, onPrev, onNext, onClose, actions }: OperationPeekProps) {
  const days = useMemo(() => pcDays(since, until), [since, until]);
  const daily = useAll<CacheReport>(days.map((d) => ({ path: '/admin/v1/cache/report', query: { operation, since: d.since, until: d.until } })));
  const dayRows = daily.data?.flatMap((r) => r.rows);
  // served is the operation's rows from the page's report and the days', once either has answered; when
  // the days failed there are none to wait for.
  const answered = rows !== undefined || dayRows !== undefined || daily.error !== undefined;
  const served = answered ? [...(rows ?? []), ...(dayRows ?? [])] : undefined;
  const variants = new Set([...(rows ?? []), ...(dayRows ?? [])].map((r) => r.variant));

  return (
    // The operation's own page is the peek's full page: the bar's link, as a trace's peek has its trace page. A
    // button with words there would take the room of the position ("2 of 8") in a 452px bar.
    <Peek title={operation} position={position} onPrev={onPrev} onNext={onNext} onClose={onClose} link
      expandHref={entityHref('operation', operation)}>
      {pcNotBuilt(daily.error) ? (
        <Section title="Daily read share" aside={actions}>{failure(daily.error, daily.reload)}</Section>
      ) : (
        <ChartCard title="Daily read share" actions={actions} loading={!daily.data && !daily.error} error={daily.error} onRetry={daily.reload}>
          {daily.data && <Daily days={days.map((d, i) => ({ day: d.day, rows: daily.data![i].rows }))} />}
        </ChartCard>
      )}
      <Section className={pcNotBuilt(daily.error) ? undefined : 'pc-after'} title="Levers">
        <Levers operation={operation} plans={plans} many={variants.size > 1} />
      </Section>
      <Section title="Plan history">
        <History operation={operation} many={variants.size > 1} />
      </Section>
      <Section title="Vendor fit">
        <Fit rows={served} />
      </Section>
      <Section title="Recent misses">
        <Misses operation={operation} />
      </Section>
    </Peek>
  );
}

// The three shares of a day as the chart's lines: what was achieved in ink, what the model of the vendor's
// cache gave, and the prediction as the dashed line the two are compared with.
const LINES: { key: keyof PcShares; label: string; tone?: 'compare' }[] = [
  { key: 'achieved', label: 'Achieved' },
  { key: 'modeled', label: 'Modeled' },
  { key: 'predicted', label: 'Predicted', tone: 'compare' },
];

// Daily is each day's three shares as lines; a day with no rows is a gap in each.
function Daily({ days }: { days: { day: string; rows: CacheReportRow[] }[] }) {
  const shares = days.map((d) => (d.rows.length ? pcDayShares(d.rows) : null));
  return (
    <LineChart label="Daily read share" buckets={days.map((d) => d.day)} tick={pcDayLabel} format={percent}
      series={LINES.map((l) => ({ key: l.key, label: l.label, tone: l.tone, points: shares.map((s) => s?.[l.key] ?? null) }))} />
  );
}

// LeverRow is one lever a plan tried, with the variant whose plan it is.
interface LeverRow extends CacheLeverResult { variant: string; at: string }

const LEVER_COLUMNS: Column<LeverRow>[] = [
  { key: 'lever', header: 'Lever', cell: (l) => pcLever(l.lever, l.value).name },
  { key: 'value', header: 'Value', cell: (l) => pcLever(l.lever, l.value).value },
  { key: 'share', header: 'Read share', align: 'right', cell: (l) => percent(l.read_share) },
  { key: 'usd', header: 'USD a day', align: 'right', cell: (l) => money(l.usd_day) },
];

// How bobr comes to a plan: the next step of an operation with none, as the planner writes it and no page does.
const PLAN_DOCS = {
  label: 'How bobr picks a plan', href: 'https://github.com/Ken-Technology/bobr/blob/main/docs/recipes/raise-the-prompt-cache-hit-rate.md#8-the-plan-bobr-chose', newTab: true,
};

// Levers is the levers of each variant's active plan, as stored, in the kit's short table: a band names the
// variant when the operation has more than one plan in force or runs more than one variant.
function Levers({ operation, plans, many }: { operation: string; plans: Read<CachePlanList>; many: boolean }) {
  const fail = failure(plans.error, plans.reload);
  if (fail) return fail;
  if (!plans.data) return null;
  const active = plans.data.plans.filter((p) => p.active && p.operation === operation);
  if (!active.length) {
    return (
      <EmptyState className="sm" icon="layers" title="No plan in force" link={PLAN_DOCS}>
        The levers of this operation's plan show here once bobr's planner finds one that saves on its calls.
      </EmptyState>
    );
  }
  const named = many || active.length > 1;
  const rows = active.flatMap((p) => p.levers.map((l, i): LeverRow => ({ ...l, variant: p.variant, at: `${p.id}:${i}` })));
  return (
    <DataTable brief label="Levers" rows={rows} columns={LEVER_COLUMNS} rowKey={(l) => l.at}
      groupBy={named ? (l) => `Variant ${l.variant}` : undefined} empty={(
        <EmptyState className="sm" icon="layers" title="No lever tried yet" link={PLAN_DOCS}>
          The plan in force names no lever. Each lever bobr's planner tries shows here with its read share and its saving a day.
        </EmptyState>
      )} />
  );
}

// History is every plan of the operation, newest first, and how each ended.
function History({ operation, many }: { operation: string; many: boolean }) {
  const hist = useApi<CachePlanList>('/admin/v1/cache/plans/history', { operation });
  const fail = failure(hist.error, hist.reload);
  if (fail) return fail;
  if (!hist.data) return null;
  if (!hist.data.plans.length) {
    return (
      <EmptyState className="sm" icon="hist" title="No plan yet">
        Each plan bobr puts in force for this operation shows here, with how it ended.
      </EmptyState>
    );
  }
  return (
    <ol className="pc-hist">
      {hist.data.plans.map((p) => <Plan key={p.id} p={p} many={many} />)}
    </ol>
  );
}

function Plan({ p, many }: { p: CachePlanRecord; many: boolean }) {
  const chips = pcChips(p.plan);
  return (
    <li className="pc-plan">
      <div className="pc-ph">
        <span title={p.created_at}>{dateShort(p.created_at)}</span>
        {many && <Chip size="sm" mono>{p.variant}</Chip>}
        <span className="pc-sp" />
        {/* One status mark, its word from ui/status.ts, as every status in the app: a plan in force is Active, the
            passing mark; one that ended is the off mark with how it ended (Replaced, Reverted, Off, No model). */}
        {p.active ? (
          <StatusMark value="active" word />
        ) : (
          <span className="pc-ended">
            <StatusMark tone="off" word={statusOf(p.end_reason ?? 'ended').word} />
            {p.ended_at && <span title={p.ended_at}>{dateShort(p.ended_at)}</span>}
          </span>
        )}
      </div>
      <div className="pc-chips">
        {chips.length ? chips.map((c) => <Chip key={c} className="pc-chip">{c}</Chip>) : <span className="muted">No lever set</span>}
      </div>
      <div className="pc-pm">
        Expected read share {percent(p.expected_read_share)}, saves {money(p.saving_usd_day)} a day
      </div>
    </li>
  );
}

const NO_FIT = 'No fit yet: replicas count as 1';

// A fit's numbers; a pair with no fit has none, and says so in a line under its row.
const fitCell = (of: (c: NonNullable<PcFit['fit']>) => ReactNode) => (f: PcFit) => (f.fit ? of(f.fit) : '');
const FIT_COLUMNS: Column<PcFit>[] = [
  {
    key: 'vendor', header: 'Vendor',
    cell: (f) => <><EntityLink kind="vendor" name={f.vendor} preview={false} /><span className="pc-sub mono">{f.vendor_model}</span></>,
  },
  { key: 'replicas', header: 'Replicas', align: 'right', cell: fitCell((c) => <span className="pc-replicas">{count(c.replicas)}</span>) },
  { key: 'stickiness', header: 'Stickiness', align: 'right', cell: fitCell((c) => percent(c.stickiness)) },
  { key: 'error', header: 'Error', align: 'right', cell: fitCell((c) => pcPts(c.error)) },
  { key: 'calls', header: 'Calls', align: 'right', cell: fitCell((c) => count(c.calls)) },
  { key: 'computed', header: 'Computed', align: 'right', cell: fitCell((c) => <span title={c.computed_at}>{ago(c.computed_at)}</span>) },
];

// Fit is the newest fit of each vendor and vendor model the operation runs on, in the kit's short table; one
// with none says so.
function Fit({ rows }: { rows?: CacheReportRow[] }) {
  const cal = useApi<CacheCalibrationList>('/admin/v1/cache/calibrations');
  const fail = failure(cal.error, cal.reload);
  if (fail) return fail;
  if (!cal.data || !rows) return null;
  const fits = pcFits(cal.data.calibrations, rows);
  if (!fits.some((f) => f.fit)) return <p className="pc-none">{NO_FIT}</p>;
  return (
    <DataTable brief label="Vendor fit" rows={fits} columns={FIT_COLUMNS} rowKey={(f) => JSON.stringify([f.vendor, f.vendor_model])}
      subRows={(f) => (f.fit ? undefined : <span className="muted">{NO_FIT}</span>)} />
  );
}

// Misses is the newest 5 of the operation's last 100 calls that read nothing from the vendor's cache,
// each with what explains it. A call whose explanation failed says so on its own row.
function Misses({ operation }: { operation: string }) {
  const list = useApi<CallList>('/admin/v1/calls', { operation, status: 'ok', limit: 100 });
  const misses = useMemo(() => (list.data ? pcMisses(list.data.calls) : undefined), [list.data]);
  const why = useAll<CacheExplanation>(misses ? misses.map((c) => ({ path: `/admin/v1/calls/${encodeURIComponent(c.call_id!)}/cache` })) : null);
  const unbuilt = why.each?.find((r) => r.status === 'rejected' && pcNotBuilt(r.reason));
  const fail = failure(list.error, list.reload) ?? (unbuilt?.status === 'rejected' ? failure(unbuilt.reason, why.reload) : undefined);
  if (fail) return fail;
  if (!misses) return null;
  if (!misses.length) return <p className="pc-none">No misses in its last 100 calls</p>;
  return (
    <ul className="pc-misses">
      {misses.map((c, i) => {
        const one = why.each?.[i];
        const e = one?.status === 'fulfilled' ? one.value : undefined;
        const pc = e?.prompt_cache;
        return (
          <li key={c.call_id}>
            <a className="pc-miss" href={href('calls', c.call_id!)}>
              <span className="pc-when" title={c.started_at}>{c.started_at ? ago(c.started_at) : ''}</span>
              <span>{c.vendor}</span>
              {one?.status === 'rejected' && <span className="muted">no explanation</span>}
              {e && !pc && <span className="muted">no fingerprint</span>}
              {pc && (
                <>
                  <Chip mono tone={pc.cause === 'hit' ? 'ok' : 'neutral'} className="pc-cause">{pc.cause}</Chip>
                  <span className="pc-tok">
                    <span title="Tokens shared with the previous call">{tokens(pc.shared_tokens)} shared</span>, read {tokens(pc.read_tokens)} of {tokens(pc.modeled_tokens)} modeled
                  </span>
                </>
              )}
            </a>
          </li>
        );
      })}
    </ul>
  );
}
