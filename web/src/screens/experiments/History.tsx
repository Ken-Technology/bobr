// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The History tab of one experiment: how the primary metric's change against the control and its interval moved
// hour by hour in the shown phase, as the kit's line chart in a chart card and as the kit's table under it, and a
// timeline of everything that happened to the experiment. The address names the phase (?phase=N); without one the
// server answers the current phase.
import { useMemo } from 'react';
import type { components } from '../../api/schema';
import { dateShort, timeOfDay } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { useApi } from '../../lib/useApi';
import { href, useRoute } from '../../shell/route';
import { ChartCard } from '../../ui/ChartCard';
import { LineChart, type LineSeries } from '../../ui/charts/LineChart';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { Button, Card, CardHeader, EmptyState, ErrorState } from '../../ui/kit';
import './history.css';
import { places } from './places';
import { change } from './units';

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
    body = (
      <EmptyState icon="experiment" title="Not started yet" action={<Button href={href('experiments', name)}>Open the experiment</Button>}>
        Its results show here hour by hour once it starts.
      </EmptyState>
    );
  } else {
    const shown = asked ?? phases[phases.length - 1].number;
    const control = exp.spec.control || 'default';
    const mode = exp.spec.mode === 'fixed' ? 'fixed' : 'sequential';
    const points = history.data ? [...history.data.points].sort((x, y) => Date.parse(x.hour) - Date.parse(y.hour)) : undefined;
    const arms = treatments(points ?? [], control);
    // What the card says in place of the chart. The server sends no comparisons when the control is not an arm of
    // the phase (at weight 0) or has no units in it.
    const nothing = !metric ? 'This experiment has no primary metric.'
      : points && !points.length ? 'No hourly reports for this phase yet.'
        : points && !arms.length ? `No comparison against ${control} in this phase.` : undefined;
    // How to read the intervals, whole on a phone too: a chart card cuts its subtitle to one line.
    const kind = points && metric ? (
      <p className="exh-p exh-kind">{mode === 'fixed' ? 'Fixed interval: read it once, at the planned size.' : 'Sequential intervals: valid however often you look.'}</p>
    ) : null;
    body = (
      <>
        <ChartCard className="exh-card" title={metric ? `Primary metric ${metric}` : 'Primary metric'}
          actions={<Chip>Phase {shown}</Chip>}
          loading={!!metric && !history.data && !history.error}
          error={metric && !history.data ? history.error : undefined} onRetry={history.reload}
          empty={nothing && <><p className="exh-p">{nothing}</p>{kind}</>}>
          {points && <HistoryChart points={points} arms={arms} metric={metric} control={control} phase={shown} start={phases.find((p) => p.number === shown)?.start} />}
          {kind}
        </ChartCard>
        {points && arms.length > 0 && (
          <Card className="exh-card">
            <CardHeader title="By hour" />
            <PointTable points={points} arms={arms} metric={metric} phase={shown} />
          </Card>
        )}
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

// hourText is an hour's time without its seconds, always 00: "09:00".
const hourText = (iso: string) => timeOfDay(iso).slice(0, 5);

const finite = (v: number | undefined): v is number => typeof v === 'number' && Number.isFinite(v);

// hasInterval is whether a comparison gave both bounds. One without them is an hour with no interval.
function hasInterval(c: S['Comparison'] | undefined): c is S['Comparison'] & { low: number; high: number } {
  return !!c && finite(c.low) && finite(c.high);
}

// ---- chart and table ----------------------------------------------------------------------------------------

// treatments are the arms the points compare against the control, in the order they first appear.
function treatments(points: S['ReportPoint'][], control: string): string[] {
  const out: string[] = [];
  for (const p of points) for (const c of p.comparisons ?? []) if (c.variant !== control && !out.includes(c.variant)) out.push(c.variant);
  return out;
}

const HOUR = 3600_000;

// hoursOf is every hour from the first to the last, the hours with no report too, so the chart's x axis is time:
// an hour the server skipped is a gap in the line, not two points drawn side by side. The first is the hour the
// phase started in when that is before the first report.
function hoursOf(points: S['ReportPoint'][], start?: string): string[] {
  const first = Date.parse(points[0].hour);
  const last = Date.parse(points[points.length - 1].hour);
  const began = start ? Math.floor(Date.parse(start) / HOUR) * HOUR : first;
  const from = Number.isFinite(began) && began < first ? began : first;
  const out: string[] = [];
  for (let t = from; t <= last; t += HOUR) out.push(new Date(t).toISOString());
  return out;
}

// HistoryChart is the kit's line chart of the change, hour by hour: a line per treatment arm in the series colors,
// and the two ends of its interval as the dashed gray lines of a comparison, so a line that leaves zero between
// them reads as undecided. An hour with no change is a gap in the line, one with no interval a gap in the ends.
// The table under the chart has the same numbers, so the chart draws no hidden table of its own.
function HistoryChart({ points, arms, metric, control, phase, start }:
  { points: S['ReportPoint'][]; arms: string[]; metric: string; control: string; phase: number; start?: string }) {
  const hours = useMemo(() => hoursOf(points, start), [points, start]);
  const series = useMemo<LineSeries[]>(() => {
    const at = new Map(points.map((p) => [Date.parse(p.hour), p]));
    const one = arms.length === 1;
    return arms.flatMap((arm) => {
      const cs = hours.map((h) => at.get(Date.parse(h))?.comparisons?.find((c) => c.variant === arm));
      return [
        { key: arm, label: arm, points: cs.map((c) => (finite(c?.change) ? c.change : null)) },
        { key: `${arm} low`, label: one ? 'Low end of the interval' : `${arm}, low end`, tone: 'compare' as const, points: cs.map((c) => (hasInterval(c) ? c.low : null)) },
        { key: `${arm} high`, label: one ? 'High end of the interval' : `${arm}, high end`, tone: 'compare' as const, points: cs.map((c) => (hasInterval(c) ? c.high : null)) },
      ];
    });
  }, [points, arms, hours]);
  const dp = places(series.flatMap((s) => s.points.filter((v): v is number => v !== null)));
  // An hour is read with its day; the axis names the day too once the hours run past one.
  const when = (b: string) => `${dateShort(b)} ${hourText(b)}`;
  const days = dateShort(hours[0]) !== dateShort(hours[hours.length - 1]);
  return (
    <LineChart label={`${metric} change against ${control} by hour, phase ${phase}`} series={series} buckets={hours}
      format={(v) => change(metric, dp, v)} axis={(v) => (v === 0 ? '0' : change(metric, dp, v))} tick={days ? when : hourText} when={when}
      height={240} table={false} />
  );
}

interface HourRow { hour: string; arm: string; c?: S['Comparison'] }

// PointTable is the same numbers as rows, an hour and an arm each, in the kit's table: the change and its interval
// in the metric's unit, every number with the same decimals. An hour with no change answers nothing, and the
// table draws its dash.
function PointTable({ points, arms, metric, phase }: { points: S['ReportPoint'][]; arms: string[]; metric: string; phase: number }) {
  const rows = useMemo<HourRow[]>(() => points.flatMap((p) => arms.map((arm) => ({ hour: p.hour, arm, c: p.comparisons?.find((x) => x.variant === arm) }))), [points, arms]);
  const dp = places(rows.flatMap((r) => [r.c?.change, r.c?.low, r.c?.high]));
  const columns: Column<HourRow>[] = [
    { key: 'hour', header: 'Hour', cell: (r) => `${dateShort(r.hour)} ${hourText(r.hour)}` },
    { key: 'arm', header: 'Arm', phone: 'line', phoneLabel: false, cell: (r) => <span className="exh-armc">{r.arm}</span> },
    { key: 'change', header: 'Change', align: 'right', mono: true, phone: 'end', cell: (r) => (finite(r.c?.change) ? change(metric, dp, r.c.change) : null) },
    {
      key: 'interval', header: 'Interval', align: 'right', mono: true, phone: 'line', phoneLabel: true,
      // The interval as its two ends in words, as the experiment's page says one.
      cell: (r) => (hasInterval(r.c)
        ? <span title={`[${change(metric, dp, r.c.low)}, ${change(metric, dp, r.c.high)}]`}>{`${change(metric, dp, r.c.low)} to ${change(metric, dp, r.c.high)}`}</span>
        : 'no interval'),
    },
  ];
  return <DataTable label={`${metric} by hour, phase ${phase}`} rows={rows} columns={columns} rowKey={(r) => `${r.hour} ${r.arm}`} />;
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
