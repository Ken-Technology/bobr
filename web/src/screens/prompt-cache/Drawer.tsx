// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The drawer of one operation: its read shares day by day, the levers of its plans, their history, the
// fitted vendor caches and its recent misses. Each section reads its own route and says so on its own
// when the route is not built yet or fails.
import { type ReactNode, useCallback, useEffect, useId, useMemo, useState } from 'react';
import { api, type Query } from '../../api/client';
import { ago, count, dateShort, money, percent, tokens } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { ErrorState, Kbd, Panel, Pill } from '../../ui/kit';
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

function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section className="pc-sec" aria-labelledby={id}>
      <h3 id={id}>{title}</h3>
      {children}
    </section>
  );
}

export interface DrawerProps {
  operation: string;
  rows?: CacheReportRow[]; // the page's rows of this operation; undefined while the page's report loads
  since: string;
  until: string;
  plans: Read<CachePlanList>; // the page's active plans
  onClose(): void;
}

export function Drawer({ operation, rows, since, until, plans, onClose }: DrawerProps) {
  const titleId = useId();
  const days = useMemo(() => pcDays(since, until), [since, until]);
  const daily = useAll<CacheReport>(days.map((d) => ({ path: '/admin/v1/cache/report', query: { operation, since: d.since, until: d.until } })));
  const dayRows = daily.data?.flatMap((r) => r.rows);
  // served is the operation's rows from the page's report and the days', once either has answered; when
  // the days failed there are none to wait for.
  const answered = rows !== undefined || dayRows !== undefined || daily.error !== undefined;
  const served = answered ? [...(rows ?? []), ...(dayRows ?? [])] : undefined;
  const variants = new Set([...(rows ?? []), ...(dayRows ?? [])].map((r) => r.variant));

  return (
    <Panel
      className="pc-panel"
      aria-labelledby={titleId}
      onClose={onClose}
      actions={<Kbd className="hide-phone">Esc</Kbd>}
      title={<span id={titleId} className="mono">{operation}</span>}
    >
      <Section title="Daily read share">
        {failure(daily.error, daily.reload) ?? (daily.data && <Daily days={days.map((d, i) => ({ day: d.day, rows: daily.data![i].rows }))} />)}
      </Section>
      <Section title="Levers">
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
    </Panel>
  );
}

const MARKS: { key: keyof PcShares; label: string }[] = [
  { key: 'predicted', label: 'Predicted' },
  { key: 'modeled', label: 'Modeled' },
  { key: 'achieved', label: 'Achieved' },
];

const share = (v: number | null) => (v === null ? '-' : percent(v));

// Daily is each day's three shares as marks on one 0 to 100% scale; a day with no rows is a gap.
function Daily({ days }: { days: { day: string; rows: CacheReportRow[] }[] }) {
  return (
    <>
      <div className="pc-legend">
        {MARKS.map((m) => <span key={m.key}><i className={`pc-key pc-${m.key}`} />{m.label}</span>)}
      </div>
      <div className="pc-chart">
        <div className="pc-axis" aria-hidden="true"><span>100%</span><span>50%</span><span>0%</span></div>
        <ol className="pc-days">
          {days.map(({ day, rows }) => {
            const s = rows.length ? pcDayShares(rows) : null;
            const label = s
              ? `${pcDayLabel(day)}: predicted ${share(s.predicted)}, modeled ${share(s.modeled)}, achieved ${share(s.achieved)}`
              : `${pcDayLabel(day)}: no calls`;
            return (
              <li key={day} className="pc-day" aria-label={label} title={label}>
                {s && MARKS.map((m) => {
                  const v = s[m.key];
                  return v === null ? null : <i key={m.key} className={`pc-mark pc-${m.key}`} style={{ bottom: `${Math.min(100, Math.max(0, v * 100))}%` }} />;
                })}
              </li>
            );
          })}
        </ol>
        {days.length > 0 && (
          <div className="pc-ticks" aria-hidden="true">
            <span>{pcDayLabel(days[0].day)}</span>
            <span>{pcDayLabel(days[days.length - 1].day)}</span>
          </div>
        )}
      </div>
    </>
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
        {many && <span className="pc-var mono">{p.variant}</span>}
        <span className="pc-sp" />
        {p.active ? (
          <Pill tone="green">Active</Pill>
        ) : (
          <span className="pc-ended">
            <span className="pc-end">{p.end_reason ?? 'ended'}</span>
            {p.ended_at && <span title={p.ended_at}>{dateShort(p.ended_at)}</span>}
          </span>
        )}
      </div>
      <div className="pc-chips">
        {chips.length ? chips.map((c) => <Pill key={c} className="pc-chip">{c}</Pill>) : <span className="muted">No lever set</span>}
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
            <td><span className="mono">{vendor}</span><span className="pc-sub mono">{vendor_model}</span></td>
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
              <span className="mono">{c.vendor}</span>
              {one?.status === 'rejected' && <span className="muted">no explanation</span>}
              {e && !pc && <span className="muted">no fingerprint</span>}
              {pc && (
                <>
                  <Pill tone={pc.cause === 'hit' ? 'green' : 'outline'} className="pc-cause mono">{pc.cause}</Pill>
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
