// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The History tab of one experiment: how the primary metric's change against the control and its interval moved
// hour by hour in the shown phase, as a chart and as a table, and a timeline of everything that happened to the
// experiment. The address names the phase (?phase=N); without one the server answers the current phase.
import { useLayoutEffect, useRef, useState } from 'react';
import type { components } from '../../api/schema';
import { count, dateShort, delta, duration, timeOfDay } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { useApi } from '../../lib/useApi';
import { useRoute } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { Card, CardHeader, EmptyState, ErrorState } from '../../ui/kit';
import './history.css';
import { fixed, places } from './places';

type S = components['schemas'];

export function History({ name }: { name: string }) {
  const { query } = useRoute();
  const asked = addressPhase(query);
  const base = `/admin/v1/experiments/${encodeURIComponent(name)}`;
  const detail = useApi<S['ExperimentDetail']>(base);
  const exp = detail.data;
  const phases = [...(exp?.phases ?? [])].sort((a, b) => a.number - b.number);
  const started = phases.length > 0;
  const metric = exp?.spec.primary?.metric ?? '';
  const history = useApi<S['ReportHistory']>(started && metric ? `${base}/history` : null, { metric, phase: asked });
  const report = useApi<S['Report']>(started ? `${base}/report` : null, { phase: asked });

  let body;
  if (!exp) {
    body = detail.error ? <ErrorState error={detail.error} onRetry={detail.reload} /> : null;
  } else if (!started) {
    body = <EmptyState title="Not started yet." />;
  } else {
    const shown = asked ?? phases[phases.length - 1].number;
    const control = exp.spec.control || 'default';
    const mode = exp.spec.mode === 'fixed' ? 'fixed' : 'sequential';
    body = (
      <>
        <Card className="exh-card">
          <CardHeader title={metric ? <>Primary metric <span className="mono">{metric}</span></> : 'Primary metric'}>
            <Chip>Phase {shown}</Chip>
          </CardHeader>
          <div className="exh-body">
            {!metric ? (
              <p className="exh-none">This experiment has no primary metric.</p>
            ) : history.error && !history.data ? (
              <ErrorState error={history.error} onRetry={history.reload} />
            ) : history.data ? (
              <>
                <p className="exh-kind">
                  {mode === 'fixed' ? 'Fixed interval: read it once, at the planned size.' : 'Sequential intervals: valid however often you look.'}
                </p>
                {history.data.points.length === 0 ? (
                  <p className="exh-none">No hourly reports for this phase yet.</p>
                ) : (
                  <MetricHistory
                    points={history.data.points}
                    metric={metric}
                    control={control}
                    phase={shown}
                    start={phases.find((p) => p.number === shown)?.start}
                  />
                )}
              </>
            ) : null}
          </div>
        </Card>
        <Card className="exh-card">
          <CardHeader title="Timeline" />
          <Timeline entries={timeline(exp, phases, report.data, shown)} />
          {report.error !== undefined && !report.data && <p className="exh-note">The alerts of phase {shown} could not be read.</p>}
        </Card>
      </>
    );
  }
  return <div className="exh" data-testid="exh">{body}</div>;
}

// addressPhase is the phase the address names, a whole number from 1, or undefined.
function addressPhase(query: URLSearchParams): number | undefined {
  const v = query.get('phase') ?? '';
  return /^[1-9]\d*$/.test(v) ? Number(v) : undefined;
}

// ---- values -------------------------------------------------------------------------------------------------

const PERCENT = ['error_rate', 'fallback_rate', 'cache_read_share', 'response_cache_hit_rate'];

// signed puts v's sign before body, unless body rounds to zero ("0", "0 ms"), which carries no sign.
function signed(v: number, body: string): string {
  if (!/[1-9]/.test(body)) return body;
  return (v > 0 ? '+' : v < 0 ? '-' : '') + body;
}

// change writes a change of metric with its sign, by the metric's name, as the Results tab does: "-$0.00380",
// "-150 ms", "+1.2%", "+12", "-0.410". A cost or a plain number has dp decimals, the same across its table or axis.
function change(metric: string, v: number, dp: number): string {
  const a = Math.abs(v);
  if (metric.startsWith('cost')) return signed(v, '$' + fixed(a, dp));
  if (metric.endsWith('_ms')) return signed(v, duration(a));
  if (PERCENT.includes(metric) || metric.startsWith('outcome:')) return delta(v);
  if (metric.endsWith('_tokens')) return signed(v, count(a));
  return signed(v, fixed(a, dp));
}

// hourText is an hour's time without its seconds, always 00: "09:00".
const hourText = (iso: string) => timeOfDay(iso).slice(0, 5);

const finite = (v: number | undefined): v is number => typeof v === 'number' && Number.isFinite(v);

// hasInterval is whether a comparison gave both bounds. One without them is an hour with no interval.
function hasInterval(c: S['Comparison'] | undefined): c is S['Comparison'] & { low: number; high: number } {
  return !!c && finite(c.low) && finite(c.high);
}

// ---- chart and table ----------------------------------------------------------------------------------------

interface Hour { at: number; iso: string; c?: S['Comparison'] }

// treatments are the arms the points compare against the control, in the order they first appear.
function treatments(points: S['ReportPoint'][], control: string): string[] {
  const out: string[] = [];
  for (const p of points) for (const c of p.comparisons ?? []) if (c.variant !== control && !out.includes(c.variant)) out.push(c.variant);
  return out;
}

// runs splits hours into the runs of consecutive hours that pass keep.
function runs(hours: Hour[], keep: (h: Hour) => boolean): Hour[][] {
  const out: Hour[][] = [];
  let run: Hour[] = [];
  for (const h of hours) {
    if (keep(h)) {
      run.push(h);
    } else if (run.length) {
      out.push(run);
      run = [];
    }
  }
  if (run.length) out.push(run);
  return out;
}

function MetricHistory({ points, metric, control, phase, start }:
  { points: S['ReportPoint'][]; metric: string; control: string; phase: number; start?: string }) {
  const sorted = [...points].sort((a, b) => Date.parse(a.hour) - Date.parse(b.hour));
  const arms = treatments(sorted, control);
  // The server sends no comparisons when the control is not an arm of the phase (at weight 0) or has no units in it.
  if (arms.length === 0) return <p className="exh-none">No comparison against {control} in this phase.</p>;
  return (
    <>
      <ul className="exh-legend" aria-label="Arms">
        {arms.map((a, i) => (
          <li key={a}><i className={`exh-sw exh-c${Math.min(i, 3)}`} />{a}</li>
        ))}
      </ul>
      <Chart points={sorted} arms={arms} metric={metric} control={control} phase={phase} start={start} />
      <div className="exh-scroll">
        <PointTable points={sorted} arms={arms} metric={metric} phase={phase} />
      </div>
    </>
  );
}

// The chart is drawn at the width it gets, so its 12px text stays 12px on a phone. Until measured (and in tests,
// which have no ResizeObserver) it is 640 wide. Its height keeps the 640 by 220 shape, from 200 to 320.
const T = 12;
const R = 12;
const B = 36;
const CHAR = 7.2; // about the width of one 12px character of the axis text

// useWidth is the width of the element ref points at, kept up to date as it resizes.
function useWidth(fallback: number) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(fallback);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    if (el.clientWidth) setWidth(el.clientWidth);
    const ro = new ResizeObserver(([e]) => {
      const w = Math.round(e.contentRect.width);
      if (w > 0) setWidth(w);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, width] as const;
}

function Chart({ points, arms, metric, control, phase, start }:
  { points: S['ReportPoint'][]; arms: string[]; metric: string; control: string; phase: number; start?: string }) {
  const [box, W] = useWidth(640);
  const H = Math.round(Math.min(320, Math.max(200, (W * 220) / 640)));
  const hours = points.map((p) => ({ at: Date.parse(p.hour), iso: p.hour }));
  const first = hours[0].at;
  const t0 = start ? Math.min(Date.parse(start), first) : first;
  const t1 = Math.max(hours[hours.length - 1].at, t0 + 3600_000);

  let s = 0;
  for (const p of points) for (const c of p.comparisons ?? []) {
    if (!arms.includes(c.variant)) continue;
    for (const v of [c.low, c.high, c.change]) if (finite(v)) s = Math.max(s, Math.abs(v));
  }
  s = s > 0 ? s * 1.1 : 1;

  const dp = places([s]);
  const top = change(metric, s, dp);
  const bottom = change(metric, -s, dp);
  // The y labels end 8px left of the plot.
  const L = Math.max(32, Math.ceil(14 + CHAR * Math.max(top.length, bottom.length)));
  const x = (t: number) => L + ((t - t0) / (t1 - t0)) * (W - L - R);
  const y = (v: number) => T + ((s - v) / (2 * s)) * (H - T - B);
  const f = (n: number) => n.toFixed(1);

  // At most 8 hours on the x axis, and fewer where an hour's label would not fit, the date under the first and under
  // each where the day changes. A label is about 8 characters wide, and half that apart.
  const half = 4 * CHAR;
  const step = Math.ceil(hours.length / Math.max(2, Math.min(8, Math.floor((W - L - R) / (3 * half)))));
  const ticks = hours.filter((_, i) => i % step === 0);
  // Where hours sit under 8px apart, a dot per hour would run together: the line alone shows them, and only an hour
  // with no interval keeps its open dot.
  const dense = (W - L - R) * (3600_000 / (t1 - t0)) < 8;

  return (
    <div ref={box} className="exh-plot">
      <svg className="exh-chart" width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img"
        aria-label={`${metric} change against ${control} by hour, phase ${phase}`}>
        <line className="exh-grid" x1={L} x2={W - R} y1={y(s)} y2={y(s)} />
        <line className="exh-grid" x1={L} x2={W - R} y1={y(-s)} y2={y(-s)} />
        <line className="exh-zero" x1={L} x2={W - R} y1={y(0)} y2={y(0)} />
        <text className="exh-ax" x={L - 8} y={y(s) + 4} textAnchor="end">{top}</text>
        <text className="exh-ax" x={L - 8} y={y(0) + 4} textAnchor="end">0</text>
        <text className="exh-ax" x={L - 8} y={y(-s) + 4} textAnchor="end">{bottom}</text>
        {ticks.map((h, i) => {
          const cx = x(h.at);
          const anchor = cx - half < L ? 'start' : cx + half > W - R ? 'end' : 'middle';
          const day = dateShort(h.iso);
          const newDay = i === 0 || day !== dateShort(ticks[i - 1].iso);
          return (
            <g key={h.iso}>
              <line className="exh-tick" x1={cx} x2={cx} y1={H - B} y2={H - B + 4} />
              <text className="exh-ax" x={cx} y={H - B + 16} textAnchor={anchor}>{hourText(h.iso)}</text>
              {newDay && <text className="exh-ax" x={cx} y={H - B + 31} textAnchor={anchor}>{day}</text>}
            </g>
          );
        })}
        {arms.map((arm, i) => {
          const series: Hour[] = points.map((p, k) => ({ ...hours[k], c: p.comparisons?.find((c) => c.variant === arm) }));
          const dots = series.filter((h) => finite(h.c?.change) && (!dense || !hasInterval(h.c)));
          return (
            <g key={arm} className={`exh-arm exh-c${Math.min(i, 3)}`} data-arm={arm}>
              {runs(series, (h) => hasInterval(h.c)).map((run) => {
                const lows = run.map((h) => [x(h.at), y(h.c!.low!)]);
                const highs = run.map((h) => [x(h.at), y(h.c!.high!)]);
                // One hour alone still shows its interval, as a narrow bar.
                const pts = run.length === 1
                  ? [[lows[0][0] - 3, highs[0][1]], [lows[0][0] + 3, highs[0][1]], [lows[0][0] + 3, lows[0][1]], [lows[0][0] - 3, lows[0][1]]]
                  : [...lows, ...highs.reverse()];
                return <polygon key={run[0].iso} className="exh-band" points={pts.map(([a, b]) => `${f(a)},${f(b)}`).join(' ')} />;
              })}
              <path
                className="exh-line"
                d={runs(series, (h) => finite(h.c?.change))
                  .map((run) => run.map((h, k) => `${k ? 'L' : 'M'}${f(x(h.at))} ${f(y(h.c!.change!))}`).join(''))
                  .join('')}
              />
              {dots.map((h) => (
                <circle key={h.iso} className={hasInterval(h.c) ? 'exh-dot' : 'exh-dot exh-open'} r={3} cx={x(h.at)} cy={y(h.c!.change!)} />
              ))}
            </g>
          );
        })}
      </svg>
    </div>
  );
}

function PointTable({ points, arms, metric, phase }: { points: S['ReportPoint'][]; arms: string[]; metric: string; phase: number }) {
  const shown = points.flatMap((p) => (p.comparisons ?? []).filter((c) => arms.includes(c.variant)));
  const dp = places(shown.flatMap((c) => [c.change, c.low, c.high]));
  return (
    <table className="exh-table" aria-label={`${metric} by hour, phase ${phase}`}>
      <thead>
        <tr><th>Hour</th><th>Arm</th><th className="r">Change</th><th className="r">Interval</th></tr>
      </thead>
      <tbody>
        {points.flatMap((p) => arms.map((arm) => {
          const c = p.comparisons?.find((x) => x.variant === arm);
          return (
            <tr key={`${p.hour} ${arm}`}>
              <td>{dateShort(p.hour)} {hourText(p.hour)}</td>
              <td className="exh-armc">{arm}</td>
              <td className="r mono exh-chg">{finite(c?.change) ? change(metric, c.change, dp) : '-'}</td>
              <td className="r mono exh-int">{hasInterval(c) ? `[${change(metric, c.low, dp)}, ${change(metric, c.high, dp)}]` : 'no interval'}</td>
            </tr>
          );
        }))}
      </tbody>
    </table>
  );
}

// ---- timeline -----------------------------------------------------------------------------------------------

interface Entry { at: string; what: string; on: boolean /* in the shown phase */ }

// kv reads an event's detail, key=value pairs joined by one space.
function kv(detail?: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const pair of (detail ?? '').split(' ')) {
    const i = pair.indexOf('=');
    if (i > 0) out[pair.slice(0, i)] = pair.slice(i + 1);
  }
  return out;
}

function weightsText(p: S['Phase']): string {
  const names = [...p.variants.map((v) => v.name), ...Object.keys(p.weights)]
    .filter((n, i, all) => all.indexOf(n) === i && Object.hasOwn(p.weights, n));
  return names.map((n) => `${n} ${p.weights[n]}`).join(' / ');
}

function sameWeights(a: S['Phase'], b: S['Phase']): boolean {
  const ka = Object.keys(a.weights);
  return ka.length === Object.keys(b.weights).length && ka.every((k) => Object.hasOwn(b.weights, k) && b.weights[k] === a.weights[k]);
}

function settingText(v: unknown): string {
  if (Array.isArray(v)) return v.map(settingText).join(',');
  if (v !== null && typeof v === 'object') return Object.entries(v).map(([k, x]) => `${k}=${settingText(x)}`).join(' ');
  return String(v);
}

// settingsChanges names each setting of each variant that differs from the phase before: "concise model small-1
// to mid-1".
function settingsChanges(before: S['Phase'], after: S['Phase']): string[] {
  const out: string[] = [];
  for (const v of after.variants) {
    const was = (before.variants.find((x) => x.name === v.name)?.settings ?? {}) as Record<string, unknown>;
    const now = (v.settings ?? {}) as Record<string, unknown>;
    for (const k of [...new Set([...Object.keys(was), ...Object.keys(now)])]) {
      const a = lookup(was, k);
      const b = lookup(now, k);
      if (JSON.stringify(a) === JSON.stringify(b)) continue;
      if (a === undefined) out.push(`${v.name} ${k} set to ${settingText(b)}`);
      else if (b === undefined) out.push(`${v.name} ${k} cleared`);
      else out.push(`${v.name} ${k} ${settingText(a)} to ${settingText(b)}`);
    }
  }
  return out;
}

// eventText words an event, or is null for a phase start (the phases list has each one). A type this does not
// know, or one missing a piece it needs, shows its type, kind, name and detail as written.
function eventText(e: S['PhaseEvent'], spec: S['ExperimentSpec']): string | null {
  const d = kv(e.detail);
  const raw = [e.type, e.kind, e.name].filter(Boolean).join(' ') + (e.detail ? ` (${e.detail})` : '');
  switch (e.type) {
    case 'phase':
      return null;
    case 'model':
      return e.name && d.arm ? `Model ${e.name} changed for ${d.arm}` : raw;
    case 'family':
      return e.name && d.arm && d.to ? `Family ${e.name} moved ${d.arm} to ${d.to}` : raw;
    case 'label':
      return e.name && d.label && d.to ? `Prompt ${e.name} label ${d.label} moved to version ${d.to}` : raw;
    case 'drain':
      return d.arm ? `${d.arm} drained to 0` + (d.guardrail ? ` by bobr (guardrail ${d.guardrail})` : '') : raw;
    case 'stop':
      return spec.end_reason ? `Stopped: ${spec.end_reason}` : 'Stopped';
    case 'conclude':
      return spec.shipped ? `Concluded: shipped ${spec.shipped}` : 'Concluded';
    case 'not_in_force':
      return e.name ? `Not in force: ${e.name} runs on this operation` : raw;
    default:
      return raw;
  }
}

// timeline is every entry, oldest first, each marked when it belongs to the shown phase: that phase's start, the
// events the server places in it (its `phase`, which keeps the stop, a drain in the stop's write and the conclude
// in the last phase even though their rows come after the experiment's end), and the alerts of the shown phase's
// report.
function timeline(exp: S['ExperimentDetail'], phases: S['Phase'][], report: S['Report'] | undefined, shown: number): Entry[] {
  const out: Entry[] = [];
  phases.forEach((p, i) => {
    let what: string;
    if (i === 0) what = `Started: ${weightsText(p)}`;
    else if (!sameWeights(phases[i - 1], p)) what = `Phase ${p.number} started: ${weightsText(p)}`;
    else {
      const changed = settingsChanges(phases[i - 1], p);
      what = `Phase ${p.number} started: ${changed.length ? changed.join(', ') : "the arms' settings changed"}`;
    }
    out.push({ at: p.start, what, on: p.number === shown });
  });
  for (const e of exp.events) {
    const what = eventText(e, exp.spec);
    if (what !== null) out.push({ at: e.at, what, on: e.phase === shown });
  }
  for (const a of report?.alerts ?? []) {
    const channels = a.channels ?? [];
    if (!channels.length) out.push({ at: a.at, what: `Alert ${a.type}: recorded, no channel set`, on: true });
    for (const c of channels) {
      out.push({
        at: a.at,
        what: c.sent ? `Alert ${a.type}: sent to ${c.channel}` : `Alert ${a.type}: not sent to ${c.channel}${c.error ? ` (${c.error})` : ''}`,
        on: true,
      });
    }
  }
  return out.sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
}

function Timeline({ entries }: { entries: Entry[] }) {
  return (
    <ol className="exh-tl" aria-label="Timeline">
      {entries.map((e, i) => (
        <li key={i} className={e.on ? 'exh-on' : 'exh-off'} aria-current={e.on ? 'true' : undefined}>
          <time dateTime={e.at}>{dateShort(e.at)}, {timeOfDay(e.at)}</time>
          <span className="exh-what">{e.what}</span>
        </li>
      ))}
    </ol>
  );
}
