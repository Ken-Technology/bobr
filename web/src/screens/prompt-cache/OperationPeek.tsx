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
import { EntityLink } from '../../ui/EntityLink';
import { Section } from '../../ui/form';
import { ErrorState } from '../../ui/kit';
import { Peek } from '../../ui/Peek';
import { StatusMark } from '../../ui/StatusIcon';
import { copyLink } from '../cache/OperationPeek';
import { type PcShares, pcChips, pcDayLabel, pcDayShares, pcDays, pcFits, pcLever, pcMisses, pcNotBuilt, pcPts } from './data';
import type { CacheCalibrationList, CacheExplanation, CachePlanList, CachePlanRecord, CacheReport, CacheReportRow, CallList } from './types';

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
  // the range. In the peek's bar it would push the link to the operation's page out of a 452px bar, and cut the
  // name on a phone.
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
    <Peek title={operation} position={position} onPrev={onPrev} onNext={onNext} onClose={onClose} onCopyLink={copyLink}
      meta={<EntityLink kind="operation" name={operation} preview={false}>Open operation</EntityLink>}>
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

// Levers is the levers table of each variant's active plan, sorted as stored.
function Levers({ operation, plans, many }: { operation: string; plans: Read<CachePlanList>; many: boolean }) {
  const fail = failure(plans.error, plans.reload);
  if (fail) return fail;
  if (!plans.data) return null;
  const active = plans.data.plans.filter((p) => p.active && p.operation === operation);
  if (!active.length) return <p className="pc-none">No plan yet</p>;
  return (
    <>
      {active.map((p) => (
        <table key={p.id} className="pc-table">
          {(many || active.length > 1) && <caption>Variant <span className="mono">{p.variant}</span></caption>}
          <thead>
            <tr><th>Lever</th><th>Value</th><th>Read share</th><th>USD a day</th></tr>
          </thead>
          <tbody>
            {p.levers.map((l, i) => {
              const w = pcLever(l.lever, l.value);
              return (
                <tr key={i}>
                  <td>{w.name}</td>
                  <td>{w.value}</td>
                  <td>{percent(l.read_share)}</td>
                  <td>{money(l.usd_day)}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      ))}
    </>
  );
}

// History is every plan of the operation, newest first, and how each ended.
function History({ operation, many }: { operation: string; many: boolean }) {
  const hist = useApi<CachePlanList>('/admin/v1/cache/plans/history', { operation });
  const fail = failure(hist.error, hist.reload);
  if (fail) return fail;
  if (!hist.data) return null;
  if (!hist.data.plans.length) return <p className="pc-none">No plan yet</p>;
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
        {/* One status mark. statusOf has no word for a plan in force, so the mark is the passing one with its own
            label; an ended plan is the off one with how it ended. */}
        {p.active ? (
          <StatusMark value="ok" label="Active" word />
        ) : (
          <span className="pc-ended">
            <StatusMark value="off" label={p.end_reason ?? 'ended'} word />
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

// Fit is the newest fit of each vendor and vendor model the operation runs on; one with none says so.
function Fit({ rows }: { rows?: CacheReportRow[] }) {
  const cal = useApi<CacheCalibrationList>('/admin/v1/cache/calibrations');
  const fail = failure(cal.error, cal.reload);
  if (fail) return fail;
  if (!cal.data || !rows) return null;
  const fits = pcFits(cal.data.calibrations, rows);
  if (!fits.some((f) => f.fit)) return <p className="pc-none">{NO_FIT}</p>;
  return (
    <table className="pc-table">
      <thead>
        <tr><th>Vendor</th><th>Replicas</th><th>Stickiness</th><th>Error</th><th>Calls</th><th>Computed</th></tr>
      </thead>
      <tbody>
        {fits.map(({ vendor, vendor_model, fit: c }) => (
          <tr key={JSON.stringify([vendor, vendor_model])}>
            <td><EntityLink kind="vendor" name={vendor} variant="tag" preview={false} /><span className="pc-sub mono">{vendor_model}</span></td>
            {c ? (
              <>
                <td className="pc-replicas">{count(c.replicas)}</td>
                <td>{percent(c.stickiness)}</td>
                <td>{pcPts(c.error)}</td>
                <td>{count(c.calls)}</td>
                <td title={c.computed_at}>{ago(c.computed_at)}</td>
              </>
            ) : (
              <td colSpan={5} className="muted">{NO_FIT}</td>
            )}
          </tr>
        ))}
      </tbody>
    </table>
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
